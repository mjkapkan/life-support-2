package znp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"
)

// MT subsystems and commands, from the Z-Stack Monitor and Test API.
const (
	subSYS    = 0x01
	subAF     = 0x04
	subZDO    = 0x05
	subUTIL   = 0x07
	subAPPCNF = 0x0F

	sysResetReq   = 0x00
	sysPing       = 0x01
	sysVersion    = 0x02
	sysNVItemInit = 0x07
	sysNVRead     = 0x08
	sysNVWrite    = 0x09
	sysResetInd   = 0x80

	afRegister    = 0x00
	afDataRequest = 0x01
	afDataConfirm = 0x80
	afIncomingMsg = 0x81

	zdoNwkAddrReq        = 0x00
	zdoSimpleDescReq     = 0x04
	zdoActiveEPReq       = 0x05
	zdoMgmtPermitJoinReq = 0x36
	zdoStartupFromApp    = 0x40
	zdoNwkAddrRsp        = 0x80
	zdoSimpleDescRsp     = 0x84
	zdoActiveEPRsp       = 0x85
	zdoMgmtPermitJoinRsp = 0xB6
	zdoStateChangeInd    = 0xC0
	zdoEndDeviceAnnceInd = 0xC1
	zdoLeaveInd          = 0xC9
	zdoTCDevInd          = 0xCA

	utilGetDeviceInfo = 0x00

	appcnfBDBStartCommissioning = 0x05
	appcnfBDBSetChannel         = 0x08
)

// OSAL NV items (ZComDef.h), plus the marker zigbee-herdsman and zigpy-znp use
// to tell a stick they configured from a factory-fresh one.
const (
	nvStartupOption    = 0x0003
	nvExtendedPanID    = 0x002D
	nvAPSUseExtPanID   = 0x0047
	nvHasConfigured    = 0x0060 // ZNP_HAS_CONFIGURED_ZSTACK3, 0x55 once formed
	nvPreCfgKey        = 0x0062
	nvPreCfgKeysEnable = 0x0063
	nvPanID            = 0x0083
	nvChanList         = 0x0084
	nvLogicalType      = 0x0087
	nvZDODirectCB      = 0x008F
)

const devZBCoord = 9 // ZDO device state: running as coordinator

// Network identifies the Zigbee network the coordinator forms and keeps.
type Network struct {
	Channel  uint8
	PanID    uint16
	ExtPanID [8]byte
	Key      [16]byte
}

// Events delivered on Coordinator.Events.
type (
	// Announce: a device joined or rejoined and told us its short address.
	Announce struct {
		NWK  uint16
		IEEE uint64
	}
	// Joining: the trust centre let a device in; its announce follows.
	Joining struct {
		NWK  uint16
		IEEE uint64
	}
	Left struct{ IEEE uint64 }
	// Message is an application frame from a device (ZCL for our clusters).
	Message struct {
		NWK     uint16
		EP      uint8
		Cluster uint16
		LQI     uint8
		Data    []byte
	}
	StateChange struct{ State byte }
)

// Coordinator is a started Z-Stack coordinator.
type Coordinator struct {
	c       *Conn
	events  chan any
	mu      sync.Mutex
	trans   byte
	IEEE    uint64
	Version string
	Logf    func(format string, args ...any)
}

func New(rw io.ReadWriter, logf func(string, ...any)) *Coordinator {
	z := &Coordinator{c: newConn(rw), events: make(chan any, 32), Logf: logf}
	go z.dispatch()
	return z
}

func (z *Coordinator) Events() <-chan any    { return z.events }
func (z *Coordinator) Done() <-chan struct{} { return z.c.done }
func (z *Coordinator) Err() error            { return z.c.Err() }

func (z *Coordinator) dispatch() {
	for {
		select {
		case f := <-z.c.events:
			if ev := parseEvent(f); ev != nil {
				select {
				case z.events <- ev:
				default:
					z.Logf("znp: event queue full, dropped %T", ev)
				}
			}
		case <-z.c.done:
			return
		}
	}
}

func parseEvent(f Frame) any {
	d := f.Data
	switch {
	case f.Sub == subAF && f.Cmd == afIncomingMsg && len(d) >= 17:
		// GroupId(2) ClusterId(2) SrcAddr(2) SrcEP DstEP WasBroadcast LQI SecurityUse Timestamp(4) TransSeq Len Data
		n := int(d[16])
		if len(d) < 17+n {
			return nil
		}
		return Message{NWK: le16(d[4:]), EP: d[6], Cluster: le16(d[2:]), LQI: d[9], Data: d[17 : 17+n]}
	case f.Sub == subZDO && f.Cmd == zdoEndDeviceAnnceInd && len(d) >= 12:
		// SrcAddr(2) NwkAddr(2) IEEE(8) Capabilities
		return Announce{NWK: le16(d[2:]), IEEE: le64(d[4:])}
	case f.Sub == subZDO && f.Cmd == zdoTCDevInd && len(d) >= 10:
		// SrcNwk(2) SrcIEEE(8) ParentNwk(2)
		return Joining{NWK: le16(d), IEEE: le64(d[2:])}
	case f.Sub == subZDO && f.Cmd == zdoLeaveInd && len(d) >= 10:
		// SrcAddr(2) ExtAddr(8) Request Remove Rejoin
		return Left{IEEE: le64(d[2:])}
	case f.Sub == subZDO && f.Cmd == zdoStateChangeInd && len(d) >= 1:
		return StateChange{State: d[0]}
	}
	return nil
}

// status turns the leading status byte of an SRSP into an error. Codes in
// ok are accepted as success too.
func status(d []byte, err error, ok ...byte) error {
	if err != nil {
		return err
	}
	if len(d) == 0 {
		return errors.New("znp: empty reply")
	}
	if d[0] != 0 && !slices.Contains(ok, d[0]) {
		return StatusError(d[0])
	}
	return nil
}

// StatusError is a Z-Stack status code, e.g. 0xE9 (MAC: no ACK) or 0xCD (no route).
type StatusError byte

func (s StatusError) Error() string { return fmt.Sprintf("znp: status 0x%02X", byte(s)) }

// Start brings the stick up as coordinator of nw, forming the network first if
// the stick does not hold it yet.
func (z *Coordinator) Start(nw Network) error {
	if err := z.wake(); err != nil {
		return err
	}
	if v, err := z.c.Request(subSYS, sysVersion, nil); err == nil && len(v) >= 5 {
		z.Version = versionString(v)
		if v[1] != 1 {
			z.Logf("znp: product id %d; this code is written for Z-Stack 3.x.0 (1)", v[1])
		}
	}
	ok, err := z.configured(nw)
	if err != nil {
		return err
	}
	if !ok {
		z.Logf("znp: forming network on channel %d, PAN %04X", nw.Channel, nw.PanID)
		if err := z.form(nw); err != nil {
			return fmt.Errorf("znp: forming network: %w", err)
		}
	}
	// ZDO replies (active endpoints, simple descriptors) must come to us as
	// AREQs; the stick reads this item at boot, so set it before the reset.
	if err := z.ensureNV(nvZDODirectCB, []byte{1}); err != nil {
		return err
	}
	if err := z.reset(); err != nil {
		return err
	}
	if err := z.startup(); err != nil {
		return err
	}
	// Endpoint 1, Home Automation profile, device 0x0005; Basic and On/Off in
	// and out so replies and reports from plugs are passed up to us.
	reg := []byte{1, 0x04, 0x01, 0x05, 0x00, 0, 0, 2, 0x00, 0x00, 0x06, 0x00, 2, 0x00, 0x00, 0x06, 0x00}
	d, err := z.c.Request(subAF, afRegister, reg)
	if err := status(d, err, 0xB8); err != nil { // 0xB8: already registered
		return fmt.Errorf("znp: registering endpoint: %w", err)
	}
	if d, err := z.c.Request(subUTIL, utilGetDeviceInfo, nil); err == nil && len(d) >= 9 {
		z.IEEE = le64(d[1:])
	}
	return nil
}

// versionString describes a SYS_VERSION reply: TransportRev Product Major Minor Maint [Revision(4)].
func versionString(v []byte) string {
	s := fmt.Sprintf("Z-Stack product %d, %d.%d.%d", v[1], v[2], v[3], v[4])
	if len(v) >= 9 {
		s += fmt.Sprintf(" build %d", binary.LittleEndian.Uint32(v[5:]))
	}
	return s
}

// ProbeInfo is what Probe found on the stick.
type ProbeInfo struct {
	Version    string
	Product    byte   // 1 = Z-Stack 3.x.0, what this package is written for
	IEEE       uint64 // the stick's own address
	State      byte   // ZDO device state; 9 = running as coordinator
	Configured bool   // a network formed by this program, zigbee2mqtt or ZHA is stored
	PanID      uint16
	Channels   uint32 // channel mask
}

// Probe checks that the stick answers and reports its firmware and stored
// network, without writing anything to it.
func (z *Coordinator) Probe() (ProbeInfo, error) {
	var p ProbeInfo
	if err := z.wake(); err != nil {
		return p, err
	}
	v, err := z.c.Request(subSYS, sysVersion, nil)
	if err != nil {
		return p, err
	}
	if len(v) >= 5 {
		p.Product, p.Version = v[1], versionString(v)
	}
	if d, err := z.c.Request(subUTIL, utilGetDeviceInfo, nil); err == nil && len(d) >= 13 {
		p.IEEE, p.State = le64(d[1:]), d[12]
	}
	if v, err := z.nvRead(nvHasConfigured); err == nil {
		p.Configured = bytes.Equal(v, []byte{0x55})
	}
	if v, _ := z.nvRead(nvPanID); len(v) == 2 {
		p.PanID = le16(v)
	}
	if v, _ := z.nvRead(nvChanList); len(v) == 4 {
		p.Channels = binary.LittleEndian.Uint32(v)
	}
	return p, nil
}

// wake gets the attention of the application firmware. 0xEF tells the CC2652
// serial bootloader to jump to the application; a running application ignores
// it because it is not a frame start.
func (z *Coordinator) wake() error {
	var err error
	for i := 0; i < 5; i++ {
		if err = z.c.writeRaw([]byte{0xEF}); err != nil {
			return err
		}
		time.Sleep(500 * time.Millisecond)
		if _, err = z.c.RequestTimeout(subSYS, sysPing, nil, 2*time.Second); err == nil {
			return nil
		}
	}
	return fmt.Errorf("znp: stick does not answer: %w", err)
}

func (z *Coordinator) Ping() error {
	_, err := z.c.Request(subSYS, sysPing, nil)
	return err
}

func (z *Coordinator) configured(nw Network) (bool, error) {
	for _, it := range []struct {
		id   uint16
		want []byte
	}{
		{nvHasConfigured, []byte{0x55}},
		{nvPanID, le16b(nw.PanID)},
		{nvExtendedPanID, nw.ExtPanID[:]},
		{nvChanList, le32b(1 << nw.Channel)},
	} {
		v, err := z.nvRead(it.id)
		if err != nil {
			return false, err
		}
		if !bytes.Equal(v, it.want) {
			return false, nil
		}
	}
	return true, nil
}

func (z *Coordinator) form(nw Network) error {
	if err := z.nvWrite(nvStartupOption, []byte{0x02}); err != nil { // clear network state at next boot
		return err
	}
	if err := z.reset(); err != nil {
		return err
	}
	mask := le32b(1 << nw.Channel)
	for _, it := range []struct {
		id uint16
		v  []byte
	}{
		{nvLogicalType, []byte{0x00}}, // coordinator
		{nvPreCfgKeysEnable, []byte{0x01}},
		{nvPreCfgKey, nw.Key[:]},
		{nvZDODirectCB, []byte{0x01}},
		{nvChanList, mask},
		{nvPanID, le16b(nw.PanID)},
		{nvExtendedPanID, nw.ExtPanID[:]},
		{nvAPSUseExtPanID, nw.ExtPanID[:]},
	} {
		if err := z.nvWrite(it.id, it.v); err != nil {
			return fmt.Errorf("NV item %04X: %w", it.id, err)
		}
	}
	if err := status(z.c.Request(subAPPCNF, appcnfBDBSetChannel, append([]byte{1}, mask...))); err != nil {
		return err
	}
	if err := status(z.c.Request(subAPPCNF, appcnfBDBSetChannel, []byte{0, 0, 0, 0, 0})); err != nil {
		return err
	}
	w := z.c.Expect(subZDO, zdoStateChangeInd, func(d []byte) bool { return len(d) > 0 && d[0] == devZBCoord })
	if err := status(z.c.Request(subAPPCNF, appcnfBDBStartCommissioning, []byte{0x04})); err != nil { // network formation
		w.Cancel()
		return err
	}
	if _, err := w.Wait(60 * time.Second); err != nil {
		return err
	}
	init := []byte{byte(nvHasConfigured), byte(nvHasConfigured >> 8), 1, 0, 1, 0x55}
	d, err := z.c.Request(subSYS, sysNVItemInit, init)
	if err := status(d, err, 0x09); err != nil { // 0x09: item created
		return err
	}
	return z.nvWrite(nvHasConfigured, []byte{0x55})
}

func (z *Coordinator) reset() error {
	w := z.c.Expect(subSYS, sysResetInd, nil)
	if err := z.c.Send(subSYS, sysResetReq, []byte{1}); err != nil { // soft reset
		w.Cancel()
		return err
	}
	if _, err := w.Wait(15 * time.Second); err != nil {
		return fmt.Errorf("znp: reset: %w", err)
	}
	return nil
}

func (z *Coordinator) startup() error {
	w := z.c.Expect(subZDO, zdoStateChangeInd, func(d []byte) bool { return len(d) > 0 && d[0] == devZBCoord })
	d, err := z.c.Request(subZDO, zdoStartupFromApp, []byte{100, 0})
	if err != nil {
		w.Cancel()
		return err
	}
	if len(d) > 0 && d[0] == 2 {
		w.Cancel()
		return errors.New("znp: stick has no network to start")
	}
	if _, err := w.Wait(30 * time.Second); err != nil {
		// The indication may have gone out before we listened; ask directly.
		// DeviceInfo: Status IEEE(8) Short(2) Type State ...
		if info, ierr := z.c.Request(subUTIL, utilGetDeviceInfo, nil); ierr == nil && len(info) >= 13 && info[12] == devZBCoord {
			return nil
		}
		return fmt.Errorf("znp: network did not start: %w", err)
	}
	return nil
}

func (z *Coordinator) nvRead(id uint16) ([]byte, error) {
	d, err := z.c.Request(subSYS, sysNVRead, []byte{byte(id), byte(id >> 8), 0})
	if err != nil {
		return nil, err
	}
	if len(d) < 2 || d[0] != 0 { // item does not exist
		return nil, nil
	}
	n := int(d[1])
	if len(d) < 2+n {
		return nil, errors.New("znp: short NV read")
	}
	return d[2 : 2+n], nil
}

func (z *Coordinator) nvWrite(id uint16, v []byte) error {
	return status(z.c.Request(subSYS, sysNVWrite, append([]byte{byte(id), byte(id >> 8), 0, byte(len(v))}, v...)))
}

// ensureNV writes an item only if it differs, to spare the stick's flash.
func (z *Coordinator) ensureNV(id uint16, v []byte) error {
	cur, err := z.nvRead(id)
	if err != nil || bytes.Equal(cur, v) {
		return err
	}
	return z.nvWrite(id, v)
}

// PermitJoin opens the network for new devices on the coordinator and on
// every router (so a plug can join through the nearest one).
func (z *Coordinator) PermitJoin(seconds uint8) error {
	// AddrMode Dst(2) Duration TCSignificance
	if err := status(z.c.Request(subZDO, zdoMgmtPermitJoinReq, []byte{0x02, 0x00, 0x00, seconds, 0x01})); err != nil {
		return err
	}
	return status(z.c.Request(subZDO, zdoMgmtPermitJoinReq, []byte{0x0F, 0xFC, 0xFF, seconds, 0x01}))
}

// ActiveEndpoints asks a device which endpoints it has.
func (z *Coordinator) ActiveEndpoints(nwk uint16) ([]byte, error) {
	w := z.c.Expect(subZDO, zdoActiveEPRsp, func(d []byte) bool { return len(d) >= 3 && le16(d) == nwk })
	if err := status(z.c.Request(subZDO, zdoActiveEPReq, []byte{byte(nwk), byte(nwk >> 8), byte(nwk), byte(nwk >> 8)})); err != nil {
		w.Cancel()
		return nil, err
	}
	d, err := w.Wait(10 * time.Second)
	if err != nil {
		return nil, err
	}
	// SrcAddr(2) Status NwkAddr(2) Count EPs...
	if d[2] != 0 {
		return nil, StatusError(d[2])
	}
	if len(d) < 6 || len(d) < 6+int(d[5]) {
		return nil, errors.New("znp: short active endpoint reply")
	}
	return d[6 : 6+int(d[5])], nil
}

// SimpleDesc describes one endpoint.
type SimpleDesc struct {
	EP              uint8
	Profile, Device uint16
	In, Out         []uint16
}

func (z *Coordinator) SimpleDescriptor(nwk uint16, ep uint8) (SimpleDesc, error) {
	var s SimpleDesc
	w := z.c.Expect(subZDO, zdoSimpleDescRsp, func(d []byte) bool { return len(d) >= 3 && le16(d) == nwk })
	if err := status(z.c.Request(subZDO, zdoSimpleDescReq, []byte{byte(nwk), byte(nwk >> 8), byte(nwk), byte(nwk >> 8), ep})); err != nil {
		w.Cancel()
		return s, err
	}
	d, err := w.Wait(10 * time.Second)
	if err != nil {
		return s, err
	}
	// SrcAddr(2) Status NwkAddr(2) Len EP Profile(2) Device(2) Version NumIn In... NumOut Out...
	if d[2] != 0 {
		return s, StatusError(d[2])
	}
	short := errors.New("znp: short simple descriptor")
	if len(d) < 13 {
		return s, short
	}
	s.EP, s.Profile, s.Device = d[6], le16(d[7:]), le16(d[9:])
	p := 12
	for _, list := range []*[]uint16{&s.In, &s.Out} {
		if p >= len(d) {
			return s, short
		}
		n := int(d[p])
		p++
		if p+2*n > len(d) {
			return s, short
		}
		for i := 0; i < n; i++ {
			*list = append(*list, le16(d[p+2*i:]))
		}
		p += 2 * n
	}
	return s, nil
}

// NwkAddr looks up a device's current short address from its IEEE address.
func (z *Coordinator) NwkAddr(ieee uint64) (uint16, error) {
	w := z.c.Expect(subZDO, zdoNwkAddrRsp, func(d []byte) bool { return len(d) >= 11 && le64(d[1:]) == ieee })
	req := binary.LittleEndian.AppendUint64(nil, ieee)
	if err := status(z.c.Request(subZDO, zdoNwkAddrReq, append(req, 0, 0))); err != nil {
		w.Cancel()
		return 0, err
	}
	d, err := w.Wait(10 * time.Second)
	if err != nil {
		return 0, err
	}
	// Status IEEE(8) NwkAddr(2) ...
	if d[0] != 0 {
		return 0, StatusError(d[0])
	}
	return le16(d[9:]), nil
}

// Send delivers an application frame to a device and waits for the APS
// acknowledgement, so success means the device received it.
func (z *Coordinator) Send(nwk uint16, ep uint8, cluster uint16, payload []byte) error {
	z.mu.Lock()
	z.trans++
	id := z.trans
	z.mu.Unlock()
	w := z.c.Expect(subAF, afDataConfirm, func(d []byte) bool { return len(d) >= 3 && d[2] == id })
	// DstAddr(2) DstEP SrcEP Cluster(2) TransID Options Radius Len Data; options 0x10 = APS ACK
	req := []byte{byte(nwk), byte(nwk >> 8), ep, 1, byte(cluster), byte(cluster >> 8), id, 0x10, 30, byte(len(payload))}
	if err := status(z.c.Request(subAF, afDataRequest, append(req, payload...))); err != nil {
		w.Cancel()
		return err
	}
	d, err := w.Wait(15 * time.Second)
	if err != nil {
		return err
	}
	if d[0] != 0 {
		return StatusError(d[0])
	}
	return nil
}

func le16(b []byte) uint16  { return binary.LittleEndian.Uint16(b) }
func le64(b []byte) uint64  { return binary.LittleEndian.Uint64(b) }
func le16b(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
func le32b(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
