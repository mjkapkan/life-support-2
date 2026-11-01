package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(indexHTML)
	})
	mux.HandleFunc("GET /api/state", a.apiState)
	mux.HandleFunc("GET /api/history", a.apiHistory)
	mux.HandleFunc("GET /api/export", a.apiExport)
	mux.HandleFunc("GET /metrics", a.apiMetrics)
	mux.HandleFunc("POST /api/mode", handle(a, a.setMode))
	mux.HandleFunc("POST /api/settings", handle(a, a.setSettings))
	mux.HandleFunc("POST /api/sensor", handle(a, a.setSensor))
	mux.HandleFunc("POST /api/plug", handle(a, a.setPlug))
	mux.HandleFunc("POST /api/plug/forget", handle(a, a.forgetPlug))
	mux.HandleFunc("POST /api/pair", handle(a, a.pair))
	mux.HandleFunc("POST /api/rescan", handle(a, func(struct{}) error { a.sensors.Rescan(); return nil }))
	if a.sim != nil {
		mux.HandleFunc("POST /api/sim", handle(a, a.sim.control))
	}
	return mux
}

// handle wraps a change: password check, JSON only (which also stops a
// plain cross-site form post), decode, apply, 204.
func handle[T any](a *App, fn func(T) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if pw := a.store.Get().Password; pw != "" {
			if _, got, ok := r.BasicAuth(); !ok || subtle.ConstantTimeCompare([]byte(got), []byte(pw)) != 1 {
				w.Header().Set("WWW-Authenticate", `Basic realm="heating"`)
				http.Error(w, "password required", http.StatusUnauthorized)
				return
			}
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			http.Error(w, "send JSON", http.StatusUnsupportedMediaType)
			return
		}
		var req T
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil && err != io.EOF {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := fn(req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

type plugView struct {
	PlugConf
	PlugStatus
}

type pumpView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Mode string `json:"mode"`
	Decision
	Plug *plugView `json:"plug"`
}

type sensorView struct {
	Reading
	Name   string  `json:"name"`
	Role   string  `json:"role"`
	Offset float64 `json:"offset"`
}

func (a *App) apiState(w http.ResponseWriter, r *http.Request) {
	cfg := a.store.Get()
	readings := a.readings(cfg)
	a.mu.Lock()
	decisions := map[string]Decision{pumpMain: a.main, pumpFloor: a.floor}
	stability := a.stability
	a.mu.Unlock()

	var v struct {
		Now       int64        `json:"now"`
		Uptime    int64        `json:"uptime"`
		Sim       *simStatus   `json:"sim"`
		Alarms    []string     `json:"alarms"`
		Stove     *float64     `json:"stove"`
		Room      *float64     `json:"room"`
		FloorRet  *float64     `json:"floor_return"`
		Stability Stability    `json:"stability"`
		Pumps     []pumpView   `json:"pumps"`
		Sensors   []sensorView `json:"sensors"`
		Roles     []string     `json:"roles"`
		Bus       struct {
			Port      string `json:"port"`
			Error     string `json:"error"`
			Parasitic bool   `json:"parasitic"`
		} `json:"bus"`
		Zigbee struct {
			Status  string     `json:"status"`
			Port    string     `json:"port"`
			Version string     `json:"version"`
			Channel int        `json:"channel"`
			Permit  int        `json:"permit"`
			Plugs   []plugView `json:"plugs"`
		} `json:"zigbee"`
		Settings Settings `json:"settings"`
		Events   []Event  `json:"events"`
		Mem      struct {
			Heap uint64 `json:"heap"`
			Sys  uint64 `json:"sys"`
		} `json:"mem"`
	}
	v.Now, v.Uptime = now().Unix(), int64(now().Sub(a.started).Seconds())
	if a.sim != nil {
		v.Sim = a.sim.Status()
	}
	v.Roles, v.Settings, v.Events = sensorRoles, cfg.Control, a.events.Recent(40)
	v.Stability = stability
	for role, dst := range map[string]**float64{roleStove: &v.Stove, roleRoom: &v.Room, roleFloorReturn: &v.FloorRet} {
		if t, ok := roleValue(cfg, readings, role); ok {
			*dst = &t
		}
	}
	for _, rd := range readings {
		sv := sensorView{Reading: rd}
		if sc := cfg.sensor(rd.ID); sc != nil {
			sv.Name, sv.Role, sv.Offset = sc.Name, sc.Role, sc.Offset
		}
		v.Sensors = append(v.Sensors, sv)
	}
	v.Bus.Port, v.Bus.Error, v.Bus.Parasitic = a.sensors.Bus()
	v.Zigbee.Status, v.Zigbee.Port, v.Zigbee.Version, v.Zigbee.Permit = a.zb.Info()
	v.Zigbee.Channel = cfg.ZigbeeChannel
	for _, p := range cfg.Plugs {
		v.Zigbee.Plugs = append(v.Zigbee.Plugs, plugView{p, a.zb.Status(p.IEEE)})
	}
	for _, id := range []string{pumpMain, pumpFloor} {
		pv := pumpView{ID: id, Name: pumpName(id), Mode: cfg.Modes[id], Decision: decisions[id]}
		if p := cfg.plugFor(id); p != nil {
			pv.Plug = &plugView{*p, a.zb.Status(p.IEEE)}
		}
		v.Pumps = append(v.Pumps, pv)
	}
	v.Alarms = a.alarms(cfg, v.Sensors, v.Pumps, v.Zigbee.Status, v.Bus.Error)
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	v.Mem.Heap, v.Mem.Sys = ms.HeapAlloc, ms.Sys
	writeJSON(w, v)
}

func (a *App) alarms(cfg Config, sensors []sensorView, pumps []pumpView, zbStatus, busErr string) []string {
	out := []string{}
	if busErr != "" {
		out = append(out, "1-Wire bus: "+busErr)
	}
	if zbStatus != "ready" {
		out = append(out, "Zigbee: "+zbStatus)
	}
	for role, why := range map[string]string{
		roleStove:       "the main pump runs as a fail-safe",
		roleFloorReturn: "the floor pump stays off",
		roleRoom:        "the house target is not applied",
	} {
		if !slices.ContainsFunc(cfg.Sensors, func(s SensorConf) bool { return s.Role == role }) {
			out = append(out, fmt.Sprintf("No sensor has the %s role, so %s", strings.ReplaceAll(role, "_", " "), why))
		}
	}
	sort.Strings(out)
	for _, s := range sensors {
		if s.Role != "" && !s.OK {
			why := s.Err
			if why == "" {
				why = "no reading yet"
			}
			out = append(out, fmt.Sprintf("Sensor %s (%s) has no valid reading: %s", orID(s.Name, s.ID), strings.ReplaceAll(s.Role, "_", " "), why))
		}
	}
	for _, p := range pumps {
		switch {
		case p.Forced:
			out = append(out, p.Name+": "+p.Reason)
		}
		switch {
		case p.Plug == nil:
			out = append(out, "No plug is assigned to the "+strings.ToLower(p.Name))
		case !p.Plug.Online:
			out = append(out, p.Name+" plug is not answering")
		case p.Plug.Known && !p.Hold && p.Plug.Actual != p.On && now().Unix()-p.Since > 120:
			out = append(out, fmt.Sprintf("%s plug is %s but should be %s", p.Name, onOff(p.Plug.Actual), onOff(p.On)))
		}
	}
	return out
}

func onOff(b bool) string {
	if b {
		return "ON"
	}
	return "OFF"
}

func orID(name, id string) string {
	if name != "" {
		return name
	}
	return id
}

func (a *App) apiHistory(w http.ResponseWriter, r *http.Request) {
	hours, err := strconv.Atoi(r.URL.Query().Get("hours"))
	if err != nil || hours < 1 {
		hours = 24
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	a.hist.WriteJSON(w, now().Add(-time.Duration(hours)*time.Hour), 720)
}

// apiExport serves the minute history for a PC to collect:
// /api/export?from=UNIX&to=UNIX (default: the last 24 hours).
func (a *App) apiExport(w http.ResponseWriter, r *http.Request) {
	to := now().Unix()
	from := to - 86400
	if v, err := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64); err == nil {
		from = v
	}
	if v, err := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64); err == nil {
		to = v
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	a.hist.Export(w, from, to)
}

// apiMetrics serves the current values in Prometheus text format, for a PC
// running Prometheus, VictoriaMetrics or Grafana Agent to scrape.
func (a *App) apiMetrics(w http.ResponseWriter, r *http.Request) {
	cfg := a.store.Get()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintln(w, "# TYPE heating_temperature_celsius gauge")
	for _, rd := range a.readings(cfg) {
		if !rd.OK {
			continue
		}
		name, role := "", ""
		if sc := cfg.sensor(rd.ID); sc != nil {
			name, role = sc.Name, sc.Role
		}
		fmt.Fprintf(w, "heating_temperature_celsius{id=%q,name=%q,role=%q} %g\n", rd.ID, name, role, rd.Temp)
	}
	a.mu.Lock()
	decisions := map[string]Decision{pumpMain: a.main, pumpFloor: a.floor}
	stability := a.stability
	a.mu.Unlock()
	fmt.Fprintln(w, "# TYPE heating_pump_on gauge")
	for _, id := range []string{pumpMain, pumpFloor} {
		fmt.Fprintf(w, "heating_pump_on{pump=%q} %d\n", id, b2i(decisions[id].On))
		if p := cfg.plugFor(id); p != nil {
			st := a.zb.Status(p.IEEE)
			fmt.Fprintf(w, "heating_plug_online{pump=%q} %d\n", id, b2i(st.Online))
			if st.Known {
				fmt.Fprintf(w, "heating_plug_relay_on{pump=%q} %d\n", id, b2i(st.Actual))
			}
		}
	}
	fmt.Fprintf(w, "heating_stove_stability_ratio %g\n", stability.Fraction)
	fmt.Fprintf(w, "heating_uptime_seconds %d\n", int64(now().Sub(a.started).Seconds()))
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (a *App) setMode(req struct{ Pump, Mode string }) error {
	if req.Pump != pumpMain && req.Pump != pumpFloor {
		return errors.New("unknown pump")
	}
	if req.Mode != modeAuto && req.Mode != modeOn && req.Mode != modeOff {
		return errors.New("mode must be auto, on or off")
	}
	if err := a.store.Update(func(c *Config) error { c.Modes[req.Pump] = req.Mode; return nil }); err != nil {
		return err
	}
	word := map[string]string{modeAuto: "automatic", modeOn: "manual ON", modeOff: "manual OFF"}[req.Mode]
	a.events.Add("%s set to %s from the web page", pumpName(req.Pump), word)
	a.kickControl()
	return nil
}

func (a *App) setSettings(s Settings) error {
	if err := s.validate(); err != nil {
		return err
	}
	if err := a.store.Update(func(c *Config) error { c.Control = s; return nil }); err != nil {
		return err
	}
	a.events.Add("Control settings changed from the web page")
	a.kickControl()
	return nil
}

func (a *App) setSensor(req SensorConf) error {
	if !slices.Contains(sensorRoles, req.Role) {
		return errors.New("unknown role")
	}
	if len(req.Name) > 40 {
		return errors.New("name too long")
	}
	if math.IsNaN(req.Offset) || req.Offset < -10 || req.Offset > 10 {
		return errors.New("adjustment must be -10 to +10 °C")
	}
	err := a.store.Update(func(c *Config) error {
		s := c.sensor(req.ID)
		if s == nil {
			return errors.New("unknown sensor")
		}
		s.Name, s.Role, s.Offset = strings.TrimSpace(req.Name), req.Role, math.Round(req.Offset*100)/100
		return nil
	})
	if err == nil {
		a.events.Add("Sensor %s is now %q (%s, adjusted %+g °C)", req.ID, req.Name, orID(req.Role, "no role"), req.Offset)
		a.kickControl()
	}
	return err
}

func (a *App) setPlug(req struct{ IEEE, Name, Role string }) error {
	if req.Role != "" && req.Role != pumpMain && req.Role != pumpFloor {
		return errors.New("role must be main, floor or empty")
	}
	var plug PlugConf
	err := a.store.Update(func(c *Config) error {
		p := c.plug(req.IEEE)
		if p == nil {
			return errors.New("unknown plug")
		}
		if req.Role != "" && (!p.Switch || p.EP == 0) {
			return errors.New("this device has no on/off switch")
		}
		for i := range c.Plugs {
			if c.Plugs[i].Role == req.Role {
				c.Plugs[i].Role = ""
			}
		}
		p.Name, p.Role = strings.TrimSpace(req.Name), req.Role
		plug = *p
		return nil
	})
	if err != nil {
		return err
	}
	if req.Role != "" {
		a.events.Add("Plug %s now drives the %s", req.IEEE, strings.ToLower(pumpName(req.Role)))
		go a.zb.SetPowerOnState(plug, req.Role == pumpMain)
	}
	a.kickControl()
	return nil
}

func (a *App) forgetPlug(req struct{ IEEE string }) error {
	err := a.store.Update(func(c *Config) error {
		i := slices.IndexFunc(c.Plugs, func(p PlugConf) bool { return p.IEEE == req.IEEE })
		if i < 0 {
			return errors.New("unknown plug")
		}
		c.Plugs = slices.Delete(c.Plugs, i, i+1)
		return nil
	})
	if err == nil {
		a.events.Add("Plug %s removed from the list (it stays in the Zigbee network until reset)", req.IEEE)
	}
	return err
}

func (a *App) pair(req struct{ Seconds int }) error {
	if req.Seconds == 0 {
		req.Seconds = 120
	}
	if req.Seconds < 10 || req.Seconds > 254 {
		return errors.New("pairing time must be 10 to 254 seconds")
	}
	return a.zb.PermitJoin(req.Seconds)
}
