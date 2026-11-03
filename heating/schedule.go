package main

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// Schedule is a weekly program of house targets, like a room thermostat's:
// from each switch point on, its target holds until the next one.
type Schedule struct {
	On      bool     `json:"on"`
	Periods []Period `json:"periods"`
	// Zone is the house's time zone, e.g. "Europe/Vilnius", sent by the page
	// that saves the schedule. OpenWrt has no zone files, and Go's local
	// time there is UTC, so the switch times need it.
	Zone string `json:"zone,omitempty"`
}

type Period struct {
	Days   string  `json:"days"`   // weekdays it applies to: "12345" is Monday to Friday, 7 is Sunday
	At     string  `json:"at"`     // local time, "06:30"
	Target float64 `json:"target"` // house target from then on (°C)
}

// Hold is a target set by hand while the schedule runs. It lasts until the
// schedule's next switch point, as on a room thermostat.
type Hold struct {
	Target float64 `json:"target"`
	Until  int64   `json:"until"` // unix seconds
}

const maxPeriods = 42 // six a day

func (s Schedule) validate() error {
	if len(s.Periods) > maxPeriods {
		return errMsg("v.periods", maxPeriods)
	}
	for _, p := range s.Periods {
		if _, ok := p.minute(); !ok || !validDays(p.Days) {
			return errMsg("v.period")
		}
		if p.Target < 5 || p.Target > 30 {
			return errMsg("v.period_target")
		}
	}
	if s.On && len(s.Periods) == 0 {
		return errMsg("v.schedule_empty")
	}
	if _, err := zone(s.Zone); err != nil {
		return errMsg("v.zone", s.Zone)
	}
	return nil
}

var zones sync.Map // name -> *time.Location: loading parses the zone data

// zone loads a time zone by name; "" is the system's local time.
func zone(name string) (*time.Location, error) {
	if name == "" {
		return time.Local, nil
	}
	if l, ok := zones.Load(name); ok {
		return l.(*time.Location), nil
	}
	l, err := time.LoadLocation(name)
	if err == nil {
		zones.Store(name, l)
	}
	return l, err
}

// minute is the switch time as minutes after midnight.
func (p Period) minute() (int, bool) {
	h, m, ok := strings.Cut(p.At, ":")
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || len(h) != 2 || len(m) != 2 || hh > 23 || mm > 59 || hh < 0 || mm < 0 {
		return 0, false
	}
	return hh*60 + mm, true
}

func validDays(d string) bool {
	if d == "" || len(d) > 7 {
		return false
	}
	for i, c := range d {
		if c < '1' || c > '7' || strings.ContainsRune(d[:i], c) {
			return false
		}
	}
	return true
}

// HouseTarget is the house target in force and where it comes from.
type HouseTarget struct {
	Target float64 `json:"target"`
	Source string  `json:"source"`          // "fixed"; "schedule"; "hold"; "no_clock": the schedule waits for the clock
	Until  int64   `json:"until,omitempty"` // when the schedule switches next (unix seconds)
	Next   float64 `json:"next,omitempty"`  // and to what
}

// houseTarget works out the target at t. The schedule needs a set clock: the
// router has no clock battery, so after a power cut without internet its time
// is wrong, and the fixed target applies until the clock is set again.
func (c Config) houseTarget(t time.Time, clockOK bool) HouseTarget {
	fixed := HouseTarget{Target: c.Control.RoomTarget, Source: "fixed"}
	if !c.Schedule.On || len(c.Schedule.Periods) == 0 {
		return fixed
	}
	if !clockOK {
		fixed.Source = "no_clock"
		return fixed
	}
	if loc, err := zone(c.Schedule.Zone); err == nil {
		t = t.In(loc)
	}
	prev, next, ok := c.Schedule.around(t)
	if !ok {
		return fixed
	}
	ht := HouseTarget{Target: prev.target, Source: "schedule", Until: next.at.Unix(), Next: next.target}
	if h := c.Hold; h != nil && t.Unix() < h.Until {
		ht.Target, ht.Source = h.Target, "hold"
	}
	return ht
}

type switchPoint struct {
	at     time.Time
	target float64
}

// around finds the switch points at or just before t and just after it.
func (s Schedule) around(t time.Time) (prev, next switchPoint, ok bool) {
	y, mo, d := t.Date()
	for off := -7; off <= 7; off++ {
		day := time.Date(y, mo, d+off, 0, 0, 0, 0, t.Location())
		wd := strconv.Itoa((int(day.Weekday())+6)%7 + 1) // Monday 1 ... Sunday 7
		for _, p := range s.Periods {
			if !strings.Contains(p.Days, wd) {
				continue
			}
			m, _ := p.minute()
			at := time.Date(day.Year(), day.Month(), day.Day(), m/60, m%60, 0, 0, t.Location())
			switch {
			case !at.After(t) && (prev.at.IsZero() || at.After(prev.at)):
				prev = switchPoint{at, p.Target}
			case at.After(t) && (next.at.IsZero() || at.Before(next.at)):
				next = switchPoint{at, p.Target}
			}
		}
	}
	return prev, next, !prev.at.IsZero() && !next.at.IsZero()
}
