// Command heating switches a wood stove's circulation pumps through Zigbee
// plugs, from DS18B20 temperatures on a 1-Wire bus. It is built to run on a
// small OpenWrt router without internet: one static binary, no dependencies.
package main

import (
	_ "embed"
	"flag"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"heating/internal/onewire"
	"heating/internal/serial"
)

//go:embed ui/index.html
var indexHTML []byte

// The clock. The simulator replaces now and runs time faster; everything
// that waits on a period uses scaled or sleep so it keeps pace.
var (
	now   = time.Now
	speed = 1.0
)

func scaled(d time.Duration) time.Duration { return time.Duration(float64(d) / speed) }
func sleep(d time.Duration)                { time.Sleep(scaled(d)) }

type App struct {
	store   *Store
	sensors *Sensors
	zb      *Zigbee
	ctl     *Controller
	hist    *History
	events  *EventLog
	sim     *Sim
	started time.Time
	kick    chan struct{}

	mu          sync.Mutex
	main, floor Decision
	stability   Stability
}

func main() {
	configPath := flag.String("config", "heating.json", "configuration file, created on first run")
	dataDir := flag.String("data", "data", "directory for history and the event log")
	simMode := flag.Bool("sim", false, "run against a simulated stove, sensors and plugs")
	simSpeed := flag.Float64("sim-speed", 30, "with -sim: how many times faster than real time")
	flag.Parse()
	if *simMode { // keep simulated state away from the real files
		set := map[string]bool{}
		flag.Visit(func(f *flag.Flag) { set[f.Name] = true })
		if !set["config"] {
			*configPath = "sim.json"
		}
		if !set["data"] {
			*dataDir = "sim-data"
		}
	}

	store, err := loadConfig(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	cfg := store.Get()
	debug.SetMemoryLimit(int64(cfg.MemLimitMB) << 20)

	a := &App{store: store, kick: make(chan struct{}, 1)}
	if *simMode {
		speed = *simSpeed
		a.sim = newSim(store, speed)
		now = a.sim.Now
		cfg = store.Get()
	}
	a.started = now()
	if a.hist, err = openHistory(*dataDir, cfg.HistoryDays, cfg.HistoryRAMHours); err != nil {
		log.Fatal(err)
	}
	a.events = openEvents(filepath.Join(*dataDir, "events.log"))

	a.sensors = &Sensors{byID: map[string]*sensorState{}, rescan: make(chan struct{}, 1), convertWait: -1, events: a.events,
		interval: func() time.Duration { return time.Duration(store.Get().ReadIntervalSec) * time.Second },
		found:    a.sensorFound, open: openOneWire(store)}
	for _, s := range cfg.Sensors {
		a.sensors.byID[s.ID] = &sensorState{}
	}
	a.zb = newZigbee(store, a.events, openStick(store))
	if a.sim != nil {
		a.sensors.open = func() (onewire.Port, string, error) { return a.sim.bus, "simulated bus", nil }
		a.sensors.convertWait = 0
		a.zb.open = func() (io.ReadWriteCloser, string, error) { return a.sim.stick.Connect(), "simulated stick", nil }
		go a.sim.run()
	}

	// Restore the stove's recent history so a restart does not reset the
	// floor pump's stability window.
	a.ctl = NewController(a.started)
	var stoveIDs []string
	for _, s := range cfg.Sensors {
		if s.Role == roleStove {
			stoveIDs = append(stoveIDs, s.ID)
		}
	}
	a.hist.Column(stoveIDs, now().Add(-2*time.Hour), a.ctl.Seed)

	a.events.Add("Controller started (%s)", map[bool]string{true: "simulation", false: "hardware"}[a.sim != nil])
	go a.sensors.run()
	go a.zb.run()
	go a.controlLoop()

	srv := &http.Server{Addr: cfg.Listen, Handler: a.routes(), ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout: time.Minute, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	log.Printf("web page on %s", cfg.Listen)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	a.events.Add("Controller stopping; the plugs keep their state until it runs again")
	srv.Close()
}

func openOneWire(store *Store) func() (onewire.Port, string, error) {
	return func() (onewire.Port, string, error) {
		path, err := findPort(store.Get().OneWirePort, false)
		if err != nil {
			return nil, "", err
		}
		p, err := serial.Open(path, 115200)
		return p, path, err
	}
}

func openStick(store *Store) func() (io.ReadWriteCloser, string, error) {
	return func() (io.ReadWriteCloser, string, error) {
		path, err := findPort(store.Get().ZigbeePort, true)
		if err != nil {
			return nil, "", err
		}
		p, err := serial.Open(path, 115200)
		if err != nil {
			return nil, path, err
		}
		// On the ZBDongle-P, RTS drives the CC2652P's reset and DTR its
		// bootloader pin. Pulse reset with the bootloader pin released so the
		// chip restarts into the Zigbee firmware (zigpy-znp's default sequence).
		for _, rts := range []bool{false, true, false} {
			if err := p.SetModemLines(false, rts); err != nil {
				log.Printf("zigbee: setting RTS: %v", err)
			}
			time.Sleep(150 * time.Millisecond)
		}
		p.Flush()
		return p, path, nil
	}
}

func (a *App) sensorFound(id string) {
	a.store.Update(func(c *Config) error {
		if c.sensor(id) == nil {
			c.Sensors = append(c.Sensors, SensorConf{ID: id})
		}
		return nil
	})
	a.events.Add("New sensor %s on the bus; give it a name and a role", id)
}

func (a *App) kickControl() {
	select {
	case a.kick <- struct{}{}:
	default:
	}
}

func (a *App) controlLoop() {
	var recorded time.Time
	for {
		a.step()
		if t := now(); t.Sub(recorded) >= time.Minute {
			recorded = t.Truncate(time.Minute)
			a.record(t)
		}
		select {
		case <-time.After(scaled(time.Duration(a.store.Get().ReadIntervalSec) * time.Second)):
		case <-a.kick:
		}
	}
}

func (a *App) step() {
	cfg := a.store.Get()
	s := cfg.Control
	readings := a.sensors.Snapshot(time.Duration(s.SensorTimeoutSec) * time.Second)
	in := Inputs{Now: now(), MainMode: cfg.Modes[pumpMain], FloorMode: cfg.Modes[pumpFloor]}
	in.Stove, in.StoveOK = roleTemp(cfg, readings, roleStove)
	in.FloorReturn, in.FloorRetOK = roleTemp(cfg, readings, roleFloorReturn)
	m, f := a.ctl.Step(in, s)

	a.mu.Lock()
	pm, pf := a.main, a.floor
	a.main, a.floor, a.stability = m, f, a.ctl.Stability
	a.mu.Unlock()
	a.logChange(pumpMain, pm, m)
	a.logChange(pumpFloor, pf, f)
	if !m.Hold {
		a.zb.SetWant(pumpMain, m.On)
	}
	if !f.Hold {
		a.zb.SetWant(pumpFloor, f.On)
	}
}

// roleTemp is the highest valid reading among the sensors with a role. For
// the stove and the floor return, the highest is the cautious choice.
func roleTemp(cfg Config, rs []Reading, role string) (float64, bool) {
	best, ok := 0.0, false
	for _, r := range rs {
		if sc := cfg.sensor(r.ID); sc != nil && sc.Role == role && r.OK && (!ok || r.Temp > best) {
			best, ok = r.Temp, true
		}
	}
	return best, ok
}

func (a *App) logChange(pump string, prev, cur Decision) {
	if cur.Hold || prev.Since != 0 && prev.On == cur.On && prev.Forced == cur.Forced {
		return
	}
	state := "OFF"
	if cur.On {
		state = "ON"
	}
	a.events.Add("%s %s: %s", pumpName(pump), state, cur.Reason)
}

func (a *App) record(t time.Time) {
	timeout := time.Duration(a.store.Get().Control.SensorTimeoutSec) * time.Second
	vals := map[string]float64{}
	for _, r := range a.sensors.Snapshot(timeout) {
		vals[r.ID] = math.NaN()
		if r.OK {
			vals[r.ID] = r.Temp
		}
	}
	a.mu.Lock()
	for pump, d := range map[string]Decision{pumpMain: a.main, pumpFloor: a.floor} {
		vals["pump:"+pump] = math.NaN()
		if !d.Hold {
			vals["pump:"+pump] = map[bool]float64{true: 1, false: 0}[d.On]
		}
	}
	a.mu.Unlock()
	a.hist.Record(t, vals)
}
