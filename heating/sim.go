package main

import (
	"errors"
	"math"
	"math/rand"
	"sync"
	"time"

	"heating/internal/onewire"
	"heating/internal/znp"
)

// Sim is a stove and a house wired to simulated sensors and plugs, so the
// whole program, protocols included, runs without hardware (-sim).
type Sim struct {
	mu        sync.Mutex
	store     *Store
	bus       *onewire.SimPort
	stick     *znp.Fake
	roms      map[string]onewire.ROM // by role
	realStart time.Time
	simStart  time.Time
	speed     float64

	stove, stoveRet, floorSup, floorRet, slab, room float64
}

var simSensors = []struct {
	role, name string
	serial     uint64
}{
	{roleStove, "Stove flow", 1},
	{roleStoveReturn, "Stove return", 2},
	{roleFloorSupply, "Floor supply", 3},
	{roleFloorReturn, "Floor return", 4},
	{roleRoom, "Living room", 5},
	{roleOutdoor, "Outdoor", 6},
}

var simPlugs = map[string]uint64{pumpMain: 0x000D6FFFFE5A1001, pumpFloor: 0x00124B0024C1F002}

func newSim(store *Store, speed float64) *Sim {
	t := time.Now()
	s := &Sim{store: store, bus: onewire.NewSimPort(), stick: znp.NewFake(), roms: map[string]onewire.ROM{},
		realStart: t, simStart: t, speed: speed,
		stove: 30, stoveRet: 28, floorSup: 22, floorRet: 22, slab: 22, room: 20}
	for _, d := range simSensors {
		r := onewire.SimROM(d.serial)
		s.roms[d.role] = r
		s.bus.AddDevice(r, 20)
	}
	s.stick.AddPlug(simPlugs[pumpMain], "IKEA of Sweden", "TRETAKT Smart plug")
	s.stick.AddPlug(simPlugs[pumpFloor], "SONOFF", "BASICZBR3")
	cfg := store.Get()
	for _, ieee := range simPlugs {
		if cfg.plug(ieeeString(ieee)) != nil { // paired in an earlier run
			s.stick.MarkJoined(ieee)
		}
	}
	store.Update(func(c *Config) error {
		if len(c.Sensors) == 0 { // name the sensors on the first run
			for _, d := range simSensors {
				c.Sensors = append(c.Sensors, SensorConf{ID: s.roms[d.role].String(), Name: d.name, Role: d.role})
			}
		}
		return nil
	})
	return s
}

func (s *Sim) Now() time.Time {
	return s.simStart.Add(time.Duration(float64(time.Since(s.realStart)) * s.speed))
}

func (s *Sim) run() {
	const dt = 10 // simulated seconds per step
	for range time.Tick(scaled(dt * time.Second)) {
		s.step(dt)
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

// firePower is the heat from one load of wood over a 6-hour cycle, in kW.
func firePower(d time.Duration) float64 {
	m := math.Mod(d.Minutes(), 360)
	switch {
	case m < 30:
		return 16 * m / 30
	case m < 180:
		return 16
	case m < 270:
		return 16 * math.Exp(-(m-180)/30)
	}
	return 0
}

func (s *Sim) step(dt float64) {
	t := s.Now()
	mainOn, floorOn := s.relayOn(pumpMain), s.relayOn(pumpFloor)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := -2 + 3*math.Sin(2*math.Pi*(float64(t.Hour())+float64(t.Minute())/60-9)/24)
	gravity := 0.06 * (s.stove - s.room) // kW moved without a pump
	var rad, floor float64
	if mainOn {
		rad = 0.22 * (s.stove - s.room)
	}
	if floorOn {
		floor = 0.2 * (s.stove - s.slab)
	}
	s.stove += (firePower(t.Sub(s.simStart)) - gravity - rad - floor) * dt / 420 // ~100 l of water
	s.slab += (floor - 0.4*(s.slab-s.room)) * dt / 9000
	s.room += (gravity + rad + 0.4*(s.slab-s.room) - 0.18*(s.room-out)) * dt / 4000
	relax := func(v *float64, target, tau float64) { *v += (target - *v) * math.Min(1, dt/tau) }
	if floorOn {
		relax(&s.floorSup, s.stove-1, 60)
		relax(&s.floorRet, s.slab+0.4*(s.stove-s.slab), 240)
	} else {
		relax(&s.floorSup, s.slab+2, 600)
		relax(&s.floorRet, s.slab+1, 600)
	}
	drop := 18.0
	if mainOn {
		drop = 9
	}
	relax(&s.stoveRet, s.stove-drop, 120)
	for role, v := range map[string]float64{roleStove: s.stove, roleStoveReturn: s.stoveRet, roleFloorSupply: s.floorSup,
		roleFloorReturn: s.floorRet, roleRoom: s.room, roleOutdoor: out} {
		s.bus.SetTemp(s.roms[role], v+(rand.Float64()-0.5)*0.1)
	}
}

// simRequest injects faults: {"sensor":"stove","present":false},
// {"plug":"main","online":false} or {"stove":95}.
type simRequest struct {
	Sensor  string   `json:"sensor"`
	Plug    string   `json:"plug"`
	Present *bool    `json:"present"`
	Online  *bool    `json:"online"`
	Stove   *float64 `json:"stove"`
}

func (s *Sim) control(r simRequest) error {
	if r.Sensor != "" && r.Present != nil {
		rom, ok := s.roms[r.Sensor]
		if !ok {
			return errors.New("unknown sensor role")
		}
		s.bus.SetPresent(rom, *r.Present)
	}
	if r.Plug != "" && r.Online != nil {
		ieee, ok := simPlugs[r.Plug]
		if !ok {
			return errors.New("plug must be main or floor")
		}
		s.stick.SetOffline(ieee, !*r.Online)
	}
	if r.Stove != nil {
		s.mu.Lock()
		s.stove = *r.Stove
		s.mu.Unlock()
	}
	return nil
}
