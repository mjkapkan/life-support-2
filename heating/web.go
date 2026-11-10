package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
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
	mux.HandleFunc("POST /api/identify", handle(a, a.identify))
	mux.HandleFunc("POST /api/schedule", handle(a, a.setSchedule))
	mux.HandleFunc("POST /api/hold", handle(a, a.setHold))
	mux.HandleFunc("POST /api/cloud", handle(a, a.setOwners))
	mux.HandleFunc("POST /api/cloud/connect", handle(a, a.connectCloud))
	mux.HandleFunc("POST /api/cloud/disconnect", handle(a, a.disconnectCloud))
	mux.HandleFunc("POST /api/location", handle(a, a.setLocation))
	mux.HandleFunc("POST /api/leds", handle(a, a.setLEDs))
	mux.HandleFunc("POST /api/leds/test", handle(a, a.testLED))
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
			http.Error(w, asMsg(err).In(pickLang(r.URL.Query().Get("lang"))), http.StatusBadRequest)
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
	Error string `json:"error,omitempty"`
}

type pumpView struct {
	ID   string `json:"id"`
	Mode string `json:"mode"`
	Decision
	Plug *plugView `json:"plug"`
}

type sensorView struct {
	Reading
	Name   string  `json:"name"`
	Role   string  `json:"role"`
	Offset float64 `json:"offset"`
	Error  string  `json:"error,omitempty"`
}

type eventView struct {
	T   int64  `json:"t"`
	Msg string `json:"msg"`
}

// apiState is everything the page shows; ?lang=en|lt|uk picks the language
// of the messages in it.
func (a *App) apiState(w http.ResponseWriter, r *http.Request) {
	lang := pickLang(r.URL.Query().Get("lang"))
	cfg := a.store.Get()
	readings := a.readings(cfg)
	a.mu.Lock()
	decisions := map[string]Decision{pumpMain: a.main, pumpFloor: a.floor}
	stability, target := a.stability, a.target
	a.mu.Unlock()

	var v struct {
		Now     int64      `json:"now"`
		Uptime  int64      `json:"uptime"`
		Sim     *simStatus `json:"sim"`
		Alarms  []string   `json:"alarms"`
		Stove   *float64   `json:"stove"`
		Room    *float64   `json:"room"`
		Outdoor *float64   `json:"outdoor"` // from a sensor with the outdoor role
		Weather *struct {
			Temp float64 `json:"temp"`
			At   int64   `json:"at"`
		} `json:"weather"` // the outside temperature for the location, if fetched lately
		Location *Location          `json:"location"`
		Local    []string           `json:"local"`  // where this page opens on the home network
		Trends   map[string]float64 `json:"trends"` // °C change over the last trend_min minutes, by role
		LEDs     struct {
			Available []string          `json:"available"` // the router's lights
			Map       map[string]string `json:"map"`       // function -> light
			Shown     map[string]string `json:"shown"`     // function -> off, on, slow, fast
		} `json:"leds"`
		FloorRet  *float64     `json:"floor_return"`
		HouseRet  *float64     `json:"house_return"`
		Stability Stability    `json:"stability"`
		Pumps     []pumpView   `json:"pumps"`
		Sensors   []sensorView `json:"sensors"`
		Roles     []string     `json:"roles"`
		Identify  int          `json:"identify"` // seconds of fast reading left
		Bus       struct {
			Port      string `json:"port"`
			Error     string `json:"error"`
			Parasitic bool   `json:"parasitic"`
		} `json:"bus"`
		Zigbee struct {
			Ready   bool       `json:"ready"`
			Status  string     `json:"status"`
			Port    string     `json:"port"`
			Version string     `json:"version"`
			Channel int        `json:"channel"`
			Permit  int        `json:"permit"`
			Plugs   []plugView `json:"plugs"`
		} `json:"zigbee"`
		Settings    Settings    `json:"settings"`
		HouseTarget HouseTarget `json:"house_target"` // in force now: fixed, scheduled or held
		Schedule    Schedule    `json:"schedule"`
		ClockOK     bool        `json:"clock_ok"`
		Cloud       *cloudView  `json:"cloud"` // null without remote access
		Events      []eventView `json:"events"`
		Mem         struct {    // what a leak would show up in
			Heap       uint64 `json:"heap"`
			Sys        uint64 `json:"sys"`
			InUse      uint64 `json:"inuse"` // sys less what was handed back: what the router holds
			GC         uint32 `json:"gc"`
			Goroutines int    `json:"goroutines"`
			Files      int    `json:"files"` // open file descriptors
		} `json:"mem"`
	}
	v.Now, v.Uptime = now().Unix(), int64(now().Sub(a.started).Seconds())
	v.Alarms, v.Events = []string{}, []eventView{} // [] rather than null for the page
	if a.sim != nil {
		v.Sim = a.sim.Status()
	}
	v.Roles, v.Settings, v.Stability = sensorRoles, cfg.Control, stability
	v.HouseTarget, v.Schedule, v.ClockOK = target, cfg.Schedule, a.clockOK()
	if v.Schedule.Periods == nil {
		v.Schedule.Periods = []Period{}
	}
	if v.HouseTarget.Source == "" { // before the first control step
		v.HouseTarget = cfg.houseTarget(now(), v.ClockOK)
	}
	if c := a.cloud.Load(); c != nil {
		v.Cloud = c.view(lang, cfg.Cloud)
	}
	v.Identify = int(a.sensors.FastLeft().Seconds())
	for _, e := range a.events.Recent(40) {
		v.Events = append(v.Events, eventView{e.T, e.Msg.In(lang)})
	}
	v.Location, v.Local = cfg.Location, localURLs(a.listen)
	v.LEDs.Available = availableLEDs()
	v.LEDs.Map, v.LEDs.Shown = ledMap(cfg, v.LEDs.Available), a.leds.Shown()
	v.Trends = map[string]float64{}
	for _, role := range []string{roleStove, roleRoom, roleHouseReturn, roleFloorReturn} {
		var ids []string
		for _, sc := range cfg.Sensors {
			if sc.Role == role {
				ids = append(ids, sc.ID)
			}
		}
		if d, ok := a.hist.Trend(ids, role == roleRoom, time.Duration(cfg.Control.TrendMin)*time.Minute); ok {
			v.Trends[role] = math.Round(d*100) / 100
		}
	}
	if temp, at, ok := a.weather.Now(); ok {
		v.Weather = &struct {
			Temp float64 `json:"temp"`
			At   int64   `json:"at"`
		}{temp, at.Unix()}
	}
	for role, dst := range map[string]**float64{roleStove: &v.Stove, roleRoom: &v.Room, roleFloorReturn: &v.FloorRet, roleHouseReturn: &v.HouseRet, roleOutdoor: &v.Outdoor} {
		if t, ok := roleValue(cfg, readings, role); ok {
			*dst = &t
		}
	}
	for _, rd := range readings {
		sv := sensorView{Reading: rd, Error: rd.Err.In(lang)}
		if sc := cfg.sensor(rd.ID); sc != nil {
			sv.Name, sv.Role, sv.Offset = sc.Name, sc.Role, sc.Offset
		}
		v.Sensors = append(v.Sensors, sv)
	}
	port, busErr, para := a.sensors.Bus()
	v.Bus.Port, v.Bus.Error, v.Bus.Parasitic = port, busErr.In(lang), para
	ready, zbStatus, zbPort, zbVersion, permit := a.zb.Info()
	v.Zigbee.Ready, v.Zigbee.Status, v.Zigbee.Port, v.Zigbee.Version, v.Zigbee.Permit = ready, zbStatus.In(lang), zbPort, zbVersion, permit
	v.Zigbee.Channel = cfg.ZigbeeChannel
	plug := func(p PlugConf) *plugView {
		st := a.zb.Status(p.IEEE)
		return &plugView{p, st, st.Err.In(lang)}
	}
	for _, p := range cfg.Plugs {
		v.Zigbee.Plugs = append(v.Zigbee.Plugs, *plug(p))
	}
	for _, id := range []string{pumpMain, pumpFloor} {
		d := decisions[id]
		d.Reason = d.Why.In(lang)
		pv := pumpView{ID: id, Mode: cfg.Modes[id], Decision: d}
		if p := cfg.plugFor(id); p != nil {
			pv.Plug = plug(*p)
		}
		v.Pumps = append(v.Pumps, pv)
	}
	for _, m := range a.alarms(cfg, readings, decisions, ready, zbStatus, busErr) {
		v.Alarms = append(v.Alarms, m.In(lang))
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	v.Mem.Heap, v.Mem.Sys, v.Mem.InUse, v.Mem.GC = ms.HeapAlloc, ms.Sys, ms.Sys-ms.HeapReleased, ms.NumGC
	v.Mem.Goroutines = runtime.NumGoroutine()
	if fds, err := os.ReadDir("/proc/self/fd"); err == nil {
		v.Mem.Files = len(fds)
	}
	writeJSON(w, v)
}

func (a *App) alarms(cfg Config, readings []Reading, decisions map[string]Decision, zbReady bool, zbStatus, busErr Msg) []Msg {
	out := []Msg{}
	if busErr.Key != "" {
		out = append(out, M("a.bus", busErr))
	}
	if !zbReady {
		out = append(out, M("a.zigbee", zbStatus))
	}
	roles := []string{roleStove, roleFloorReturn, roleRoom}
	if cfg.Control.Priority == prioHouse {
		roles = append(roles, roleHouseReturn)
	}
	for _, role := range roles {
		if !slices.ContainsFunc(cfg.Sensors, func(s SensorConf) bool { return s.Role == role }) {
			out = append(out, M("a.no_role."+role))
		}
	}
	for _, rd := range readings {
		sc := cfg.sensor(rd.ID)
		if sc == nil || sc.Role == "" || rd.OK {
			continue
		}
		why := rd.Err
		if why.Key == "" {
			why = M("sensor.no_reading_yet")
		}
		out = append(out, M("a.sensor_bad", orID(sc.Name, rd.ID), M("role."+sc.Role), why))
	}
	for _, id := range []string{pumpMain, pumpFloor} {
		d, name := decisions[id], M("pump."+id)
		if d.Forced {
			out = append(out, M("a.pump_forced", name, d.Why))
		}
		p := cfg.plugFor(id)
		if p == nil {
			out = append(out, M("a.no_plug", name))
			continue
		}
		switch st := a.zb.Status(p.IEEE); {
		case !st.Online:
			out = append(out, M("a.plug_silent", name))
		case st.Known && !d.Hold && st.Actual != d.On && now().Unix()-d.Since > 120:
			out = append(out, M("a.plug_mismatch", name, onOff(st.Actual), onOff(d.On)))
		}
	}
	return out
}

func onOff(b bool) Msg {
	if b {
		return M("w.ON")
	}
	return M("w.OFF")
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
		return errMsg("v.pump")
	}
	if req.Mode != modeAuto && req.Mode != modeOn && req.Mode != modeOff {
		return errMsg("v.mode")
	}
	if err := a.store.Update(func(c *Config) error { c.Modes[req.Pump] = req.Mode; return nil }); err != nil {
		return err
	}
	a.events.Add(M("ev.mode_set", M("pump."+req.Pump), M("mode."+req.Mode)))
	a.kickControl()
	return nil
}

func (a *App) setSettings(s Settings) error {
	if err := s.validate(); err != nil {
		return err
	}
	before := a.store.Get().Control.Priority
	if err := a.store.Update(func(c *Config) error { c.Control = s; return nil }); err != nil {
		return err
	}
	if s.Priority != before {
		a.events.Add(M("ev.priority", M("prio."+s.Priority)))
	} else {
		a.events.Add(M("ev.settings"))
	}
	a.kickControl()
	return nil
}

func (a *App) setSensor(req SensorConf) error {
	if !slices.Contains(sensorRoles, req.Role) {
		return errMsg("v.role")
	}
	if len(req.Name) > 40 {
		return errMsg("v.name")
	}
	if math.IsNaN(req.Offset) || req.Offset < -10 || req.Offset > 10 {
		return errMsg("v.offset")
	}
	err := a.store.Update(func(c *Config) error {
		s := c.sensor(req.ID)
		if s == nil {
			return errMsg("v.sensor")
		}
		s.Name, s.Role, s.Offset = strings.TrimSpace(req.Name), req.Role, math.Round(req.Offset*100)/100
		return nil
	})
	if err == nil {
		a.events.Add(M("ev.sensor_set", req.ID, strings.TrimSpace(req.Name), M("role."+req.Role), fmt.Sprintf("%+g", req.Offset)))
		a.kickControl()
	}
	return err
}

func (a *App) setPlug(req struct{ IEEE, Name, Role string }) error {
	if req.Role != "" && req.Role != pumpMain && req.Role != pumpFloor {
		return errMsg("v.plug_role")
	}
	var plug PlugConf
	err := a.store.Update(func(c *Config) error {
		p := c.plug(req.IEEE)
		if p == nil {
			return errMsg("v.plug")
		}
		if req.Role != "" && (!p.Switch || p.EP == 0) {
			return errMsg("v.no_switch")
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
		a.events.Add(M("ev.plug_drives", req.IEEE, M("pump."+req.Role)))
		go a.zb.SetPowerOnState(plug, req.Role == pumpMain)
	} else {
		a.events.Add(M("ev.plug_unused", req.IEEE))
	}
	a.kickControl()
	return nil
}

func (a *App) forgetPlug(req struct{ IEEE string }) error {
	err := a.store.Update(func(c *Config) error {
		i := slices.IndexFunc(c.Plugs, func(p PlugConf) bool { return p.IEEE == req.IEEE })
		if i < 0 {
			return errMsg("v.plug")
		}
		c.Plugs = slices.Delete(c.Plugs, i, i+1)
		return nil
	})
	if err == nil {
		a.events.Add(M("ev.plug_removed", req.IEEE))
	}
	return err
}

// identify reads the sensors every second for a while, to find one by
// warming it in the hand; {"seconds":0} ends it.
func (a *App) identify(req struct{ Seconds int }) error {
	if req.Seconds < 0 || req.Seconds > 600 {
		return errMsg("v.identify")
	}
	a.sensors.Fast(time.Duration(req.Seconds) * time.Second)
	return nil
}

func (a *App) pair(req struct{ Seconds int }) error {
	if req.Seconds == 0 {
		req.Seconds = 120
	}
	if req.Seconds < 10 || req.Seconds > 254 {
		return errMsg("v.pair_time")
	}
	return a.zb.PermitJoin(req.Seconds)
}

func (a *App) setSchedule(s Schedule) error {
	if err := s.validate(); err != nil {
		return err
	}
	before := a.store.Get().Schedule.On
	if err := a.store.Update(func(c *Config) error { c.Schedule, c.Hold = s, nil; return nil }); err != nil {
		return err
	}
	switch {
	case s.On && !before:
		a.events.Add(M("ev.schedule_on"))
	case !s.On && before:
		a.events.Add(M("ev.schedule_off"))
	default:
		a.events.Add(M("ev.schedule_set"))
	}
	a.kickControl()
	return nil
}

// setHold changes the house target until the schedule's next switch, as the
// −/+ buttons do while the schedule runs; {"target":0} goes back to it.
func (a *App) setHold(req struct{ Target float64 }) error {
	if req.Target == 0 {
		if err := a.store.Update(func(c *Config) error { c.Hold = nil; return nil }); err != nil {
			return err
		}
		a.events.Add(M("ev.hold_end"))
		a.kickControl()
		return nil
	}
	if math.IsNaN(req.Target) || req.Target < 5 || req.Target > 30 {
		return errMsg("v.hold")
	}
	cfg := a.store.Get()
	ht := cfg.houseTarget(now(), a.clockOK())
	if ht.Source != "schedule" && ht.Source != "hold" {
		return errMsg("v.no_schedule")
	}
	h := &Hold{Target: math.Round(req.Target*10) / 10, Until: ht.Until}
	if err := a.store.Update(func(c *Config) error { c.Hold = h; return nil }); err != nil {
		return err
	}
	until := time.Unix(h.Until, 0)
	if loc, err := zone(cfg.Schedule.Zone); err == nil {
		until = until.In(loc)
	}
	a.events.Add(M("ev.hold", h.Target, until.Format("15:04")))
	a.kickControl()
	return nil
}

// setOwners decides who may use the remote page. It is not among the remote
// paths: only the page at home can change it.
func (a *App) setOwners(req struct{ Owners []string }) error {
	list, err := parseOwners(req.Owners)
	if err != nil {
		return err
	}
	if err := a.store.Update(func(c *Config) error {
		if c.Cloud.House == "" {
			return errMsg("v.no_cloud")
		}
		c.Cloud.Owners = list
		return nil
	}); err != nil {
		return err
	}
	a.events.Add(M("ev.owners", strings.Join(list, ", ")))
	return nil
}

// setLocation is where the house is, for the outside temperature; {} removes it.
func (a *App) setLocation(l Location) error {
	if l == (Location{}) {
		if err := a.store.Update(func(c *Config) error { c.Location = nil; return nil }); err != nil {
			return err
		}
		a.events.Add(M("ev.location_cleared"))
		a.weather.Moved()
		return nil
	}
	if err := l.validate(); err != nil {
		return err
	}
	l.Name = strings.TrimSpace(l.Name)
	l.Lat, l.Lon = math.Round(l.Lat*100)/100, math.Round(l.Lon*100)/100 // about 1 km: enough for the weather
	if err := a.store.Update(func(c *Config) error { c.Location = &l; return nil }); err != nil {
		return err
	}
	a.events.Add(M("ev.location", l.Name))
	a.weather.Moved()
	return nil
}

// connectCloud joins the remote page from the page at home. Like the owners
// list, it is not among the remote paths.
func (a *App) connectCloud(req struct{ Owners []string }) error {
	if testVersion {
		return errMsg("v.test_version")
	}
	if cloudProject == "" {
		return errMsg("cloud.no_project")
	}
	if a.store.Get().Cloud.House != "" {
		return errMsg("v.cloud_joined")
	}
	list, err := parseOwners(req.Owners)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return errMsg("v.owners_none")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conf, err := joinCloud(ctx, cloudProject, cloudAPIKey, list)
	if err != nil {
		return errMsg("cloud.join_failed", err.Error())
	}
	if err := a.store.Update(func(c *Config) error { c.Cloud = conf; return nil }); err != nil {
		return err
	}
	a.events.Add(M("ev.cloud_joined", strings.Join(list, ", ")))
	a.startCloud(conf)
	return nil
}

// disconnectCloud stops the sync and forgets the house. What was uploaded
// stays in Firestore; connecting again starts a new house, which gets the
// whole history kept here, so the upload cursor goes too.
func (a *App) disconnectCloud(struct{}) error {
	if c := a.cloud.Swap(nil); c != nil {
		c.Stop()
		c.forget()
	}
	if err := a.store.Update(func(c *Config) error { c.Cloud = CloudConf{}; return nil }); err != nil {
		return err
	}
	a.events.Add(M("ev.cloud_left"))
	return nil
}

// localURLs lists the addresses the page can be opened at on the home
// network, for the remote page to link to.
func localURLs(listen string) []string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return []string{}
	}
	if host != "" && host != "0.0.0.0" && host != "::" {
		return []string{"http://" + net.JoinHostPort(host, port)}
	}
	var ips []net.IP
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
				ips = append(ips, n.IP)
			}
		}
	} else if c, err := net.Dial("udp", "192.0.2.1:9"); err == nil {
		// No interface list (QEMU's user mode garbles netlink): ask which
		// address the way out would use. A UDP "connection" sends nothing.
		ips = append(ips, c.LocalAddr().(*net.UDPAddr).IP)
		c.Close()
	}
	out := []string{}
	for _, ip := range ips {
		out = append(out, "http://"+net.JoinHostPort(ip.String(), port))
	}
	return out
}

// testLED blinks one light, or "all" of them, for a few seconds.
func (a *App) testLED(req struct{ LED string }) error {
	names := availableLEDs()
	if req.LED != "all" {
		if !slices.Contains(names, req.LED) {
			return errMsg("v.leds")
		}
		names = []string{req.LED}
	}
	if err := a.leds.Test(names); err != nil {
		return errMsg("leds.test_failed", err.Error())
	}
	time.AfterFunc(ledTestTime+100*time.Millisecond, a.kickControl) // show them as before straight after
	return nil
}

// setLEDs says which router light shows what; "" leaves a function unshown.
func (a *App) setLEDs(req struct{ Map map[string]string }) error {
	available := availableLEDs()
	m := map[string]string{}
	used := map[string]bool{}
	for _, f := range ledFunctions {
		name := req.Map[f]
		if name != "" && (!slices.Contains(available, name) || used[name]) {
			return errMsg("v.leds")
		}
		m[f], used[name] = name, name != ""
	}
	if err := a.store.Update(func(c *Config) error { c.LEDs = m; return nil }); err != nil {
		return err
	}
	a.events.Add(M("ev.leds"))
	a.kickControl()
	return nil
}
