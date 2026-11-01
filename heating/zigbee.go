package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strconv"
	"sync"
	"time"

	"heating/internal/znp"
)

const plugOffline = 3 * time.Minute // no answer for this long counts as offline

// plugRuntime is what we know about a plug right now; PlugConf is what we keep.
type plugRuntime struct {
	actual, known bool // relay state as last read from the plug
	lastOK        time.Time
	lastErr       string
	lqi           uint8
	want, wantSet bool
	sentAt        time.Time
	readAt        time.Time
	busy          bool
	failures      int
}

// Zigbee runs the coordinator and keeps each pump plug in the state the
// controller wants, re-reading the plug every minute to prove it.
type Zigbee struct {
	mu          sync.Mutex
	store       *Store
	events      *EventLog
	open        func() (io.ReadWriteCloser, string, error)
	coord       *znp.Coordinator
	status      string
	port        string
	version     string
	permitUntil time.Time
	plugs       map[string]*plugRuntime
	seq         byte
	pending     map[byte]chan znp.ZCL
	kick        chan struct{}
}

func newZigbee(store *Store, events *EventLog, open func() (io.ReadWriteCloser, string, error)) *Zigbee {
	return &Zigbee{store: store, events: events, open: open, status: "starting",
		plugs: map[string]*plugRuntime{}, pending: map[byte]chan znp.ZCL{}, kick: make(chan struct{}, 1)}
}

func ieeeString(v uint64) string { return fmt.Sprintf("%016X", v) }

func parseIEEE(s string) uint64 {
	v, _ := strconv.ParseUint(s, 16, 64)
	return v
}

func (z *Zigbee) rt(ieee string) *plugRuntime {
	r := z.plugs[ieee]
	if r == nil {
		r = &plugRuntime{}
		z.plugs[ieee] = r
	}
	return r
}

func (z *Zigbee) setStatus(s string) {
	z.mu.Lock()
	z.status = s
	z.mu.Unlock()
}

func (z *Zigbee) coordinator() *znp.Coordinator {
	z.mu.Lock()
	defer z.mu.Unlock()
	return z.coord
}

func (z *Zigbee) run() {
	for {
		rw, port, err := z.open()
		if err != nil {
			z.setStatus("no stick: " + err.Error())
			sleep(15 * time.Second)
			continue
		}
		z.mu.Lock()
		z.status, z.port = "starting", port
		z.mu.Unlock()
		nw, err := z.store.Get().network()
		c := znp.New(rw, log.Printf)
		if err == nil {
			err = c.Start(nw)
		}
		if err != nil {
			z.setStatus("start failed: " + err.Error())
			z.events.Add("Zigbee stick on %s did not start: %v", port, err)
			rw.Close()
			sleep(15 * time.Second)
			continue
		}
		z.mu.Lock()
		z.coord, z.status, z.version = c, "ready", c.Version
		z.mu.Unlock()
		z.events.Add("Zigbee coordinator ready on %s (%s, channel %d)", port, c.Version, nw.Channel)
		err = z.serve(c)
		z.mu.Lock()
		z.coord, z.status = nil, "reconnecting: "+err.Error()
		z.mu.Unlock()
		z.events.Add("Zigbee link lost: %v", err)
		rw.Close()
		sleep(5 * time.Second)
	}
}

func (z *Zigbee) serve(c *znp.Coordinator) error {
	tick := time.NewTicker(scaled(5 * time.Second))
	defer tick.Stop()
	lastPing, pingFails := time.Now(), 0
	for {
		select {
		case ev := <-c.Events():
			z.handle(c, ev)
		case <-z.kick:
			z.reconcile(c)
		case <-tick.C:
			z.reconcile(c)
			if time.Since(lastPing) > time.Minute {
				lastPing = time.Now()
				if err := c.Ping(); err != nil {
					if pingFails++; pingFails >= 3 {
						return fmt.Errorf("stick stopped answering: %w", err)
					}
				} else {
					pingFails = 0
				}
			}
		case <-c.Done():
			return c.Err()
		}
	}
}

func (z *Zigbee) handle(c *znp.Coordinator, ev any) {
	switch e := ev.(type) {
	case znp.Joining:
		z.events.Add("Zigbee device %s is joining", ieeeString(e.IEEE))
	case znp.Announce:
		ieee := ieeeString(e.IEEE)
		var known *PlugConf
		z.store.Update(func(cfg *Config) error {
			if p := cfg.plug(ieee); p != nil {
				p.NWK = e.NWK
				cp := *p
				known = &cp
			}
			return nil
		})
		z.mu.Lock()
		z.rt(ieee).lastOK = now()
		z.mu.Unlock()
		if known == nil || known.EP == 0 {
			go z.interview(c, e.NWK, ieee)
		}
	case znp.Left:
		z.events.Add("Zigbee device %s left the network", ieeeString(e.IEEE))
	case znp.Message:
		z.message(e)
	case znp.StateChange:
		if e.State != 9 {
			z.events.Add("Zigbee coordinator state changed to %d", e.State)
		}
	}
}

func (z *Zigbee) message(m znp.Message) {
	f, ok := znp.ParseZCL(m.Data)
	if !ok {
		return
	}
	var ieee string
	for _, p := range z.store.Get().Plugs {
		if p.NWK == m.NWK {
			ieee = p.IEEE
		}
	}
	z.mu.Lock()
	defer z.mu.Unlock()
	if ch, ok := z.pending[f.Seq]; ok && f.Control&0x08 != 0 && f.Cmd != znp.CmdReport {
		select {
		case ch <- f:
		default:
		}
	}
	if ieee == "" {
		return
	}
	r := z.rt(ieee)
	r.lastOK, r.lqi = now(), m.LQI
	if m.Cluster == znp.ClusterOnOff && f.Global() && (f.Cmd == znp.CmdReport || f.Cmd == znp.CmdReadAttrRsp) {
		for _, a := range znp.ParseAttributes(f.Payload, f.Cmd == znp.CmdReadAttrRsp) {
			if a.ID == znp.AttrOnOff && a.Status == 0 && len(a.Value) == 1 {
				r.actual, r.known = a.Value[0] != 0, true
			}
		}
	}
}

// request sends a ZCL frame and waits for the device's answer to it.
func (z *Zigbee) request(c *znp.Coordinator, nwk uint16, ep uint8, cluster uint16, build func(seq byte) []byte) (znp.ZCL, error) {
	z.mu.Lock()
	z.seq++
	seq := z.seq
	ch := make(chan znp.ZCL, 1)
	z.pending[seq] = ch
	z.mu.Unlock()
	defer func() {
		z.mu.Lock()
		delete(z.pending, seq)
		z.mu.Unlock()
	}()
	if err := c.Send(nwk, ep, cluster, build(seq)); err != nil {
		return znp.ZCL{}, err
	}
	select {
	case f := <-ch:
		return f, nil
	case <-time.After(10 * time.Second):
		return znp.ZCL{}, errors.New("no reply")
	}
}

func (z *Zigbee) nextSeq() byte {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.seq++
	return z.seq
}

// interview finds a new device's on/off endpoint and its make and model.
func (z *Zigbee) interview(c *znp.Coordinator, nwk uint16, ieee string) {
	z.mu.Lock()
	r := z.rt(ieee)
	if r.busy {
		z.mu.Unlock()
		return
	}
	r.busy = true
	z.mu.Unlock()
	defer func() {
		z.mu.Lock()
		r.busy = false
		z.mu.Unlock()
	}()

	time.Sleep(time.Second) // devices are busy right after announcing
	var eps []byte
	var err error
	for try := 0; try < 3; try++ {
		if eps, err = c.ActiveEndpoints(nwk); err == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		z.events.Add("Zigbee device %s joined but did not answer the interview: %v", ieee, err)
		return
	}
	var ep uint8
	isSwitch := false
	for _, e := range eps {
		d, err := c.SimpleDescriptor(nwk, e)
		if err == nil && d.Profile == 0x0104 && slices.Contains(d.In, znp.ClusterOnOff) {
			ep, isSwitch = e, true
			break
		}
	}
	if ep == 0 && len(eps) > 0 {
		ep = eps[0]
	}
	var vendor, model string
	if f, err := z.request(c, nwk, ep, znp.ClusterBasic, func(seq byte) []byte {
		return znp.ReadAttributes(seq, znp.AttrManufacturer, znp.AttrModel)
	}); err == nil {
		for _, a := range znp.ParseAttributes(f.Payload, true) {
			switch a.ID {
			case znp.AttrManufacturer:
				vendor = a.String()
			case znp.AttrModel:
				model = a.String()
			}
		}
	}
	z.store.Update(func(cfg *Config) error {
		p := cfg.plug(ieee)
		if p == nil {
			cfg.Plugs = append(cfg.Plugs, PlugConf{IEEE: ieee})
			p = &cfg.Plugs[len(cfg.Plugs)-1]
		}
		p.NWK, p.EP, p.Switch, p.Vendor, p.Model = nwk, ep, isSwitch, vendor, model
		return nil
	})
	kind := "an on/off switch"
	if !isSwitch {
		kind = "not an on/off switch, so it cannot drive a pump"
	}
	z.events.Add("New Zigbee device %s: %s %s, %s", ieee, vendor, model, kind)
}

// SetWant records what the controller wants a pump to do.
func (z *Zigbee) SetWant(pump string, on bool) {
	cfg := z.store.Get()
	p := cfg.plugFor(pump)
	if p == nil {
		return
	}
	z.mu.Lock()
	r := z.rt(p.IEEE)
	changed := !r.wantSet || r.want != on
	r.want, r.wantSet = on, true
	if changed {
		r.sentAt = time.Time{}
	}
	z.mu.Unlock()
	if changed {
		select {
		case z.kick <- struct{}{}:
		default:
		}
	}
}

func backoff(failures int) time.Duration {
	return min(time.Duration(failures)*10*time.Second, time.Minute)
}

// reconcile starts a command or a read-back for each pump plug that needs one.
func (z *Zigbee) reconcile(c *znp.Coordinator) {
	cfg := z.store.Get()
	for _, pump := range []string{pumpMain, pumpFloor} {
		p := cfg.plugFor(pump)
		if p == nil {
			continue
		}
		z.mu.Lock()
		r := z.rt(p.IEEE)
		t := now()
		send := r.wantSet && (!r.known || r.actual != r.want) && t.Sub(r.sentAt) >= backoff(r.failures)
		read := t.Sub(r.readAt) >= time.Minute
		if r.busy || !send && !read {
			z.mu.Unlock()
			continue
		}
		r.busy = true
		if send {
			r.sentAt = t
		}
		want := r.want
		z.mu.Unlock()
		go z.drive(c, *p, pump, send, want)
	}
}

// drive switches a plug (if send) and then reads its relay state back.
func (z *Zigbee) drive(c *znp.Coordinator, p PlugConf, pump string, send, want bool) {
	var err error
	if send {
		err = c.Send(p.NWK, p.EP, znp.ClusterOnOff, znp.OnOff(z.nextSeq(), want))
	}
	var f znp.ZCL
	if err == nil {
		f, err = z.request(c, p.NWK, p.EP, znp.ClusterOnOff, func(seq byte) []byte {
			return znp.ReadAttributes(seq, znp.AttrOnOff)
		})
	}
	z.mu.Lock()
	r := z.rt(p.IEEE)
	r.busy, r.readAt = false, now()
	recovered := false
	if err != nil {
		r.failures++
		r.lastErr = err.Error()
	} else {
		recovered = r.failures > 0 // pairs with the "did not answer" event
		r.failures, r.lastErr, r.lastOK = 0, "", now()
		for _, a := range znp.ParseAttributes(f.Payload, true) {
			if a.ID == znp.AttrOnOff && a.Status == 0 && len(a.Value) == 1 {
				r.actual, r.known = a.Value[0] != 0, true
			}
		}
	}
	failures := r.failures
	z.mu.Unlock()

	switch {
	case recovered:
		z.events.Add("%s plug answers again", pumpName(pump))
	case failures == 1:
		z.events.Add("%s plug did not answer: %v", pumpName(pump), err)
	case failures > 0 && failures%3 == 0:
		// It may have rejoined under a new short address while we were not listening.
		if nwk, err := c.NwkAddr(parseIEEE(p.IEEE)); err == nil && nwk != p.NWK {
			z.store.Update(func(cfg *Config) error {
				if q := cfg.plug(p.IEEE); q != nil {
					q.NWK = nwk
				}
				return nil
			})
			z.events.Add("%s plug moved to address %04X", pumpName(pump), nwk)
		}
	}
}

// SetPowerOnState asks a plug to come back on (or off) after a power cut, so a
// router reboot or outage leaves the pump in its safe state.
func (z *Zigbee) SetPowerOnState(p PlugConf, on bool) {
	c := z.coordinator()
	if c == nil {
		return
	}
	v, word := byte(0), "off"
	if on {
		v, word = 1, "on"
	}
	f, err := z.request(c, p.NWK, p.EP, znp.ClusterOnOff, func(seq byte) []byte {
		return znp.WriteAttribute(seq, znp.AttrStartUpOnOff, znp.TypeEnum8, []byte{v})
	})
	switch {
	case err != nil:
		z.events.Add("Plug %s: could not set its power-on state: %v", p.IEEE, err)
	case f.Cmd != znp.CmdWriteAttrRsp || len(f.Payload) == 0 || f.Payload[0] != 0:
		z.events.Add("Plug %s does not support a power-on state; after a power cut it uses its own default", p.IEEE)
	default:
		z.events.Add("Plug %s will switch %s when power returns", p.IEEE, word)
	}
}

func (z *Zigbee) PermitJoin(seconds int) error {
	c := z.coordinator()
	if c == nil {
		return errors.New("the Zigbee stick is not ready")
	}
	if err := c.PermitJoin(uint8(seconds)); err != nil {
		return err
	}
	z.mu.Lock()
	z.permitUntil = now().Add(time.Duration(seconds) * time.Second)
	z.mu.Unlock()
	z.events.Add("Pairing open for %d s: hold the plug's button until its light blinks", seconds)
	return nil
}

// PlugStatus is a plug's live state for the page.
type PlugStatus struct {
	Online bool   `json:"online"`
	Known  bool   `json:"known"`
	Actual bool   `json:"actual"`
	LQI    uint8  `json:"lqi"`
	Err    string `json:"error,omitempty"`
}

func (z *Zigbee) Status(ieee string) PlugStatus {
	z.mu.Lock()
	defer z.mu.Unlock()
	r := z.plugs[ieee]
	if r == nil {
		return PlugStatus{}
	}
	return PlugStatus{Online: !r.lastOK.IsZero() && now().Sub(r.lastOK) < plugOffline, Known: r.known, Actual: r.actual, LQI: r.lqi, Err: r.lastErr}
}

func (z *Zigbee) Info() (status, port, version string, permitLeft int) {
	z.mu.Lock()
	defer z.mu.Unlock()
	if left := z.permitUntil.Sub(now()); left > 0 {
		permitLeft = int(left.Seconds())
	}
	return z.status, z.port, z.version, permitLeft
}

func pumpName(p string) string {
	if p == pumpFloor {
		return "Floor pump"
	}
	return "Main pump"
}
