package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeLEDs makes a /sys/class/leds with the TL-WR842N v2's lights.
func fakeLEDs(t *testing.T) string {
	dir := t.TempDir()
	for _, name := range []string{"green:lan1", "green:lan2", "green:lan3", "green:lan4", "green:wan", "green:wlan", "green:usb", "green:qss"} {
		os.MkdirAll(filepath.Join(dir, name), 0o755)
		for file, v := range map[string]string{"trigger": "none timer [switch0] netdev", "brightness": "0", "max_brightness": "255", "delay_on": "", "delay_off": ""} {
			os.WriteFile(filepath.Join(dir, name, file), []byte(v), 0o644)
		}
	}
	return dir
}

func read(t *testing.T, dir, name, file string) string {
	b, _ := os.ReadFile(filepath.Join(dir, name, file))
	return strings.TrimSpace(string(b))
}

func TestLEDs(t *testing.T) {
	dir := fakeLEDs(t)
	defer func(d string) { ledsDir = d }(ledsDir)
	ledsDir = dir

	m := ledMap(Config{}, availableLEDs())
	want := map[string]string{"sensors": "green:lan1", "main": "green:lan2", "floor": "green:lan3", "stove": "green:lan4", "zigbee": "green:usb", "remote": "green:wan", "attention": "green:qss"}
	for f, name := range want {
		if m[f] != name {
			t.Errorf("default for %s: %q, want %q", f, m[f], name)
		}
	}
	if len(m) != len(want) {
		t.Errorf("the defaults took more lights than asked: %v (the WLAN light must stay as it is)", m)
	}

	l := newLEDs()
	l.Apply(m, map[string]ledState{"sensors": ledOn, "main": ledOff, "floor": ledSlow, "stove": ledFast, "zigbee": ledOn})
	for name, w := range map[string][3]string{ // trigger, brightness, delay_on
		"green:lan1": {"none", "255", ""}, "green:lan2": {"none", "0", ""},
		"green:lan3": {"timer", "0", "500"}, "green:lan4": {"timer", "0", "100"},
	} {
		if got := [3]string{read(t, dir, name, "trigger"), read(t, dir, name, "brightness"), read(t, dir, name, "delay_on")}; got != w {
			t.Errorf("%s: %v, want %v", name, got, w)
		}
	}
	if read(t, dir, "green:wlan", "trigger") != "none timer [switch0] netdev" {
		t.Error("the WLAN light, the link to the main router, was touched")
	}

	m["sensors"] = "" // unmapped: given back
	l.Apply(m, map[string]ledState{"sensors": ledOn, "main": ledOn})
	if got := read(t, dir, "green:lan1", "trigger"); got != "switch0" {
		t.Errorf("an unmapped light should get its trigger back: %q", got)
	}
	l.Restore()
	if got := read(t, dir, "green:lan3", "trigger"); got != "switch0" {
		t.Errorf("stopping should give the lights back: %q", got)
	}
}

func TestLEDStates(t *testing.T) {
	a := simApp(t)
	cfg := a.store.Get()
	cfg.Sensors = []SensorConf{{ID: "28A", Role: roleStove}, {ID: "28B", Role: roleRoom}}
	rs := []Reading{{ID: "28A", Temp: 75, OK: true}, {ID: "28B", Temp: 21, OK: true}}
	st := a.ledStates(cfg, rs, Decision{On: true, Since: 1}, Decision{})
	if st["sensors"] != ledOn || st["stove"] != ledOn {
		t.Errorf("all read, stove 75 °C: %v", st)
	}
	rs[1].OK = false
	rs[0].Temp = 95
	st = a.ledStates(cfg, rs, Decision{On: true, Forced: true}, Decision{})
	if st["sensors"] != ledSlow || st["stove"] != ledFast || st["main"] != ledFast || st["attention"] != ledFast {
		t.Errorf("a sensor missing, stove 95 °C, main forced on: %v", st)
	}
}
