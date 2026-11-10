package main

import (
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The router's own lights, through the kernel's LED class
// (/sys/class/leds/<name>/{trigger,brightness,delay_on,delay_off}). Each
// function below drives one light: steady on for OK or running, a slow blink
// when something needs attention, a fast blink for a fail-safe or an alarm.
// Blinking is the kernel's timer trigger, so it costs no CPU here. Lights not
// mapped are left alone: the router is a Wi-Fi client with no cables, so the
// WLAN light keeps showing its link to the main router and the port lights
// are free. Lights taken over get their old trigger back when the controller
// stops or the mapping changes.

type ledState int

const (
	ledOff ledState = iota
	ledOn
	ledSlow
	ledFast
)

func (s ledState) String() string { return [...]string{"off", "on", "slow", "fast"}[s] }

// The functions, in the order the page lists them.
var ledFunctions = []string{"sensors", "main", "floor", "stove", "zigbee", "remote", "attention"}

// defaultLEDs picks lights by name for each function, as OpenWrt names them
// on a TL-WR842N v2 ("green:lan1", "tp-link:green:lan1", "green:usb"...).
var defaultLEDs = map[string][]string{
	"sensors": {"lan1"}, "main": {"lan2"}, "floor": {"lan3"}, "stove": {"lan4"}, "zigbee": {"usb", "3g"}, "remote": {"wan"},
	"attention": {"qss", "wps"},
}

var ledsDir = "/sys/class/leds" // tests point it elsewhere

type LEDs struct {
	mu      sync.Mutex
	set     map[string]ledState  // by light: what was last written
	orig    map[string]ledSaved  // by light: how it was before the controller took it
	testing map[string]time.Time // by light: blinking for a test until then
	shown   map[string]ledState  // by function: for the page
	warned  map[string]bool
	now     func() time.Time // tests set it
}

// ledSaved is a light as the controller found it. The brightness matters for
// a light with no trigger, such as the system light left on after boot.
type ledSaved struct{ trigger, brightness string }

// ledTestTime is how long a test blinks a light.
const ledTestTime = 5 * time.Second

func newLEDs() *LEDs {
	return &LEDs{set: map[string]ledState{}, orig: map[string]ledSaved{}, testing: map[string]time.Time{},
		shown: map[string]ledState{}, warned: map[string]bool{}, now: time.Now}
}

// availableLEDs lists the lights the kernel offers.
func availableLEDs() []string {
	entries, err := os.ReadDir(ledsDir)
	if err != nil {
		return []string{}
	}
	out := []string{}
	for _, e := range entries {
		out = append(out, e.Name())
	}
	slices.Sort(out)
	return out
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]`)

// ledMap is the configured mapping, or the default one picked by name.
func ledMap(cfg Config, available []string) map[string]string {
	if cfg.LEDs != nil {
		return cfg.LEDs
	}
	out := map[string]string{}
	for f, wants := range defaultLEDs {
		for _, name := range available {
			parts := strings.Split(name, ":")
			if slices.Contains(wants, nonAlnum.ReplaceAllString(strings.ToLower(parts[len(parts)-1]), "")) {
				out[f] = name
				break
			}
		}
	}
	return out
}

// Apply shows the states (by function) on the mapped lights, writing only
// what changed, and gives back lights no longer mapped.
func (l *LEDs) Apply(mapping map[string]string, states map[string]ledState) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.shown = states
	t := l.now()
	for name, until := range l.testing {
		if t.After(until) {
			delete(l.testing, name)
		}
	}
	used := map[string]bool{}
	for f, name := range mapping {
		st, ok := states[f]
		if name == "" || !ok {
			continue
		}
		used[name] = true
		if _, busy := l.testing[name]; busy {
			continue
		}
		if cur, done := l.set[name]; done && cur == st {
			continue
		}
		if _, taken := l.orig[name]; !taken {
			l.orig[name] = savedLED(name)
		}
		if err := writeLED(name, st); err != nil {
			if !l.warned[name] {
				log.Printf("light %s: %v", name, err) // once: as a user rather than root, every write fails
				l.warned[name] = true
			}
			continue
		}
		l.set[name] = st
	}
	for name := range l.orig {
		if _, busy := l.testing[name]; !used[name] && !busy {
			l.release(name)
		}
	}
}

// Test blinks the lights fast for ledTestTime, so the owner can see which is
// which. Then Apply shows them as before: what their function shows, or for a
// light no function uses, how it was.
func (l *LEDs) Test(names []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	until := l.now().Add(ledTestTime)
	var first error
	for _, name := range names {
		if _, taken := l.orig[name]; !taken {
			l.orig[name] = savedLED(name)
		}
		if err := writeLED(name, ledFast); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		l.testing[name] = until
		delete(l.set, name)
	}
	return first
}

// Reassert forgets what was written, so the next Apply writes everything
// again: OpenWrt's led service may have reset a light.
func (l *LEDs) Reassert() {
	l.mu.Lock()
	clear(l.set)
	l.mu.Unlock()
}

// Restore gives every light back its old trigger.
func (l *LEDs) Restore() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for name := range l.orig {
		l.release(name)
	}
}

func (l *LEDs) release(name string) {
	o := l.orig[name]
	if o.trigger == "" {
		o.trigger = "none"
	}
	ledWrite(name, "trigger", o.trigger)
	if o.trigger == "none" && o.brightness != "" {
		ledWrite(name, "brightness", o.brightness)
	}
	delete(l.orig, name)
	delete(l.set, name)
}

func savedLED(name string) ledSaved {
	b, _ := os.ReadFile(filepath.Join(ledsDir, name, "brightness"))
	return ledSaved{currentTrigger(name), strings.TrimSpace(string(b))}
}

// Shown is what each function shows now, for the page.
func (l *LEDs) Shown() map[string]string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string]string{}
	for f, st := range l.shown {
		out[f] = st.String()
	}
	return out
}

func currentTrigger(name string) string {
	b, err := os.ReadFile(filepath.Join(ledsDir, name, "trigger"))
	if err != nil {
		return ""
	}
	for _, t := range strings.Fields(string(b)) { // "none timer [switch0] netdev"
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			return strings.Trim(t, "[]")
		}
	}
	return ""
}

func writeLED(name string, st ledState) error {
	switch st {
	case ledSlow, ledFast:
		on, off := "500", "500"
		if st == ledFast {
			on, off = "100", "100"
		}
		if err := ledWrite(name, "trigger", "timer"); err != nil {
			return err
		}
		if err := ledWrite(name, "delay_on", on); err != nil {
			return err
		}
		return ledWrite(name, "delay_off", off)
	}
	if err := ledWrite(name, "trigger", "none"); err != nil {
		return err
	}
	level := "0"
	if st == ledOn {
		level = "1"
		if b, err := os.ReadFile(filepath.Join(ledsDir, name, "max_brightness")); err == nil {
			level = strings.TrimSpace(string(b))
		}
	}
	return ledWrite(name, "brightness", level)
}

func ledWrite(name, file, value string) error {
	return os.WriteFile(filepath.Join(ledsDir, name, file), []byte(value), 0o644)
}

// ledStates works out what each function shows.
func (a *App) ledStates(cfg Config, rs []Reading, main, floor Decision) map[string]ledState {
	st := map[string]ledState{}

	_, busErr, _ := a.sensors.Bus()
	assigned, bad := 0, 0
	for _, r := range rs {
		if sc := cfg.sensor(r.ID); sc != nil && sc.Role != "" {
			assigned++
			if !r.OK {
				bad++
			}
		}
	}
	switch {
	case busErr.Key != "" && busErr.Key != "bus.empty" || assigned > 0 && bad == assigned:
		st["sensors"] = ledFast // no adapter, or nothing reads
	case bad > 0:
		st["sensors"] = ledSlow
	case assigned > 0:
		st["sensors"] = ledOn
	}

	ready, zbStatus, _, _, _ := a.zb.Info()
	silent := false
	for id, d := range map[string]Decision{pumpMain: main, pumpFloor: floor} {
		p := cfg.plugFor(id)
		var plug PlugStatus
		if p != nil {
			plug = a.zb.Status(p.IEEE)
		}
		switch {
		case d.Forced:
			st[id] = ledFast
		case p == nil || !plug.Online || plug.Known && !d.Hold && plug.Actual != d.On && now().Unix()-d.Since > 120:
			st[id] = ledSlow // it cannot be told what to do, or did not do it
			silent = silent || p != nil
		case d.On && !d.Hold:
			st[id] = ledOn
		default:
			st[id] = ledOff
		}
	}
	switch {
	case !ready:
		st["zigbee"] = ledFast
	case silent:
		st["zigbee"] = ledSlow
	default:
		st["zigbee"] = ledOn
	}

	switch c := a.cloud.Load(); {
	case c == nil:
		st["remote"] = ledOff // not set up
	case c.Connected():
		st["remote"] = ledOn
	default:
		st["remote"] = ledSlow
	}

	// Attention sums up the page's alarms: a reason to go and look.
	switch {
	case main.Forced || floor.Forced:
		st["attention"] = ledFast
	case len(a.alarms(cfg, rs, map[string]Decision{pumpMain: main, pumpFloor: floor}, ready, zbStatus, busErr)) > 0:
		st["attention"] = ledSlow
	default:
		st["attention"] = ledOff
	}

	stove, ok := roleValue(cfg, rs, roleStove)
	switch {
	case ok && stove >= cfg.Control.Overheat:
		st["stove"] = ledFast
	case ok && stove >= cfg.Control.MainOff:
		st["stove"] = ledOn
	default:
		st["stove"] = ledOff
	}
	return st
}
