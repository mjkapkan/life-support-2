package main

import (
	"errors"
	"io"
	"math"
	"math/rand"
	"sort"
	"sync"
	"time"

	"heating/internal/onewire"
	"heating/internal/znp"
)

// Sim is a stove and a house wired to simulated sensors and plugs, so the
// whole program, protocols included, runs without hardware (-sim, and the
// browser build).
type Sim struct {
	mu        sync.Mutex
	store     *Store
	bus       *onewire.SimPort
	stick     *znp.Fake
	roms      map[string]onewire.ROM // by role
	baseReal  time.Time
	baseSim   time.Time
	speed     float64
	fireStart time.Time
	faults    map[string]bool // "sensor:<role>", "plug:<pump>"
	fire      float64         // kW, for the page

	stove, rad, houseRet, floorSup, floorRet, slab, room, out float64
}

var simSensors = []struct {
	role   string
	serial uint64
}{
	{roleStove, 1}, {roleHouseReturn, 2}, {roleFloorSupply, 3},
	{roleFloorReturn, 4}, {roleRoom, 5}, {roleOutdoor, 6},
}

// Two plugs start paired to the pumps; the third joins when pairing is opened.
var simPlugs = []struct {
	pump, vendor, model string
	ieee                uint64
}{
	{pumpMain, "IKEA of Sweden", "TRETAKT Smart plug", 0x000D6FFFFE5A1001},
	{pumpFloor, "SONOFF", "BASICZBR3", 0x00124B0024C1F002},
	{"", "IKEA of Sweden", "TRETAKT Smart plug", 0x000D6FFFFE5A1003},
}

func newSim(store *Store, speed float64) *Sim {
	t := time.Now()
	s := &Sim{store: store, bus: onewire.NewSimPort(), stick: znp.NewFake(), roms: map[string]onewire.ROM{},
		baseReal: t, baseSim: t, speed: speed, fireStart: t, faults: map[string]bool{},
		stove: 30, rad: 24, houseRet: 22, floorSup: 23, floorRet: 23, slab: 23, room: 21, out: -2}
	start := map[string]float64{roleStove: s.stove, roleHouseReturn: s.houseRet, roleFloorSupply: s.floorSup,
		roleFloorReturn: s.floorRet, roleRoom: s.room, roleOutdoor: s.out}
	for _, d := range simSensors {
		r := onewire.SimROM(d.serial)
		s.roms[d.role] = r
		s.bus.AddDevice(r, start[d.role])
	}
	cfg := store.Get()
	fresh := len(cfg.Sensors) == 0 && len(cfg.Plugs) == 0
	nwk := map[uint64]uint16{}
	for _, p := range simPlugs {
		nwk[p.ieee] = s.stick.AddPlug(p.ieee, p.vendor, p.model)
		if cfg.plug(ieeeString(p.ieee)) != nil || fresh && p.pump != "" {
			s.stick.MarkJoined(p.ieee) // real plugs stay joined across restarts
		}
	}
	if fresh {
		store.Update(func(c *Config) error {
			for _, d := range simSensors {
				// No names: the page then shows each role in the reader's language.
				c.Sensors = append(c.Sensors, SensorConf{ID: s.roms[d.role].String(), Role: d.role})
			}
			for _, p := range simPlugs {
				if p.pump != "" {
					c.Plugs = append(c.Plugs, PlugConf{IEEE: ieeeString(p.ieee), NWK: nwk[p.ieee], EP: 1, Switch: true,
						Role: p.pump, Vendor: p.vendor, Model: p.model})
				}
			}
			return nil
		})
	}
	return s
}

func (s *Sim) openStick() (io.ReadWriteCloser, string, error) {
	return s.stick.Connect(), "simulated stick", nil
}

func (s *Sim) Now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clock()
}

func (s *Sim) clock() time.Time {
	return s.baseSim.Add(time.Duration(float64(time.Since(s.baseReal)) * s.speed))
}

func (s *Sim) run() {
	last := s.Now()
	for range time.Tick(250 * time.Millisecond) {
		t := s.Now()
		if dt := math.Min(t.Sub(last).Seconds(), 30); dt > 0 {
			s.step(t, dt)
		}
		last = t
	}
}

func (s *Sim) relayOn(pump string) bool {
	cfg := s.store.Get()
	if p := cfg.plugFor(pump); p != nil {
		on, _ := s.stick.Plug(parseIEEE(p.IEEE))
		return on
	}
	return false
}

// firePower is the heat from one load of wood, in kW: it catches over half an
// hour, burns for two and a half, then dies down.
func firePower(d time.Duration) float64 {
	m := d.Minutes()
	switch {
	case m < 0:
		return 0
	case m < 30:
		return 16 * m / 30
	case m < 180:
		return 16
	}
	return 16 * math.Exp(-(m-180)/30)
}

// step advances the house by dt simulated seconds. Heat flows are in kW and
// heat capacities in kJ/K, so dT = power*dt/capacity. The main pump feeds the
// radiators, which warm the house; the floor pump feeds the floor screed.
func (s *Sim) step(t time.Time, dt float64) {
	mainOn, floorOn := s.relayOn(pumpMain), s.relayOn(pumpFloor)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fire = firePower(t.Sub(s.fireStart))
	s.out = -2 + 3*math.Sin(2*math.Pi*(float64(t.Hour())+float64(t.Minute())/60-9)/24)
	gravity := 0.05 * (s.stove - s.rad) // circulates without a pump, but slowly
	var toRad, toFloor float64
	if mainOn {
		toRad = 0.5 * (s.stove - s.rad)
	}
	if floorOn {
		toFloor = 0.06 * (s.stove - s.slab)
	}
	radiate := 0.3 * (s.rad - s.room)
	s.stove += (s.fire - gravity - toRad - toFloor) * dt / 420                  // ~100 l of water
	s.rad += (gravity + toRad - radiate) * dt / 1000                            // radiators and their water
	s.slab += (toFloor - 0.5*(s.slab-s.room)) * dt / 9000                       // floor screed
	s.room += (radiate + 0.5*(s.slab-s.room) - 0.35*(s.room-s.out)) * dt / 8000 // the house
	relax := func(v *float64, target, tau float64) { *v += (target - *v) * math.Min(1, dt/tau) }
	if mainOn {
		relax(&s.houseRet, s.rad-3, 60)
	} else {
		relax(&s.houseRet, s.rad-6, 300)
	}
	if floorOn {
		relax(&s.floorSup, s.stove-1, 60)
		relax(&s.floorRet, s.slab+0.25*(s.stove-s.slab), 240)
	} else {
		relax(&s.floorSup, s.slab+2, 600)
		relax(&s.floorRet, s.slab+1, 600)
	}
	for role, v := range map[string]float64{roleStove: s.stove, roleHouseReturn: s.houseRet, roleFloorSupply: s.floorSup,
		roleFloorReturn: s.floorRet, roleRoom: s.room, roleOutdoor: s.out} {
		s.bus.SetTemp(s.roms[role], v+(rand.Float64()-0.5)*0.1)
	}
}

type simStatus struct {
	Speed  float64  `json:"speed"`
	FireKW float64  `json:"fire_kw"`
	Faults []string `json:"faults"`
}

func (s *Sim) Status() *simStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := &simStatus{Speed: s.speed, FireKW: math.Round(s.fire*10) / 10, Faults: []string{}}
	for f, on := range s.faults {
		if on {
			st.Faults = append(st.Faults, f)
		}
	}
	sort.Strings(st.Faults)
	return st
}

// simRequest drives the simulation from the page:
// {"speed":60}, {"wood":true}, {"stove":95},
// {"sensor":"stove","present":false}, {"plug":"main","online":false}.
type simRequest struct {
	Speed   *float64 `json:"speed"`
	Wood    bool     `json:"wood"`
	Stove   *float64 `json:"stove"`
	Sensor  string   `json:"sensor"`
	Present *bool    `json:"present"`
	Plug    string   `json:"plug"`
	Online  *bool    `json:"online"`
}

func (s *Sim) control(r simRequest) error {
	if r.Speed != nil && (*r.Speed < 1 || *r.Speed > 600) {
		return errors.New("speed must be 1 to 600")
	}
	if r.Sensor != "" && r.Present != nil {
		rom, ok := s.roms[r.Sensor]
		if !ok {
			return errors.New("unknown sensor role")
		}
		s.bus.SetPresent(rom, *r.Present)
	}
	if r.Plug != "" && r.Online != nil {
		var ieee uint64
		for _, p := range simPlugs {
			if p.pump != "" && p.pump == r.Plug {
				ieee = p.ieee
			}
		}
		if ieee == 0 {
			return errors.New("plug must be main or floor")
		}
		s.stick.SetOffline(ieee, !*r.Online)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Sensor != "" && r.Present != nil {
		s.faults["sensor:"+r.Sensor] = !*r.Present
	}
	if r.Plug != "" && r.Online != nil {
		s.faults["plug:"+r.Plug] = !*r.Online
	}
	if r.Stove != nil {
		s.stove = *r.Stove
	}
	if r.Wood {
		// A fresh load on hot embers catches quickly: skip most of the slow start.
		s.fireStart = s.clock()
		if s.stove > 50 {
			s.fireStart = s.fireStart.Add(-20 * time.Minute)
		}
	}
	if r.Speed != nil {
		s.baseSim, s.baseReal, s.speed = s.clock(), time.Now(), *r.Speed
		setSpeed(*r.Speed)
	}
	return nil
}
