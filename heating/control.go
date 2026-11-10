package main

import (
	"time"
)

// Decision is what the controller wants a pump to do, and why.
type Decision struct {
	On     bool   `json:"on"`
	Hold   bool   `json:"hold"`   // no decision yet: leave the plug as it is
	Forced bool   `json:"forced"` // a safety rule overrides the mode
	Why    Msg    `json:"-"`
	Reason string `json:"reason"` // Why, written out in the page's language
	Since  int64  `json:"since"`  // when On last changed (unix seconds)
	byHand bool   // a manual mode decided it
}

// Inputs are one control step's view of the world. A temperature is only
// meaningful when its OK flag is set.
type Inputs struct {
	Now                                     time.Time
	Stove, FloorReturn, Room, HouseReturn   float64
	StoveOK, FloorRetOK, RoomOK, HouseRetOK bool
	MainMode, FloorMode                     string
}

// Stability says how steadily the stove has held its working temperature.
type Stability struct {
	Fraction  float64 `json:"fraction"` // share of samples in the window at or above MainOff
	Covered   bool    `json:"covered"`  // the samples span the whole window
	WindowMin int     `json:"window_min"`
}

type pumpState struct {
	on, decided bool
	since       time.Time
	stopped     time.Time // when it last went from running to stopped; zero if it never ran
	// byHand: the last start or stop was a manual mode's. The minimum run and
	// rest times keep the automatic rules from flapping a pump; they do not
	// hold back the automatic rules taking over from a person's switching.
	byHand bool
}

func (p *pumpState) apply(d Decision, now time.Time) Decision {
	if !d.Hold {
		if !p.decided || p.on != d.On {
			if p.on && !d.On {
				p.stopped = now
			}
			p.on, p.since, p.byHand = d.On, now, d.byHand
		}
		p.decided = true
	}
	if p.decided {
		d.Since = p.since.Unix()
	}
	return d
}

type sample struct {
	t time.Time
	v float64
}

// Controller decides the two pumps from the stove and floor-return temperatures.
type Controller struct {
	start       time.Time
	main, floor pumpState
	overheated  bool     // the overheat override is active until the stove cools 5 °C below the limit
	stove       []sample // one per minute, the latest reading of that minute
	Stability   Stability
}

func NewController(start time.Time) *Controller { return &Controller{start: start} }

// Seed adds a past stove reading, so stability survives a restart.
func (c *Controller) Seed(t time.Time, v float64) { c.add(t, v) }

func (c *Controller) add(t time.Time, v float64) {
	m := t.Truncate(time.Minute)
	if n := len(c.stove); n > 0 && !c.stove[n-1].t.Before(m) {
		c.stove[n-1].v = v
		return
	}
	c.stove = append(c.stove, sample{m, v})
	cut := 0
	for cut < len(c.stove) && t.Sub(c.stove[cut].t) > 121*time.Minute {
		cut++
	}
	if cut > 0 {
		c.stove = append(c.stove[:0], c.stove[cut:]...)
	}
}

func (c *Controller) stability(now time.Time, s Settings) Stability {
	st := Stability{WindowMin: s.StableWindowMin}
	from := now.Add(-time.Duration(s.StableWindowMin) * time.Minute)
	var n, hot int
	var first time.Time
	for _, x := range c.stove {
		if x.t.Before(from.Truncate(time.Minute)) {
			continue
		}
		if n == 0 {
			first = x.t
		}
		n++
		if x.v >= s.MainOff {
			hot++
		}
	}
	if n > 0 {
		st.Fraction = float64(hot) / float64(n)
		// Readings must reach back to the start of the window and not have
		// big holes, or a fire lit five minutes ago would count as stable.
		st.Covered = first.Sub(from) < 2*time.Minute && n*4 >= s.StableWindowMin*3
	}
	return st
}

// Step decides both pumps for this moment. The floor pump is decided first:
// with the floor first, the main pump waits on it.
func (c *Controller) Step(in Inputs, s Settings) (main, floor Decision) {
	if in.StoveOK {
		c.add(in.Now, in.Stove)
	}
	c.Stability = c.stability(in.Now, s)
	grace := in.Now.Sub(c.start) < time.Duration(s.SensorTimeoutSec)*time.Second
	floor = c.floor.apply(c.decideFloor(in, s, grace), in.Now)
	main = c.main.apply(c.decideMain(in, s, grace), in.Now)
	return main, floor
}

func on(key string, a ...any) Decision  { return Decision{On: true, Why: M(key, a...)} }
func off(key string, a ...any) Decision { return Decision{Why: M(key, a...)} }

func forced(d Decision) Decision { d.Forced = true; return d }

func byHand(d Decision) Decision { d.byHand = true; return d }

// overheatMargin is how far below the overheat limit the stove must cool
// before the override lets go, so it does not toggle at the limit.
const overheatMargin = 5

func (c *Controller) decideMain(in Inputs, s Settings, grace bool) Decision {
	minRun := time.Duration(s.MinRunSec) * time.Second
	// Without a reading an overheat stays in force: the last thing known is
	// that the stove was too hot.
	if in.StoveOK {
		c.overheated = in.Stove >= s.Overheat || c.overheated && in.Stove >= s.Overheat-overheatMargin
	}
	switch {
	case !in.StoveOK && c.overheated:
		return forced(on("c.failsafe_hot"))
	case !in.StoveOK && in.MainMode == modeOff:
		// The radiators also circulate by gravity, so the owner may keep the
		// pump off without a reading; the page asks before it sends Off.
		return byHand(off("c.manual_off_blind"))
	case !in.StoveOK && grace:
		return Decision{Hold: true, Why: M("c.wait_first_stove")}
	case !in.StoveOK:
		// A wood fire cannot be switched off: without a reading, keep water moving.
		return forced(on("c.failsafe"))
	case c.overheated:
		return forced(on("c.overheat", deg(in.Stove), s.Overheat, s.Overheat-overheatMargin))
	case in.MainMode == modeOn:
		return byHand(on("c.manual_on"))
	case in.MainMode == modeOff:
		return byHand(off("c.manual_off"))
	}
	if c.main.decided && c.main.on {
		var stop Msg
		switch {
		case in.Stove < s.MainOff:
			stop = M("c.stove_dropped", deg(in.Stove), s.MainOff)
		case in.RoomOK && in.Room >= s.RoomTarget:
			stop = M("c.house_reached", deg(in.Room), s.RoomTarget)
		default:
			return on("c.stove_running", deg(in.Stove), s.MainOff)
		}
		if ran := in.Now.Sub(c.main.since); ran < minRun && !c.main.byHand {
			return on("c.min_run", stop, dur(minRun-ran))
		}
		return Decision{Why: stop}
	}
	switch {
	case in.RoomOK && in.Room > s.RoomTarget-s.RoomBand:
		return off("c.house_warm", deg(in.Room), s.RoomTarget-s.RoomBand)
	case in.Stove < s.MainOn:
		return off("c.stove_starts_at", deg(in.Stove), s.MainOn)
	case s.Priority == prioFloor && c.floor.on && in.FloorRetOK && in.FloorReturn < s.FloorReturnReady:
		// The floor takes the heat first; the overheat override above still
		// starts this pump if the floor cannot keep up with the fire.
		return off("c.floor_first", deg(in.FloorReturn), s.FloorReturnReady)
	case s.Priority == prioFloor && c.floor.on && in.FloorRetOK:
		return on("c.floor_ready", deg(in.FloorReturn), s.FloorReturnReady)
	}
	return on("c.stove_reached", deg(in.Stove), s.MainOn)
}

func (c *Controller) decideFloor(in Inputs, s Settings, grace bool) Decision {
	minRun := time.Duration(s.MinRunSec) * time.Second
	minRest := time.Duration(s.MinRestSec) * time.Second
	hot := in.FloorRetOK && in.FloorReturn > s.FloorTarget
	switch {
	case in.FloorMode == modeOff:
		return byHand(off("c.manual_off"))
	case in.FloorMode == modeOn && hot:
		return forced(off("c.manual_on_hot", deg(in.FloorReturn), s.FloorTarget))
	case in.FloorMode == modeOn:
		return byHand(on("c.manual_on"))
	case (!in.StoveOK || !in.FloorRetOK) && grace:
		return Decision{Hold: true, Why: M("c.wait_first")}
	case !in.StoveOK:
		return off("c.no_stove")
	case !in.FloorRetOK:
		return off("c.no_floor_ret")
	case hot:
		return off("c.floor_hot", deg(in.FloorReturn), s.FloorTarget)
	}
	if c.floor.decided && c.floor.on {
		var stop Msg
		switch {
		case in.Stove < s.MainOff:
			stop = M("c.stove_dropped", deg(in.Stove), s.MainOff)
		case in.RoomOK && in.Room >= s.RoomTarget:
			stop = M("c.house_reached", deg(in.Room), s.RoomTarget)
		default:
			return on("c.floor_running", deg(in.Stove), deg(in.FloorReturn))
		}
		if ran := in.Now.Sub(c.floor.since); ran < minRun && !c.floor.byHand {
			return on("c.min_run", stop, dur(minRun-ran))
		}
		return Decision{Why: stop}
	}
	st := c.Stability
	pct := func(f float64) int { return int(f*100 + 0.5) }
	rested := in.Now.Sub(c.floor.stopped)
	houseFirst := s.Priority == prioHouse
	switch {
	case in.FloorReturn > s.FloorTarget-s.FloorBand:
		return off("c.floor_restart", deg(in.FloorReturn), s.FloorTarget-s.FloorBand)
	case in.RoomOK && in.Room > s.RoomTarget-s.RoomBand:
		return off("c.house_warm", deg(in.Room), s.RoomTarget-s.RoomBand)
	case in.Stove < s.MainOn && houseFirst:
		return off("c.needs_steady", deg(in.Stove), s.MainOn)
	case in.Stove < s.MainOn:
		return off("c.stove_starts_at", deg(in.Stove), s.MainOn)
	// With the house first, the floor waits for a steady fire and a warm house loop.
	case houseFirst && !st.Covered:
		return off("c.watching", s.StableWindowMin)
	case houseFirst && st.Fraction < s.StableFraction:
		return off("c.not_steady", s.MainOff, pct(st.Fraction), s.StableWindowMin, pct(s.StableFraction))
	case houseFirst && in.HouseRetOK && in.HouseReturn < s.HouseReturnReady:
		return off("c.house_first", deg(in.HouseReturn), s.HouseReturnReady)
	case !c.floor.stopped.IsZero() && !c.floor.byHand && rested < minRest:
		return off("c.min_rest", dur(minRest-rested))
	case houseFirst && in.HouseRetOK:
		return on("c.house_ready", deg(in.HouseReturn), s.HouseReturnReady)
	case houseFirst:
		return on("c.steady", s.MainOff, pct(st.Fraction), s.StableWindowMin)
	}
	return on("c.stove_reached", deg(in.Stove), s.MainOn)
}
