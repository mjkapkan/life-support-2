package main

import (
	"strings"
	"testing"
	"time"
)

type rig struct {
	t    *testing.T
	c    *Controller
	s    Settings
	in   Inputs
	m, f Decision
}

func newRig(t *testing.T) *rig {
	start := time.Date(2026, 11, 1, 18, 0, 0, 0, time.UTC)
	return &rig{t: t, c: NewController(start), s: defaultSettings(),
		in: Inputs{Now: start, MainMode: modeAuto, FloorMode: modeAuto}}
}

// run advances the clock in 5 s steps for d, holding the inputs.
func (r *rig) run(d time.Duration) {
	for end := r.in.Now.Add(d); r.in.Now.Before(end); r.in.Now = r.in.Now.Add(5 * time.Second) {
		r.m, r.f = r.c.Step(r.in, r.s)
	}
}

func (r *rig) temps(stove, ret float64) {
	r.in.Stove, r.in.StoveOK, r.in.FloorReturn, r.in.FloorRetOK = stove, true, ret, true
}

func (r *rig) want(main, floor bool, why string) {
	r.t.Helper()
	if r.m.Hold || r.f.Hold || r.m.On != main || r.f.On != floor {
		r.t.Fatalf("%s: main %+v, floor %+v; want main=%v floor=%v", why, r.m, r.f, main, floor)
	}
}

func TestStartupGraceThenFailSafe(t *testing.T) {
	r := newRig(t)
	r.run(30 * time.Second)
	if !r.m.Hold || !r.f.Hold {
		t.Fatalf("during grace: %+v %+v; want both held", r.m, r.f)
	}
	r.run(time.Minute)
	r.want(true, false, "no stove sensor after the grace period")
	if !r.m.Forced {
		t.Fatal("fail-safe run not marked forced")
	}
}

// The radiators also circulate by gravity, so manual Off holds without a
// stove reading; Auto and On still run the pump as a fail-safe.
func TestManualOffWithoutStoveReading(t *testing.T) {
	r := newRig(t)
	r.in.MainMode = modeOff
	r.run(5 * time.Second)
	if r.m.On || r.m.Hold {
		t.Fatalf("manual off at start, before any reading: %+v", r.m)
	}
	r.run(2 * time.Minute)
	r.want(false, false, "manual off with no stove sensor after the grace period")
	if r.m.Forced || r.m.Why.Key != "c.manual_off_blind" {
		t.Fatalf("manual off without a reading: %+v", r.m)
	}
	r.in.MainMode = modeAuto
	r.run(5 * time.Second)
	r.want(true, false, "auto without a reading runs the fail-safe")
	if !r.m.Forced {
		t.Fatal("fail-safe run not marked forced")
	}
	r.in.MainMode = modeOff
	r.run(5 * time.Second)
	r.want(false, false, "manual off stops the fail-safe run at once")
	r.in.MainMode = modeOn
	r.run(5 * time.Second)
	r.want(true, false, "manual on without a reading")
}

// A stove sensor that dies during an overheat keeps the pump on even in
// manual Off, until a reading shows the stove has cooled.
func TestSensorLostWhileOverheatedStaysOn(t *testing.T) {
	r := newRig(t)
	r.in.MainMode = modeOff
	r.temps(92, 25)
	r.run(time.Minute)
	r.want(true, false, "overheat in manual off")
	r.in.StoveOK = false
	r.run(10 * time.Minute)
	r.want(true, false, "sensor lost while overheated")
	if !r.m.Forced || r.m.Why.Key != "c.failsafe_hot" {
		t.Fatalf("sensor lost while overheated: %+v", r.m)
	}
	r.temps(60, 25)
	r.run(5 * time.Second)
	r.want(false, false, "a cool reading ends the override; manual off again")
}

func TestMainPumpHysteresisAndMinRun(t *testing.T) {
	r := newRig(t)
	r.temps(71, 25)
	r.run(time.Minute)
	r.want(false, false, "71 °C is below the 72 °C start")
	r.temps(72, 25)
	r.run(5 * time.Second)
	r.want(true, false, "72 °C starts the main pump")
	r.temps(69, 25)
	r.run(time.Minute)
	r.want(true, false, "below 70 °C but inside the minimum run time")
	r.run(3 * time.Minute)
	r.want(false, false, "below 70 °C after the minimum run time")
	r.temps(71, 25)
	r.run(time.Minute)
	r.want(false, false, "71 °C does not restart (needs 72)")
}

func TestOverheatBeatsManualOff(t *testing.T) {
	r := newRig(t)
	r.in.MainMode = modeOff
	r.temps(85, 25)
	r.run(time.Minute)
	r.want(false, false, "manual off at 85 °C")
	r.temps(90, 25)
	r.run(5 * time.Second)
	r.want(true, false, "overheat forces the main pump on")
	r.in.StoveOK = false
	r.run(time.Minute)
	r.want(true, false, "a dead stove sensor keeps it forced on")
}

func TestFloorPumpNeedsSteadyFireAndCoolReturn(t *testing.T) {
	r := newRig(t)
	r.temps(75, 25)
	r.run(10 * time.Minute)
	r.want(true, false, "fire lit 10 minutes ago is not yet steady")
	r.run(6 * time.Minute)
	r.want(true, true, "16 minutes at 75 °C is steady")
	if !strings.Contains(r.f.Why.String(), "stove 75.0") {
		t.Fatalf("reason %q", r.f.Why.String())
	}

	r.temps(75, 40.5)
	r.run(5 * time.Second)
	r.want(true, false, "floor return above 40 °C stops the floor pump at once")
	r.temps(75, 38)
	r.run(10 * time.Minute)
	r.want(true, false, "38 °C return is still above the 37 °C restart")
	r.temps(75, 36)
	r.run(5 * time.Second)
	r.want(true, true, "return cooled to 36 °C")

	r.temps(68, 30)
	r.run(4 * time.Minute)
	r.want(false, false, "stove below 70 °C stops both after the minimum run")
}

func TestFloorPumpWaitsOutUnsteadyFire(t *testing.T) {
	r := newRig(t)
	// Ten minutes hot, five just under 70 °C, then hot again: only about 60%
	// of the 15-minute window is hot.
	r.temps(75, 25)
	r.run(10 * time.Minute)
	r.temps(69, 25)
	r.run(5 * time.Minute)
	r.temps(73, 25)
	r.run(time.Minute)
	if r.f.On || r.c.Stability.Fraction >= 0.75 {
		t.Fatalf("floor %+v with stability %+v", r.f, r.c.Stability)
	}
}

func TestFloorProtection(t *testing.T) {
	r := newRig(t)
	r.temps(75, 25)
	r.in.FloorRetOK = false
	r.run(20 * time.Minute)
	r.want(true, false, "no floor return reading keeps the floor pump off")

	r.in.FloorMode = modeOn
	r.run(5 * time.Second)
	r.want(true, true, "manual on without a return sensor is the user's call")
	r.temps(75, 45)
	r.run(5 * time.Second)
	r.want(true, false, "manual on still stops for an overheated floor")
	if !r.f.Forced {
		t.Fatal("override not marked forced")
	}
}

func TestSeedKeepsStabilityAcrossRestart(t *testing.T) {
	r := newRig(t)
	for m := 20; m > 0; m-- {
		r.c.Seed(r.in.Now.Add(-time.Duration(m)*time.Minute), 76)
	}
	r.temps(76, 25)
	r.run(5 * time.Second)
	r.want(true, true, "a restart during a steady fire resumes the floor pump")
}

func TestHouseTargetPausesBothPumps(t *testing.T) {
	r := newRig(t)
	r.temps(75, 30)
	r.in.Room, r.in.RoomOK = 20, true
	r.run(16 * time.Minute)
	r.want(true, true, "steady fire, cool house")

	r.in.Room = 22 // the 22 °C target
	r.run(5 * time.Second)
	r.want(false, true, "house at target stops the main pump; the floor pump is inside its minimum run")
	r.run(3 * time.Minute)
	r.want(false, false, "house at target stops both pumps")
	if !strings.Contains(r.m.Why.String(), "resumes at or below 21.5 °C") {
		t.Fatalf("reason %q", r.m.Why.String())
	}

	r.in.Room = 21.7
	r.run(10 * time.Minute)
	r.want(false, false, "21.7 °C is inside the 0.5 °C band")
	r.in.Room = 21.5
	r.run(5 * time.Second)
	r.want(true, true, "21.5 °C resumes heating")

	r.in.RoomOK = false
	r.in.Room = 25
	r.run(time.Minute)
	r.want(true, true, "without a room reading the house target is not applied")
}

func TestOverheatOverridesWarmHouse(t *testing.T) {
	r := newRig(t)
	r.temps(75, 30)
	r.in.Room, r.in.RoomOK = 23, true
	r.run(5 * time.Minute)
	r.want(false, false, "warm house: no heating")
	r.temps(90, 30)
	r.run(5 * time.Second)
	r.want(true, false, "90 °C forces the main pump on although the house is warm")
	r.temps(86, 30)
	r.run(5 * time.Minute)
	r.want(true, false, "the override holds until the stove is 5 °C below the limit")
	r.temps(84.9, 30)
	r.run(5 * time.Second)
	r.want(false, false, "cooled below 85 °C, the warm house stops the pump again")
}

func TestHouseFirstWaitsForHouseReturn(t *testing.T) {
	r := newRig(t)
	r.temps(75, 25)
	r.in.HouseReturn, r.in.HouseRetOK = 40, true
	r.run(20 * time.Minute)
	r.want(true, false, "steady fire, but the house return is only 40 °C")
	if !strings.Contains(r.f.Why.String(), "floor heating starts at 50 °C") {
		t.Fatalf("reason %q", r.f.Why.String())
	}
	r.in.HouseReturn = 50
	r.run(5 * time.Second)
	r.want(true, true, "house return reached 50 °C")
	r.in.HouseReturn = 45
	r.run(10 * time.Minute)
	r.want(true, true, "a running floor pump is not stopped by a cooler house return")

	r = newRig(t)
	r.temps(75, 25) // no house return sensor
	r.run(20 * time.Minute)
	r.want(true, true, "without a house return sensor the floor needs only a steady fire")
}

func TestFloorFirst(t *testing.T) {
	r := newRig(t)
	r.s.Priority = prioFloor
	r.temps(71, 25)
	r.run(time.Minute)
	r.want(false, false, "stove below 72 °C")
	r.temps(72, 25)
	r.run(5 * time.Second)
	r.want(false, true, "floor first: the floor pump starts with the stove, without waiting for a steady fire")
	if !strings.Contains(r.m.Why.String(), "house heating starts at 35 °C") {
		t.Fatalf("reason %q", r.m.Why.String())
	}
	r.temps(76, 35)
	r.run(5 * time.Second)
	r.want(true, true, "floor return reached 35 °C: the house joins")
	if !strings.Contains(r.m.Why.String(), "floor warmed up") {
		t.Fatalf("reason %q", r.m.Why.String())
	}

	r = newRig(t)
	r.s.Priority = prioFloor
	r.temps(75, 41)
	r.run(time.Minute)
	r.want(true, false, "floor already above its target: the house gets the heat")

	r = newRig(t)
	r.s.Priority = prioFloor
	r.temps(72, 25)
	r.run(time.Minute)
	r.temps(92, 25)
	r.run(5 * time.Second)
	r.want(true, true, "overheat starts the main pump even when the floor comes first")
}

func TestBothTogether(t *testing.T) {
	r := newRig(t)
	r.s.Priority = prioBoth
	r.temps(72, 25)
	r.in.HouseReturn, r.in.HouseRetOK = 30, true
	r.run(5 * time.Second)
	r.want(true, true, "both start together at 72 °C")
}

func TestPrioritySettingsValidate(t *testing.T) {
	s := defaultSettings()
	if err := s.validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []func(*Settings){
		func(s *Settings) { s.Priority = "garage" },
		func(s *Settings) { s.HouseReturnReady = 90 },
		func(s *Settings) { s.FloorReturnReady = s.FloorTarget },
	} {
		s := defaultSettings()
		bad(&s)
		if s.validate() == nil {
			t.Errorf("accepted %+v", s)
		}
	}
}

// Seen on the bench: main pump switched On by hand, then back to Auto with a
// cold stove. The plug stayed on for the 3-minute minimum run.
func TestAutoTakesOverFromManualAtOnce(t *testing.T) {
	r := newRig(t)
	r.temps(21, 21)
	r.run(2 * time.Minute)
	r.want(false, false, "cold stove")

	r.in.MainMode, r.in.FloorMode = modeOn, modeOn
	r.run(10 * time.Second)
	r.want(true, true, "both switched on by hand")
	r.in.MainMode, r.in.FloorMode = modeAuto, modeAuto
	r.run(5 * time.Second)
	r.want(false, false, "back to auto: the stove is cold, so off at once, not after the minimum run")

	// And a pump stopped by hand starts in auto without waiting out the minimum rest.
	r.temps(75, 30)
	r.run(20 * time.Minute) // a steady fire
	r.want(true, true, "steady fire")
	r.in.FloorMode = modeOff
	r.run(10 * time.Second)
	r.in.FloorMode = modeAuto
	r.run(5 * time.Second)
	r.want(true, true, "floor stopped by hand, back to auto with everything ready: on at once")
}

func TestAutoStartedRunsStillKeepTheirMinimum(t *testing.T) {
	r := newRig(t)
	r.temps(75, 30)
	r.run(time.Minute)
	r.want(true, false, "auto started the main pump")
	r.in.MainMode = modeOn // a person confirms it
	r.run(5 * time.Second)
	r.in.MainMode = modeAuto
	r.temps(60, 30)
	r.run(5 * time.Second)
	if !r.m.On {
		t.Fatal("the run auto started keeps its minimum run time, whatever the mode did since")
	}
}
