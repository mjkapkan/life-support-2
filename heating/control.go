package main

import (
	"fmt"
	"time"
)

// Decision is what the controller wants a pump to do, and why.
type Decision struct {
	On     bool   `json:"on"`
	Hold   bool   `json:"hold"`   // no decision yet: leave the plug as it is
	Forced bool   `json:"forced"` // a safety rule overrides the mode
	Reason string `json:"reason"`
	Since  int64  `json:"since"` // when On last changed (unix seconds)
}

// Inputs are one control step's view of the world. A temperature is only
// meaningful when its OK flag is set.
type Inputs struct {
	Now                         time.Time
	Stove, FloorReturn, Room    float64
	StoveOK, FloorRetOK, RoomOK bool
	MainMode, FloorMode         string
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
}

func (p *pumpState) apply(d Decision, now time.Time) Decision {
	if !d.Hold {
		if !p.decided || p.on != d.On {
			p.on, p.since = d.On, now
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

// Step decides both pumps for this moment.
func (c *Controller) Step(in Inputs, s Settings) (main, floor Decision) {
	if in.StoveOK {
		c.add(in.Now, in.Stove)
	}
	c.Stability = c.stability(in.Now, s)
	grace := in.Now.Sub(c.start) < time.Duration(s.SensorTimeoutSec)*time.Second
	return c.main.apply(c.decideMain(in, s, grace), in.Now), c.floor.apply(c.decideFloor(in, s, grace), in.Now)
}

func on(format string, a ...any) Decision {
	return Decision{On: true, Reason: fmt.Sprintf(format, a...)}
}
func off(format string, a ...any) Decision { return Decision{Reason: fmt.Sprintf(format, a...)} }

func forced(d Decision) Decision { d.Forced = true; return d }

func left(d time.Duration) string { return d.Round(time.Second).String() }

// overheatMargin is how far below the overheat limit the stove must cool
// before the override lets go, so it does not toggle at the limit.
const overheatMargin = 5

func (c *Controller) decideMain(in Inputs, s Settings, grace bool) Decision {
	minRun := time.Duration(s.MinRunSec) * time.Second
	c.overheated = in.StoveOK && (in.Stove >= s.Overheat || c.overheated && in.Stove >= s.Overheat-overheatMargin)
	switch {
	case !in.StoveOK && grace:
		return Decision{Hold: true, Reason: "waiting for the first stove reading"}
	case !in.StoveOK:
		// A wood fire cannot be switched off: without a reading, keep water moving.
		return forced(on("no valid stove reading, running as a fail-safe"))
	case c.overheated:
		return forced(on("stove %.1f °C: overheat limit %g °C, runs until below %g °C", in.Stove, s.Overheat, s.Overheat-overheatMargin))
	case in.MainMode == modeOn:
		return on("manual: on")
	case in.MainMode == modeOff:
		return off("manual: off")
	}
	if c.main.decided && c.main.on {
		var stop string
		switch {
		case in.Stove < s.MainOff:
			stop = fmt.Sprintf("stove %.1f °C dropped below %g °C", in.Stove, s.MainOff)
		case in.RoomOK && in.Room >= s.RoomTarget:
			stop = fmt.Sprintf("house %.1f °C reached its %g °C target", in.Room, s.RoomTarget)
		default:
			return on("stove %.1f °C; stops below %g °C", in.Stove, s.MainOff)
		}
		if ran := in.Now.Sub(c.main.since); ran < minRun {
			return on("%s; minimum run time, %s left", stop, left(minRun-ran))
		}
		return off("%s", stop)
	}
	switch {
	case in.RoomOK && in.Room > s.RoomTarget-s.RoomBand:
		return off("house %.1f °C is warm enough; heating resumes at or below %g °C", in.Room, s.RoomTarget-s.RoomBand)
	case in.Stove >= s.MainOn:
		return on("stove %.1f °C reached %g °C", in.Stove, s.MainOn)
	}
	return off("stove %.1f °C; starts at %g °C", in.Stove, s.MainOn)
}

func (c *Controller) decideFloor(in Inputs, s Settings, grace bool) Decision {
	minRun := time.Duration(s.MinRunSec) * time.Second
	minRest := time.Duration(s.MinRestSec) * time.Second
	hot := in.FloorRetOK && in.FloorReturn > s.FloorTarget
	switch {
	case in.FloorMode == modeOff:
		return off("manual: off")
	case in.FloorMode == modeOn && hot:
		return forced(off("manual on overridden: floor return %.1f °C is above the %g °C floor target", in.FloorReturn, s.FloorTarget))
	case in.FloorMode == modeOn:
		return on("manual: on")
	case (!in.StoveOK || !in.FloorRetOK) && grace:
		return Decision{Hold: true, Reason: "waiting for the first readings"}
	case !in.StoveOK:
		return off("no valid stove reading")
	case !in.FloorRetOK:
		return off("no valid floor return reading, so the floor cannot be protected")
	case hot:
		return off("floor return %.1f °C is above the %g °C floor target", in.FloorReturn, s.FloorTarget)
	}
	if c.floor.decided && c.floor.on {
		var stop string
		switch {
		case in.Stove < s.MainOff:
			stop = fmt.Sprintf("stove %.1f °C dropped below %g °C", in.Stove, s.MainOff)
		case in.RoomOK && in.Room >= s.RoomTarget:
			stop = fmt.Sprintf("house %.1f °C reached its %g °C target", in.Room, s.RoomTarget)
		default:
			return on("stove %.1f °C, floor return %.1f °C", in.Stove, in.FloorReturn)
		}
		if ran := in.Now.Sub(c.floor.since); ran < minRun {
			return on("%s; minimum run time, %s left", stop, left(minRun-ran))
		}
		return off("%s", stop)
	}
	st := c.Stability
	rested := in.Now.Sub(c.floor.since)
	switch {
	case in.FloorReturn > s.FloorTarget-s.FloorBand:
		return off("floor return %.1f °C; restarts at or below %g °C", in.FloorReturn, s.FloorTarget-s.FloorBand)
	case in.RoomOK && in.Room > s.RoomTarget-s.RoomBand:
		return off("house %.1f °C is warm enough; floor heating resumes at or below %g °C", in.Room, s.RoomTarget-s.RoomBand)
	case in.Stove < s.MainOn:
		return off("stove %.1f °C; needs %g °C and a steady fire", in.Stove, s.MainOn)
	case !st.Covered:
		return off("watching the fire: needs %d minutes of stove readings", s.StableWindowMin)
	case st.Fraction < s.StableFraction:
		return off("stove at or above %g °C for %.0f%% of the last %d min; needs %.0f%%",
			s.MainOff, st.Fraction*100, s.StableWindowMin, s.StableFraction*100)
	case c.floor.decided && rested < minRest:
		return off("minimum rest time, %s left", left(minRest-rested))
	}
	return on("steady fire: at or above %g °C for %.0f%% of the last %d min", s.MainOff, st.Fraction*100, s.StableWindowMin)
}
