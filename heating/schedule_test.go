package main

import (
	"testing"
	"time"
)

func testSchedule() Config {
	c := defaultConfig()
	c.Control.RoomTarget = 20
	c.Schedule = Schedule{On: true, Zone: "Europe/Vilnius", Periods: []Period{
		{Days: "12345", At: "06:30", Target: 21},
		{Days: "12345", At: "22:00", Target: 19},
		{Days: "67", At: "08:00", Target: 21.5},
		{Days: "67", At: "23:00", Target: 19},
	}}
	return c
}

func vilnius(t *testing.T, s string) time.Time {
	loc, err := time.LoadLocation("Europe/Vilnius")
	if err != nil {
		t.Fatal(err)
	}
	v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		t.Fatal(err)
	}
	return v.UTC() // the router's clock may be UTC: the zone must still apply
}

func TestScheduleFollowsTheWeek(t *testing.T) {
	c := testSchedule()
	for _, tc := range []struct {
		at     string
		target float64
		until  string
		next   float64
	}{
		{"2026-11-02 07:00", 21, "2026-11-02 22:00", 19},   // Monday morning
		{"2026-11-02 05:00", 19, "2026-11-02 06:30", 21},   // before Monday's first switch: Sunday 23:00's target
		{"2026-11-02 06:30", 21, "2026-11-02 22:00", 19},   // at the switch itself
		{"2026-11-06 23:30", 19, "2026-11-07 08:00", 21.5}, // Friday night into the weekend
		{"2026-11-07 09:00", 21.5, "2026-11-07 23:00", 19}, // Saturday
		{"2026-11-08 23:30", 19, "2026-11-09 06:30", 21},   // Sunday night into Monday
	} {
		ht := c.houseTarget(vilnius(t, tc.at), true)
		if ht.Source != "schedule" || ht.Target != tc.target || ht.Until != vilnius(t, tc.until).Unix() || ht.Next != tc.next {
			t.Errorf("%s: got %+v (until %s), want %v until %s then %v", tc.at, ht,
				time.Unix(ht.Until, 0).In(vilnius(t, tc.at).Location()), tc.target, tc.until, tc.next)
		}
	}
}

func TestHoldLastsUntilTheNextSwitch(t *testing.T) {
	c := testSchedule()
	at := vilnius(t, "2026-11-02 18:00")
	c.Hold = &Hold{Target: 23, Until: c.houseTarget(at, true).Until}
	if ht := c.houseTarget(at, true); ht.Source != "hold" || ht.Target != 23 {
		t.Fatalf("held: got %+v", ht)
	}
	if ht := c.houseTarget(vilnius(t, "2026-11-02 22:00"), true); ht.Source != "schedule" || ht.Target != 19 {
		t.Fatalf("after the switch the schedule takes over again: got %+v", ht)
	}
}

func TestScheduleWaitsForTheClock(t *testing.T) {
	c := testSchedule()
	if ht := c.houseTarget(vilnius(t, "2026-11-02 07:00"), false); ht.Source != "no_clock" || ht.Target != 20 {
		t.Fatalf("unset clock: got %+v, want the fixed 20 °C", ht)
	}
	c.Schedule.On = false
	if ht := c.houseTarget(vilnius(t, "2026-11-02 07:00"), true); ht.Source != "fixed" || ht.Target != 20 {
		t.Fatalf("schedule off: got %+v", ht)
	}
}

func TestScheduleValidation(t *testing.T) {
	ok := Period{Days: "12345", At: "06:30", Target: 21}
	for name, s := range map[string]Schedule{
		"hour needs two digits": {Periods: []Period{{Days: "1", At: "6:30", Target: 21}}},
		"no such hour":          {Periods: []Period{{Days: "1", At: "24:00", Target: 21}}},
		"no such weekday":       {Periods: []Period{{Days: "8", At: "06:30", Target: 21}}},
		"weekday twice":         {Periods: []Period{{Days: "11", At: "06:30", Target: 21}}},
		"no weekday":            {Periods: []Period{{Days: "", At: "06:30", Target: 21}}},
		"too warm":              {Periods: []Period{{Days: "1", At: "06:30", Target: 31}}},
		"on but empty":          {On: true},
		"unknown zone":          {Periods: []Period{ok}, Zone: "Mars/Olympus"},
	} {
		if s.validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := (Schedule{On: true, Periods: []Period{ok}, Zone: "Europe/Kyiv"}).validate(); err != nil {
		t.Errorf("a good schedule was refused: %v", err)
	}
}
