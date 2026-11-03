// Command heating switches a wood stove's circulation pumps through Zigbee
// plugs, from DS18B20 temperatures on a 1-Wire bus. It is built to run on a
// small OpenWrt router without internet: one static binary, no dependencies.
// Built for js/wasm, it runs the simulator inside a web page instead.
package main

import (
	_ "embed"
	"math"
	"net/http"
	"path/filepath"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata" // the schedule's time zone; OpenWrt has no zoneinfo files

	"heating/internal/onewire"
)

//go:embed ui/index.html
var indexHTML []byte

// The clock. The simulator replaces now and runs time faster; everything
// that waits on a period uses scaled or sleep so it keeps pace.
var (
	now       = time.Now
	speedBits atomic.Uint64 // float64 bits; 0 means real time
)

func setSpeed(v float64) { speedBits.Store(math.Float64bits(v)) }

func scaled(d time.Duration) time.Duration {
	if v := math.Float64frombits(speedBits.Load()); v > 0 {
		return time.Duration(float64(d) / v)
	}
	return d
}

func sleep(d time.Duration) { time.Sleep(scaled(d)) }

type App struct {
	store   *Store
	sensors *Sensors
	zb      *Zigbee
	ctl     *Controller
	hist    *History
	events  *EventLog
	sim     *Sim
	cloud   atomic.Pointer[Cloud] // nil without remote access
	weather *Weather
	leds    *LEDs
	started time.Time
	kick    chan struct{}
	handler http.Handler
	dataDir string
	listen  string // the web page's address, set by main

	mu          sync.Mutex
	main, floor Decision
	stability   Stability
	target      HouseTarget
}

// newApp wires the program together and starts it. An empty configPath or
// dataDir keeps that state in memory only.
func newApp(configPath, dataDir string, sim bool, simSpeed float64) (*App, error) {
	store, err := loadConfig(configPath)
	if err != nil {
		return nil, err
	}
	cfg := store.Get()
	debug.SetMemoryLimit(int64(cfg.MemLimitMB) << 20)

	a := &App{store: store, kick: make(chan struct{}, 1)}
	if sim {
		setSpeed(simSpeed)
		a.sim = newSim(store, simSpeed)
		now = a.sim.Now
		cfg = store.Get()
	}
	a.started = now()
	if a.hist, err = openHistory(dataDir, cfg.HistoryDays, cfg.HistoryRAMHours); err != nil {
		return nil, err
	}
	eventsPath := ""
	if dataDir != "" {
		eventsPath = filepath.Join(dataDir, "events.log")
	}
	a.events = openEvents(eventsPath)

	a.sensors = &Sensors{byID: map[string]*sensorState{}, rescan: make(chan struct{}, 1), convertWait: -1, events: a.events,
		interval: func() time.Duration { return time.Duration(store.Get().Control.ReadIntervalSec) * time.Second },
		found:    a.sensorFound, open: openOneWire(store)}
	for _, s := range cfg.Sensors {
		a.sensors.byID[s.ID] = &sensorState{}
	}
	a.zb = newZigbee(store, a.events, openStick(store))
	a.weather = newWeather(store)
	a.leds = newLEDs()
	go a.weather.run()
	if a.sim != nil {
		a.sensors.open = func() (onewire.Port, string, error) { return a.sim.bus, "simulated bus", nil }
		a.sensors.convertWait = 0
		a.zb.open = a.sim.openStick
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

	a.events.Add(M("ev.started", M(map[bool]string{true: "ev.mode_sim", false: "ev.mode_hw"}[a.sim != nil])))
	go a.sensors.run()
	go a.zb.run()
	go a.controlLoop()
	a.handler = a.routes()
	a.dataDir = dataDir
	if c := cfg.Cloud; c.Project != "" && c.House != "" && c.Email != "" {
		a.startCloud(c)
	}
	return a, nil
}

func (a *App) startCloud(c CloudConf) {
	cl := newCloud(a, c, a.dataDir)
	a.cloud.Store(cl)
	go cl.run()
}

// clockOK reports whether the clock can be trusted for the schedule: set by
// NTP, or agreeing with Google's servers, or simulated.
func (a *App) clockOK() bool {
	c := a.cloud.Load()
	return a.sim != nil || clockSynced() || c != nil && c.TimeOK()
}

func (a *App) sensorFound(id string) {
	a.store.Update(func(c *Config) error {
		if c.sensor(id) == nil {
			c.Sensors = append(c.Sensors, SensorConf{ID: id})
		}
		return nil
	})
	a.events.Add(M("ev.new_sensor", id))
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
			a.leds.Reassert() // in case OpenWrt's led service set a light back
		}
		select {
		case <-time.After(scaled(time.Duration(a.store.Get().Control.ReadIntervalSec) * time.Second)):
		case <-a.kick:
		}
	}
}

// readings returns every sensor's state with its calibration offset applied.
func (a *App) readings(cfg Config) []Reading {
	rs := a.sensors.Snapshot(time.Duration(cfg.Control.SensorTimeoutSec) * time.Second)
	for i := range rs {
		if sc := cfg.sensor(rs[i].ID); sc != nil && sc.Offset != 0 && rs[i].Age >= 0 {
			rs[i].Temp = math.Round((rs[i].Temp+sc.Offset)*100) / 100
		}
	}
	return rs
}

func (a *App) step() {
	cfg := a.store.Get()
	rs := a.readings(cfg)
	in := Inputs{Now: now(), MainMode: cfg.Modes[pumpMain], FloorMode: cfg.Modes[pumpFloor]}
	in.Stove, in.StoveOK = roleValue(cfg, rs, roleStove)
	in.FloorReturn, in.FloorRetOK = roleValue(cfg, rs, roleFloorReturn)
	in.Room, in.RoomOK = roleValue(cfg, rs, roleRoom)
	in.HouseReturn, in.HouseRetOK = roleValue(cfg, rs, roleHouseReturn)
	ht := cfg.houseTarget(in.Now, a.clockOK())
	set := cfg.Control
	set.RoomTarget = ht.Target // the schedule's, or the fixed one
	m, f := a.ctl.Step(in, set)

	a.mu.Lock()
	pm, pf := a.main, a.floor
	a.main, a.floor, a.stability, a.target = m, f, a.ctl.Stability, ht
	a.mu.Unlock()
	a.logChange(pumpMain, pm, m)
	a.logChange(pumpFloor, pf, f)
	if !m.Hold {
		a.zb.SetWant(pumpMain, m.On)
	}
	if !f.Hold {
		a.zb.SetWant(pumpFloor, f.On)
	}
	a.leds.Apply(ledMap(cfg, availableLEDs()), a.ledStates(cfg, rs, m, f))
}

// roleValue combines the valid readings of the sensors with a role. For the
// stove and the floor return it takes the highest, the cautious choice; for
// the room, the average.
func roleValue(cfg Config, rs []Reading, role string) (float64, bool) {
	var best, sum float64
	n := 0
	for _, r := range rs {
		if sc := cfg.sensor(r.ID); sc != nil && sc.Role == role && r.OK {
			if n == 0 || r.Temp > best {
				best = r.Temp
			}
			sum += r.Temp
			n++
		}
	}
	if role == roleRoom && n > 0 {
		return math.Round(sum/float64(n)*100) / 100, true
	}
	return best, n > 0
}

func (a *App) logChange(pump string, prev, cur Decision) {
	if cur.Hold || prev.Since != 0 && prev.On == cur.On && prev.Forced == cur.Forced {
		return
	}
	a.events.Add(M("ev.pump_change", M("pump."+pump), onOff(cur.On), cur.Why))
}

func (a *App) record(t time.Time) {
	vals := map[string]float64{}
	for _, r := range a.readings(a.store.Get()) {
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
	if temp, _, ok := a.weather.Now(); ok {
		vals["weather:outdoor"] = temp
	}
	a.hist.Record(t, vals)
}
