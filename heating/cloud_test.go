package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeFirebase answers the few Auth and Firestore REST calls the controller
// makes, keeping documents in Firestore's own JSON value encoding.
type fakeFirebase struct {
	mu    sync.Mutex
	users map[string]string         // email -> password
	docs  map[string]map[string]any // path -> fields
}

func (f *fakeFirebase) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	fail := func(code int, status string) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": code, "status": status, "message": status}})
	}
	const docs = "/v1/projects/p/databases/(default)/documents"
	switch p := r.URL.Path; {
	case strings.HasPrefix(p, "/v1/accounts:"):
		email, _ := body["email"].(string)
		pw, _ := body["password"].(string)
		if strings.HasSuffix(p, "signUp") {
			f.users[email] = pw
		} else if f.users[email] != pw {
			fail(400, "INVALID_LOGIN_CREDENTIALS")
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"localId": "uid-" + email, "idToken": "tok", "refreshToken": "ref", "expiresIn": "3600"})
	case p == docs+":commit":
		for _, wr := range body["writes"].([]any) {
			wr := wr.(map[string]any)
			upd := wr["update"].(map[string]any)
			path := strings.TrimPrefix(upd["name"].(string), "projects/p/databases/(default)/documents/")
			doc := f.docs[path]
			if doc == nil {
				doc = map[string]any{}
				f.docs[path] = doc
			}
			for k, v := range upd["fields"].(map[string]any) {
				doc[k] = v
			}
			for _, tr := range wr["updateTransforms"].([]any) {
				tr := tr.(map[string]any)
				field := tr["fieldPath"].(string)
				arr, _ := doc[field].(map[string]any)
				var have []any
				if arr != nil {
					have, _ = arr["arrayValue"].(map[string]any)["values"].([]any)
				}
				for _, v := range tr["appendMissingElements"].(map[string]any)["values"].([]any) {
					dup := false
					for _, h := range have {
						dup = dup || reflect.DeepEqual(h, v)
					}
					if !dup {
						have = append(have, v)
					}
				}
				doc[field] = map[string]any{"arrayValue": map[string]any{"values": have}}
			}
		}
		w.Write([]byte("{}"))
	case strings.HasPrefix(p, docs+"/"):
		path := strings.TrimPrefix(p, docs+"/")
		doc, exists := f.docs[path]
		q := r.URL.Query()
		if r.Method == "GET" {
			if !exists {
				fail(404, "NOT_FOUND")
				return
			}
			out := map[string]any{}
			for _, m := range q["mask.fieldPaths"] {
				if v, ok := doc[m]; ok {
					out[m] = v
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"fields": out})
			return
		}
		if e := q.Get("currentDocument.exists"); e != "" && (e == "true") != exists {
			fail(409, "FAILED_PRECONDITION")
			return
		}
		fields, _ := body["fields"].(map[string]any)
		if q["updateMask.fieldPaths"] == nil {
			f.docs[path] = fields
			w.Write([]byte("{}"))
			return
		}
		if doc == nil {
			doc = map[string]any{}
			f.docs[path] = doc
		}
		for _, m := range q["updateMask.fieldPaths"] {
			setPath(doc, fields, strings.Split(m, "."))
		}
		w.Write([]byte("{}"))
	default:
		fail(404, "NOT_FOUND")
	}
}

// setPath copies the value at path from src into dst, or deletes it from dst
// when src has none: what an update mask does.
func setPath(dst, src map[string]any, path []string) {
	if len(path) == 1 {
		if v, ok := src[path[0]]; ok {
			dst[path[0]] = v
		} else {
			delete(dst, path[0])
		}
		return
	}
	inner := func(m map[string]any, create bool) map[string]any {
		v, _ := m[path[0]].(map[string]any)
		if v == nil {
			if !create {
				return map[string]any{}
			}
			v = map[string]any{"mapValue": map[string]any{"fields": map[string]any{}}}
			m[path[0]] = v
		}
		return v["mapValue"].(map[string]any)["fields"].(map[string]any)
	}
	setPath(inner(dst, true), inner(src, false), path[1:])
}

func (f *fakeFirebase) field(path, name string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, _ := f.docs[path][name].(map[string]any)
	return v
}

func (f *fakeFirebase) putCommand(id, path, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	doc := f.docs["houses/h1"]
	cmds, _ := doc["commands"].(map[string]any)
	if cmds == nil {
		cmds = map[string]any{"mapValue": map[string]any{"fields": map[string]any{}}}
		doc["commands"] = cmds
	}
	cmds["mapValue"].(map[string]any)["fields"].(map[string]any)[id] = map[string]any{"mapValue": map[string]any{"fields": map[string]any{
		"path": map[string]any{"stringValue": path}, "body": map[string]any{"stringValue": body},
		"by": map[string]any{"stringValue": "owner@example.com"}, "at": map[string]any{"timestampValue": time.Now().UTC().Format(time.RFC3339Nano)},
	}}}
}

func (f *fakeFirebase) result(id string) (ok bool, msg string, found bool) {
	res := f.field("houses/h1", "results")
	if res == nil {
		return false, "", false
	}
	r, found := res["mapValue"].(map[string]any)["fields"].(map[string]any)[id].(map[string]any)
	if !found {
		return false, "", false
	}
	fields := r["mapValue"].(map[string]any)["fields"].(map[string]any)
	ok, _ = fields["ok"].(map[string]any)["booleanValue"].(bool)
	msg, _ = fields["error"].(map[string]any)["stringValue"].(string)
	return ok, msg, true
}

func TestCloudSync(t *testing.T) {
	fake := &fakeFirebase{users: map[string]string{}, docs: map[string]map[string]any{}}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	a, err := newApp("", "", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	a.store.Update(func(c *Config) error { c.Cloud.House, c.Cloud.Owners = "h1", []string{"owner@example.com"}; return nil })
	a.hist.Record(time.Now().Add(-2*time.Minute), map[string]float64{"28AA": 61.5})
	a.hist.Record(time.Now().Add(-time.Minute), map[string]float64{"28AA": 62})
	conf := CloudConf{Project: "p", APIKey: "k", House: "h1", Email: "dev@x.y", Password: "pw"}
	c := newCloud(a, conf, "")
	c.fs.AuthURL, c.fs.TokenURL, c.fs.BaseURL = srv.URL+"/v1/accounts:", srv.URL+"/v1/token", srv.URL+"/v1/"
	fake.users["dev@x.y"] = "pw"

	if err := c.cycle(); err != nil {
		t.Fatalf("first round: %v", err)
	}
	if dev := fake.field("houses/h1", "device"); dev["stringValue"] != "uid-dev@x.y" {
		t.Fatalf("the house document was not created for this controller: %v", dev)
	}
	if live := fake.field("houses/h1", "live"); !strings.Contains(live["stringValue"].(string), `"house_target"`) {
		t.Fatalf("no state uploaded: %v", live)
	}
	day := time.Now().UTC().Format("2006-01-02")
	if rows := fake.field("houses/h1/days/"+day, "rows"); len(rows["arrayValue"].(map[string]any)["values"].([]any)) < 2 {
		t.Fatalf("minute rows not uploaded: %v", rows)
	}
	if evs := fake.field("houses/h1/logs/"+day, "events"); !strings.Contains(evs["arrayValue"].(map[string]any)["values"].([]any)[0].(map[string]any)["stringValue"].(string), `"lt"`) {
		t.Fatalf("events not uploaded in all languages: %v", evs)
	}

	set := a.store.Get().Control
	set.RoomTarget = 19.5
	good, _ := json.Marshal(set)
	set.RoomTarget = 99
	bad, _ := json.Marshal(set)
	fake.putCommand("c1", "/api/settings", string(good))
	fake.putCommand("c2", "/api/pair", `{"seconds":120}`)
	fake.putCommand("c3", "/api/settings", string(bad))
	fake.putCommand("c4", "/api/mode", `{"pump":"main","mode":"on"}`)
	fake.mu.Lock() // sent while the controller was offline, 20 minutes ago
	fake.docs["houses/h1"]["commands"].(map[string]any)["mapValue"].(map[string]any)["fields"].(map[string]any)["c4"].(map[string]any)["mapValue"].(map[string]any)["fields"].(map[string]any)["at"] =
		map[string]any{"timestampValue": time.Now().Add(-20 * time.Minute).UTC().Format(time.RFC3339Nano)}
	fake.mu.Unlock()
	if err := c.cycle(); err != nil {
		t.Fatalf("round with commands: %v", err)
	}
	if got := a.store.Get().Control.RoomTarget; got != 19.5 {
		t.Fatalf("remote settings change not applied: room target %v", got)
	}
	if ok, msg, found := fake.result("c1"); !found || !ok {
		t.Fatalf("c1: ok=%v %q found=%v", ok, msg, found)
	}
	if ok, msg, _ := fake.result("c2"); ok || !strings.Contains(msg, "page at home") {
		t.Fatalf("pairing must stay local: ok=%v %q", ok, msg)
	}
	if ok, msg, _ := fake.result("c3"); ok || !strings.Contains(msg, "5 to 30") {
		t.Fatalf("a bad value must be refused with the local page's message: ok=%v %q", ok, msg)
	}
	if ok, msg, _ := fake.result("c4"); ok || !strings.Contains(msg, "15 minutes") || a.store.Get().Modes[pumpMain] == modeOn {
		t.Fatalf("a stale command must be refused, not run: ok=%v %q mode %s", ok, msg, a.store.Get().Modes[pumpMain])
	}
	if cmds := fake.field("houses/h1", "commands"); len(cmds["mapValue"].(map[string]any)["fields"].(map[string]any)) != 0 {
		t.Fatalf("commands left behind: %v", cmds)
	}

	fake.mu.Lock()
	fake.docs["houses/h1"]["device"] = map[string]any{"stringValue": "someone-else"}
	fake.mu.Unlock()
	if err := c.cycle(); asMsg(err).Key != "cloud.foreign" {
		t.Fatalf("a house claimed by another controller: got %v", err)
	}
}
