package main

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"heating/internal/firestore"
)

// Remote access through Firebase. The controller signs in as itself and,
// every few seconds, reads its house document for commands from the remote
// page. It runs them through its own web handlers, so they pass the same
// checks as a change made on the local page, and it uploads its state, its
// minute history and its events. It only ever calls out, and the control
// loop never waits for it: without internet the house runs exactly as before.
//
// Firestore layout (access rules in cloud/firestore.rules):
//
//	houses/{house}        device, owners             who may read and write it
//	                      commands.{id}              {path, body, by, at}, from the remote page
//	                      results.{id}               {ok, error, at}, once the command ran here
//	                      watch_until, lang          set by an open remote page
//	                      live, live_lang, live_at   the state, as /api/state gives it
//	houses/{house}/days/{YYYY-MM-DD}   rows: minute lines as in the history files (UTC days)
//	houses/{house}/logs/{YYYY-MM-DD}   events: {"t","en","lt","uk"} as JSON text
const (
	cloudPoll    = 5 * time.Second
	watchedPoll  = 2 * time.Second // while a remote page is open: its changes land sooner
	liveWatched  = 5 * time.Second // how often the state goes up while a remote page is open
	liveIdle     = 5 * time.Minute // ... and while none is
	historyEvery = 5 * time.Minute
	historyBatch = 500 // lines per upload; catching up after an outage takes several
	resultKeep   = 10 * time.Minute
	commandLife  = 15 * time.Minute // older commands are refused: the house may have changed since
)

// remotePaths are what the remote page may change. Pairing, forgetting a
// plug and finding a sensor by touch need someone at the hardware, and who
// may use the remote page is decided at home, so those stay local.
var remotePaths = []string{"/api/mode", "/api/settings", "/api/sensor", "/api/plug", "/api/schedule", "/api/hold", "/api/rescan", "/api/location", "/api/leds", "/api/leds/test"}

// The Firebase project the remote page runs in, from cloud/project.json,
// which the page's build uses too. Each installation sets up its own project
// and makes that file from cloud/project.example.json (see "Remote access"
// in the README); it is not in the repository, and a build without it has
// no remote access. The values are public; access is decided by
// cloud/firestore.rules.
//
//go:embed cloud/project*.json
var projectFiles embed.FS

var cloudProject, cloudAPIKey = func() (string, string) {
	b, err := projectFiles.ReadFile("cloud/project.json")
	if err != nil {
		return "", ""
	}
	var p struct{ ProjectID, APIKey string }
	if err := json.Unmarshal(b, &p); err != nil {
		panic("cloud/project.json: " + err.Error())
	}
	return p.ProjectID, p.APIKey
}()

var newFirestore = firestore.New // tests point it at a fake

// testVersion is the browser build (wasm.go): a simulator anyone can open,
// which must not create houses in the real project.
var testVersion = false

type Cloud struct {
	a          *App
	fs         *firestore.Client
	house      string // document path
	cursorPath string
	stop       chan struct{}
	stopOnce   sync.Once
	firstOK    chan struct{} // closed after the first good round: the house exists
	firstOnce  sync.Once
	histMu     sync.Mutex // held while history goes up, so forget waits for it

	mu       sync.Mutex
	status   Msg
	ok       bool
	lastSync time.Time
	histErr  string

	// The rest belongs to the sync goroutine.
	reported   int                       // 0 nothing yet, 1 connected, 2 failing: log changes, not retries
	done       map[string]bool           // commands run, until they are gone from the document
	results    map[string]time.Time      // results written, removed after resultKeep
	unsent     map[string]map[string]any // results not written yet
	watchUntil time.Time
	lang       string
	liveAt     time.Time
	liveLang   string
	cursor     struct { // the history goroutine's
		Metrics    int64 `json:"metrics"`     // the last minute row uploaded (unix seconds)
		Events     int64 `json:"events"`      // the time of the last event uploaded
		EventsSame int   `json:"events_same"` // how many events at that second went up
	}
}

func newCloud(a *App, conf CloudConf, dataDir string) *Cloud {
	c := &Cloud{a: a, fs: newFirestore(conf.Project, conf.APIKey, conf.Email, conf.Password),
		house: "houses/" + conf.House, status: M("cloud.connecting"), lang: "en", stop: make(chan struct{}), firstOK: make(chan struct{}),
		done: map[string]bool{}, results: map[string]time.Time{}, unsent: map[string]map[string]any{}}
	c.cursor.Metrics = now().AddDate(0, 0, -a.store.Get().HistoryDays).Unix() // first time: all history kept
	if dataDir != "" {
		c.cursorPath = filepath.Join(dataDir, "cloud-cursor.json")
		if b, err := os.ReadFile(c.cursorPath); err == nil {
			json.Unmarshal(b, &c.cursor)
		}
	}
	return c
}

func (c *Cloud) run() {
	go c.historyLoop()
	backoff := cloudPoll
	for {
		err := c.cycle()
		if err == nil {
			c.firstOnce.Do(func() { close(c.firstOK) })
		}
		c.mu.Lock()
		c.ok = err == nil
		if err == nil {
			c.status, c.lastSync = M("cloud.ok"), time.Now()
		} else {
			c.status = asMsg(err)
			if c.status.Key == "error" {
				c.status = M("cloud.error", err.Error())
			}
			var unknownCA x509.UnknownAuthorityError
			var noRoots x509.SystemRootsError
			if errors.As(err, &unknownCA) || errors.As(err, &noRoots) {
				c.status = M("cloud.no_certs") // OpenWrt without the ca-bundle package
			}
		}
		st := c.status
		c.mu.Unlock()
		switch {
		case err == nil && c.reported != 1:
			c.reported = 1
			c.a.events.Add(M("ev.cloud_ok"))
		case err != nil && c.reported != 2:
			c.reported = 2
			c.a.events.Add(M("ev.cloud_lost", st))
		}
		wait := cloudPoll
		if c.watched() {
			wait = watchedPoll
		}
		if err != nil {
			wait, backoff = backoff, min(backoff*2, 5*time.Minute)
		} else {
			backoff = cloudPoll
		}
		select {
		case <-time.After(wait): // real time, also in a simulation
		case <-c.stop:
			return
		}
	}
}

func (c *Cloud) watched() bool { return time.Now().Before(c.watchUntil) }

// historyLoop uploads minute rows and events on its own, so that catching
// up after an outage never holds up a change from the remote page.
func (c *Cloud) historyLoop() {
	select {
	case <-c.firstOK:
	case <-c.stop:
		return
	}
	for {
		c.histMu.Lock()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		more, err := c.uploadHistory(ctx)
		cancel()
		c.histMu.Unlock()
		c.mu.Lock()
		c.histErr = ""
		if err != nil {
			c.histErr = err.Error()
		}
		c.mu.Unlock()
		wait := historyEvery
		switch {
		case err != nil:
			wait = time.Minute
		case more:
			wait = time.Second
		}
		select {
		case <-time.After(wait):
		case <-c.stop:
			return
		}
	}
}

// Connected reports whether the last round with Firebase went well.
func (c *Cloud) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ok
}

// Stop ends the sync after the round in progress.
func (c *Cloud) Stop() { c.stopOnce.Do(func() { close(c.stop) }) }

// cycle is one round: read the house document, run new commands, upload.
func (c *Cloud) cycle() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	uid, err := c.fs.Ready(ctx)
	if err != nil {
		return err
	}
	owners := c.a.store.Get().Cloud.Owners
	doc, err := c.fs.Get(ctx, c.house, "device", "owners", "commands", "watch_until", "lang")
	if firestore.IsNotFound(err) { // deleted in the console, say: make it again
		no := false
		doc, err = map[string]any{"device": uid, "owners": anySlice(owners)}, c.fs.Patch(ctx, c.house,
			map[string]any{"device": uid, "owners": owners, "created": time.Now()}, nil, &no)
	}
	if err != nil {
		return err
	}
	if dev, _ := doc["device"].(string); dev != uid {
		return errMsg("cloud.foreign")
	}
	if !slices.Equal(strSlice(doc["owners"]), owners) {
		if err := c.fs.Patch(ctx, c.house, map[string]any{"owners": owners}, []string{"owners"}, nil); err != nil {
			return err
		}
	}
	c.watchUntil, _ = doc["watch_until"].(time.Time)
	if l, _ := doc["lang"].(string); l != "" {
		c.lang = pickLang(l)
	}
	cmds, _ := doc["commands"].(map[string]any)
	if err := c.runCommands(ctx, cmds); err != nil { // sends the state along with any results
		return err
	}
	if c.lang != c.liveLang || c.watched() && time.Since(c.liveAt) >= liveWatched || time.Since(c.liveAt) >= liveIdle {
		return c.uploadLive(ctx)
	}
	return nil
}

// runCommands runs the commands not run yet, oldest first, and replaces them
// in the document with their results. The state goes up in the same write,
// so a page that sees a result also sees what it changed.
func (c *Cloud) runCommands(ctx context.Context, cmds map[string]any) error {
	for id := range c.done {
		if _, ok := cmds[id]; !ok {
			delete(c.done, id)
		}
	}
	type command struct {
		id, path, body, by string
		at                 time.Time
	}
	var todo []command
	for id, v := range cmds {
		m, _ := v.(map[string]any)
		if c.done[id] || m == nil {
			continue
		}
		x := command{id: id}
		x.path, _ = m["path"].(string)
		x.body, _ = m["body"].(string)
		x.by, _ = m["by"].(string)
		x.at, _ = m["at"].(time.Time)
		todo = append(todo, x)
	}
	sort.Slice(todo, func(i, j int) bool { return todo[i].at.Before(todo[j].at) })
	var mask []string
	for _, x := range todo {
		msg := M("cloud.expired").In(c.lang)
		if x.at.IsZero() || time.Since(x.at) < commandLife {
			msg = c.execute(x.path, x.body, x.by)
		}
		c.done[x.id] = true
		c.unsent[x.id] = map[string]any{"ok": msg == "", "error": msg, "at": time.Now()}
		mask = append(mask, firestore.FieldPath("commands", x.id))
	}
	for id := range c.unsent {
		mask = append(mask, firestore.FieldPath("results", id))
	}
	for id, at := range c.results {
		if time.Since(at) > resultKeep {
			mask = append(mask, firestore.FieldPath("results", id)) // in the mask, not in the fields: deleted
		}
	}
	if len(mask) == 0 {
		return nil
	}
	results := map[string]any{}
	for id, r := range c.unsent {
		results[id] = r
	}
	fields := map[string]any{"results": results}
	if len(todo) > 0 {
		time.Sleep(300 * time.Millisecond) // the control loop decides again after a change: let it
		fields["live"], fields["live_lang"], fields["live_at"] = c.state(), c.lang, time.Now()
		mask = append(mask, "live", "live_lang", "live_at")
	}
	if err := c.fs.Patch(ctx, c.house, fields, mask, nil); err != nil {
		return err
	}
	if len(todo) > 0 {
		c.liveAt, c.liveLang = time.Now(), c.lang
	}
	for id := range c.unsent {
		c.results[id] = time.Now()
	}
	for id, at := range c.results {
		if time.Since(at) > resultKeep {
			delete(c.results, id)
		}
	}
	clear(c.unsent)
	return nil
}

// execute runs one command through the web handlers and returns its error
// message, or "" if it worked.
func (c *Cloud) execute(path, body, by string) string {
	if !slices.Contains(remotePaths, path) && !(path == "/api/sim" && c.a.sim != nil) {
		return M("cloud.local_only").In(c.lang)
	}
	c.a.events.Add(M("ev.remote", by, strings.TrimPrefix(path, "/api/")))
	req, err := http.NewRequest("POST", path+"?lang="+c.lang, strings.NewReader(body))
	if err != nil {
		return err.Error()
	}
	req.Header.Set("Content-Type", "application/json")
	if pw := c.a.store.Get().Password; pw != "" {
		req.SetBasicAuth("remote", pw)
	}
	w := newMemResponse()
	c.a.handler.ServeHTTP(w, req)
	if w.status >= 300 {
		return strings.TrimSpace(w.body.String())
	}
	return ""
}

// state is what /api/state answers, in the remote page's language.
func (c *Cloud) state() string {
	req, _ := http.NewRequest("GET", "/api/state?lang="+c.lang, nil)
	w := newMemResponse()
	c.a.handler.ServeHTTP(w, req)
	return w.body.String()
}

func (c *Cloud) uploadLive(ctx context.Context) error {
	err := c.fs.Patch(ctx, c.house, map[string]any{"live": c.state(), "live_lang": c.lang, "live_at": time.Now()},
		[]string{"live", "live_lang", "live_at"}, nil)
	if err == nil {
		c.liveAt, c.liveLang = time.Now(), c.lang
	}
	return err
}

// uploadHistory sends the minute rows and events not sent yet, and reports
// whether more rows are waiting.
func (c *Cloud) uploadHistory(ctx context.Context) (bool, error) {
	lines, last := c.a.hist.Lines(c.cursor.Metrics, historyBatch)
	rows := map[string][]any{}
	for _, l := range lines {
		ts, _, _ := strings.Cut(l, ",")
		t, _ := strconv.ParseInt(ts, 10, 64)
		day := time.Unix(t, 0).UTC().Format("2006-01-02")
		rows[day] = append(rows[day], l)
	}
	for _, day := range sortedKeys(rows) {
		if err := c.fs.Append(ctx, c.house+"/days/"+day, "rows", rows[day], map[string]any{"day": day}); err != nil {
			return false, err
		}
	}
	c.cursor.Metrics = last

	var fresh []Event
	skip := c.cursor.EventsSame
	for _, e := range c.a.events.Since(c.cursor.Events) {
		if e.T == c.cursor.Events && skip > 0 {
			skip--
			continue
		}
		fresh = append(fresh, e)
	}
	logs := map[string][]any{}
	for _, e := range fresh {
		b, _ := json.Marshal(map[string]any{"t": e.T, "en": e.Msg.In("en"), "lt": e.Msg.In("lt"), "uk": e.Msg.In("uk")})
		day := time.Unix(e.T, 0).UTC().Format("2006-01-02")
		logs[day] = append(logs[day], string(b))
	}
	for _, day := range sortedKeys(logs) {
		if err := c.fs.Append(ctx, c.house+"/logs/"+day, "events", logs[day], map[string]any{"day": day}); err != nil {
			return false, err
		}
	}
	if n := len(fresh); n > 0 {
		lastT, same := fresh[n-1].T, 0
		for _, e := range c.a.events.Since(lastT) {
			if e.T == lastT {
				same++
			}
		}
		c.cursor.Events, c.cursor.EventsSame = lastT, same
	}
	c.saveCursor()
	return len(lines) == historyBatch, nil
}

// forget removes the upload cursor, after the round in progress has ended.
func (c *Cloud) forget() {
	if c.cursorPath == "" {
		return
	}
	c.histMu.Lock()
	defer c.histMu.Unlock()
	os.Remove(c.cursorPath)
}

func (c *Cloud) saveCursor() {
	if c.cursorPath == "" {
		return
	}
	b, _ := json.Marshal(c.cursor)
	if os.WriteFile(c.cursorPath+".tmp", b, 0o644) == nil {
		os.Rename(c.cursorPath+".tmp", c.cursorPath)
	}
}

// TimeOK reports whether our clock agrees with Google's, from the last
// answer: a stand-in for NTP, so the schedule runs once the router is online.
func (c *Cloud) TimeOK() bool {
	s, ok := c.fs.Skew()
	return ok && s < 2*time.Minute && s > -2*time.Minute
}

type cloudView struct {
	Project  string   `json:"project"`
	OK       bool     `json:"ok"`
	Status   string   `json:"status"`
	LastSync int64    `json:"last_sync"` // unix seconds, 0: never
	Owners   []string `json:"owners"`
}

func (c *Cloud) view(lang string, conf CloudConf) *cloudView {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := &cloudView{Project: conf.Project, OK: c.ok, Status: c.status.In(lang), Owners: conf.Owners}
	if c.histErr != "" {
		v.Status += " · " + M("cloud.history_err", c.histErr).In(lang)
	}
	if !c.lastSync.IsZero() {
		v.LastSync = c.lastSync.Unix()
	}
	return v
}

// parseOwners checks and tidies a list of e-mail addresses.
func parseOwners(in []string) ([]string, error) {
	var out []string
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || slices.Contains(out, s) {
			continue
		}
		user, domain, ok := strings.Cut(s, "@")
		if !ok || user == "" || !strings.Contains(domain, ".") || strings.ContainsAny(s, " ,;<>\"") {
			return nil, errMsg("v.owner", s)
		}
		out = append(out, s)
	}
	if len(out) > 10 {
		return nil, errMsg("v.owners")
	}
	return out, nil
}

// joinCloud connects a controller to a Firebase project: it creates the
// controller's own account and its house document, and returns what the
// configuration needs to keep. Done once, from the page or with -cloud-join.
func joinCloud(ctx context.Context, project, apiKey string, owners []string) (CloudConf, error) {
	house := randomText(16, hex.EncodeToString)
	conf := CloudConf{Project: project, APIKey: apiKey, House: house, Owners: owners,
		Email:    "house-" + house[:16] + "@" + project + ".firebaseapp.com",
		Password: randomText(24, base64.RawURLEncoding.EncodeToString)}
	fs := newFirestore(project, apiKey, conf.Email, conf.Password)
	if err := fs.SignUp(ctx); err != nil {
		return conf, fmt.Errorf("creating the controller's account: %w", err)
	}
	uid, err := fs.Ready(ctx)
	no := false
	if err == nil {
		err = fs.Patch(ctx, "houses/"+house, map[string]any{"device": uid, "owners": owners, "created": time.Now()}, nil, &no)
	}
	if err != nil {
		return conf, fmt.Errorf("creating the house: %w", err)
	}
	return conf, nil
}

// cloudJoin is -cloud-join: joinCloud for a configuration file.
func cloudJoin(configPath, project, apiKey, owners string) int {
	store, err := loadConfig(configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if c := store.Get().Cloud; c.House != "" {
		fmt.Fprintf(os.Stderr, "%s is already joined: house %s in project %s\n", configPath, c.House, c.Project)
		return 1
	}
	if project == "" || apiKey == "" {
		fmt.Fprintln(os.Stderr, "need -project and -api-key, or a cloud/project.json when building (see Remote access in the README)")
		return 2
	}
	list, err := parseOwners(strings.Split(owners, ","))
	if err != nil || len(list) == 0 {
		fmt.Fprintln(os.Stderr, "need -owners: e-mail addresses, comma separated", err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conf, err := joinCloud(ctx, project, apiKey, list)
	if err == nil {
		err = store.Update(func(c *Config) error { c.Cloud = conf; return nil })
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("Joined project %s as house %s.\nRemote page: https://%s.web.app\nAllowed in: %s\n",
		project, conf.House, project, strings.Join(list, ", "))
	return 0
}

func randomText(n int, enc func([]byte) string) string {
	b := make([]byte, n)
	rand.Read(b)
	return enc(b)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func strSlice(v any) []string {
	a, _ := v.([]any)
	out := []string{}
	for _, x := range a {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func anySlice(s []string) []any {
	out := make([]any, len(s))
	for i, x := range s {
		out[i] = x
	}
	return out
}
