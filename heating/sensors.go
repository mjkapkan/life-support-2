package main

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"heating/internal/onewire"
)

// Reading is one sensor's state as the rest of the program sees it.
type Reading struct {
	ID      string  `json:"id"`
	Temp    float64 `json:"temp"`
	OK      bool    `json:"ok"`
	Age     float64 `json:"age"` // seconds since the last good reading; -1 if never
	Present bool    `json:"present"`
	Errors  uint32  `json:"errors"`
	Err     string  `json:"error,omitempty"`
}

type sensorState struct {
	recent  [3]float64
	n       int
	temp    float64 // median of recent: one wild reading cannot move it
	lastOK  time.Time
	errors  uint32
	lastErr string
	present bool
}

// accept validates a reading and folds it into the median filter.
func (st *sensorState) accept(t float64, at time.Time) error {
	if t < -55 || t > 125 {
		return fmt.Errorf("reading %.2f °C is out of range", t)
	}
	if !st.lastOK.IsZero() && at.Sub(st.lastOK) > time.Minute {
		st.n = 0 // after a gap, old readings say nothing about now
	}
	// A DS18B20 that lost power returns 85 °C until it converts again. Believe
	// 85 only when the sensor was already near it.
	if t == 85 && (st.n == 0 || math.Abs(st.temp-85) > 3) {
		return errors.New("85 °C power-on value, ignored")
	}
	copy(st.recent[1:], st.recent[:2])
	st.recent[0] = t
	st.n = min(st.n+1, 3)
	v := st.recent
	switch st.n {
	case 1:
		st.temp = v[0]
	case 2:
		st.temp = (v[0] + v[1]) / 2
	default:
		st.temp = v[0] + v[1] + v[2] - math.Max(v[0], math.Max(v[1], v[2])) - math.Min(v[0], math.Min(v[1], v[2]))
	}
	st.lastOK = at
	return nil
}

// Sensors owns the 1-Wire bus: it finds sensors and reads them all every interval.
type Sensors struct {
	mu        sync.Mutex
	byID      map[string]*sensorState
	port      string
	busErr    string
	parasitic bool
	rescan    chan struct{}

	open        func() (onewire.Port, string, error)
	convertWait time.Duration
	interval    func() time.Duration
	found       func(id string) // a sensor not seen before
	events      *EventLog
}

func (s *Sensors) Rescan() {
	select {
	case s.rescan <- struct{}{}:
	default:
	}
}

func (s *Sensors) run() {
	for {
		p, name, err := s.open()
		if err != nil {
			s.setBus("", err)
			sleep(15 * time.Second)
			continue
		}
		s.setBus(name, nil)
		m := onewire.New(p)
		if s.convertWait >= 0 {
			m.ConvertWait = s.convertWait
		}
		err = s.serve(m)
		s.setBus(name, err)
		s.events.Add("1-Wire adapter %s failed: %v; reopening", name, err)
		if c, ok := p.(interface{ Close() error }); ok {
			c.Close()
		}
		sleep(5 * time.Second)
	}
}

// serve reads the bus until the adapter itself keeps failing.
func (s *Sensors) serve(m *onewire.Master) error {
	var roms []onewire.ROM
	var searched time.Time
	failures := 0
	for {
		if roms == nil || time.Since(searched) > 5*time.Minute {
			found, err := m.Search()
			searched = time.Now()
			if err != nil && !onewire.BusFault(err) {
				return err
			}
			if err == nil {
				roms = s.merge(found)
				para, _ := m.Parasitic()
				s.mu.Lock()
				if para != s.parasitic && para {
					s.events.Add("A sensor runs on parasite power; converting one at a time")
				}
				s.parasitic = para
				s.mu.Unlock()
			} else {
				s.setBus(s.port, err)
			}
		}
		if err := s.readAll(m, roms); err != nil && !onewire.BusFault(err) {
			if failures++; failures >= 5 {
				return err
			}
		} else {
			failures = 0
		}
		select {
		case <-time.After(scaled(s.interval())):
		case <-s.rescan:
			roms = nil
		}
	}
}

// merge marks which sensors answered the search and reports new ones. Known
// sensors that did not answer are still read: a search can miss a device.
func (s *Sensors) merge(found []onewire.ROM) []onewire.ROM {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for _, r := range found {
		seen[r.String()] = true
	}
	for id, st := range s.byID {
		st.present = seen[id]
	}
	var fresh []string
	for id := range seen {
		if s.byID[id] == nil {
			s.byID[id] = &sensorState{present: true}
			fresh = append(fresh, id)
		}
	}
	var roms []onewire.ROM
	for id := range s.byID {
		if r, err := onewire.ParseROM(id); err == nil {
			roms = append(roms, r)
		}
	}
	sort.Slice(roms, func(i, j int) bool { return roms[i].String() < roms[j].String() })
	for _, id := range fresh {
		go s.found(id)
	}
	return roms
}

func (s *Sensors) readAll(m *onewire.Master, roms []onewire.ROM) error {
	if len(roms) == 0 {
		return nil
	}
	s.mu.Lock()
	para := s.parasitic
	s.mu.Unlock()
	if !para {
		if err := m.ConvertAll(); err != nil {
			for _, r := range roms {
				s.update(r.String(), 0, err)
			}
			s.setBus(s.port, err)
			return err
		}
	}
	var ioErr error
	for _, r := range roms {
		var t float64
		var err error
		if para {
			err = m.Convert(r)
		}
		if err == nil {
			t, err = m.ReadTemp(r)
			if errors.Is(err, onewire.ErrCRC) { // noise on a long cable: one more try
				t, err = m.ReadTemp(r)
			}
		}
		s.update(r.String(), t, err)
		if err != nil && !onewire.BusFault(err) {
			ioErr = err
		}
	}
	if ioErr == nil {
		s.setBus(s.port, nil)
	}
	return ioErr
}

func (s *Sensors) update(id string, t float64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.byID[id]
	if st == nil {
		st = &sensorState{}
		s.byID[id] = st
	}
	if err == nil {
		err = st.accept(t, now())
	}
	if err != nil {
		st.errors++
		st.lastErr = err.Error()
		return
	}
	st.lastErr = ""
}

func (s *Sensors) setBus(port string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.port, s.busErr = port, ""
	if err != nil {
		s.busErr = err.Error()
	}
}

// Snapshot returns every known sensor; a reading older than timeout is not OK.
func (s *Sensors) Snapshot(timeout time.Duration) []Reading {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := now()
	out := make([]Reading, 0, len(s.byID))
	for id, st := range s.byID {
		r := Reading{ID: id, Temp: math.Round(st.temp*100) / 100, Present: st.present, Errors: st.errors, Err: st.lastErr, Age: -1}
		if !st.lastOK.IsZero() {
			r.Age = math.Round(t.Sub(st.lastOK).Seconds())
			r.OK = t.Sub(st.lastOK) <= timeout
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Sensors) Bus() (port, err string, parasitic bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.port, s.busErr, s.parasitic
}
