package main

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// History keeps one sample a minute: a ring in memory for the chart, and
// day files on disk (one line per minute, "unix,id=value,...") for export.
type History struct {
	mu        sync.Mutex
	dir       string
	days      int
	ids       []string
	col       map[string]int
	ring      []row
	next      int
	full      bool
	cleaned   time.Time
	lastWrErr string
}

type row struct {
	t int64
	v []float32 // by column; NaN or past the end = no value
}

// openHistory keeps day files in dir; with dir "" history lives in memory only.
func openHistory(dir string, days, ramHours int) (*History, error) {
	h := &History{dir: dir, days: days, col: map[string]int{}, ring: make([]row, ramHours*60)}
	if dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		h.load(now().Add(-time.Duration(ramHours) * time.Hour))
	}
	return h, nil
}

func (h *History) file(t time.Time) string {
	return filepath.Join(h.dir, t.UTC().Format("2006-01-02")+".csv")
}

func (h *History) column(id string) int {
	i, ok := h.col[id]
	if !ok {
		i = len(h.ids)
		h.ids = append(h.ids, id)
		h.col[id] = i
	}
	return i
}

func (h *History) push(t int64, vals map[string]float64) {
	r := row{t: t, v: make([]float32, len(h.ids)+len(vals))[:0]}
	for id, v := range vals {
		i := h.column(id)
		for len(r.v) <= i {
			r.v = append(r.v, float32(math.NaN()))
		}
		r.v[i] = float32(v)
	}
	h.ring[h.next] = r
	if h.next = (h.next + 1) % len(h.ring); h.next == 0 {
		h.full = true
	}
}

// Record stores one sample; NaN marks a missing value.
func (h *History) Record(t time.Time, vals map[string]float64) {
	ids := make([]string, 0, len(vals))
	for id := range vals {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	line := strconv.AppendInt(nil, t.Unix(), 10)
	for _, id := range ids {
		if v := vals[id]; !math.IsNaN(v) {
			line = append(append(append(line, ','), id...), '=')
			line = strconv.AppendFloat(line, v, 'f', 2, 64)
		}
	}
	if len(line) == len(strconv.AppendInt(nil, t.Unix(), 10)) {
		return // nothing measured yet
	}
	line = append(line, '\n')

	h.mu.Lock()
	defer h.mu.Unlock()
	h.push(t.Unix(), vals)
	if h.dir == "" {
		return
	}
	f, err := os.OpenFile(h.file(t), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err == nil {
		_, err = f.Write(line)
		f.Close()
	}
	if msg := fmt.Sprint(err); err != nil && msg != h.lastWrErr {
		log.Printf("history: %v", err) // once per distinct error, not every minute
		h.lastWrErr = msg
	} else if err == nil {
		h.lastWrErr = ""
	}
	if t.Sub(h.cleaned) > time.Hour {
		h.cleaned = t
		h.cleanup(t)
	}
}

func (h *History) cleanup(t time.Time) {
	cut := h.file(t.AddDate(0, 0, -h.days))
	names, _ := filepath.Glob(filepath.Join(h.dir, "*.csv"))
	for _, n := range names {
		if n < cut {
			os.Remove(n)
		}
	}
}

// load refills the ring from disk after a restart.
func (h *History) load(since time.Time) {
	for d := since.UTC().Truncate(24 * time.Hour); !d.After(now()); d = d.Add(24 * time.Hour) {
		h.scan(h.file(d), since.Unix(), math.MaxInt64, func(t int64, vals map[string]float64) {
			h.push(t, vals)
		})
	}
}

func parseLine(line string) (int64, map[string]float64, bool) {
	ts, rest, _ := strings.Cut(line, ",")
	t, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return 0, nil, false
	}
	vals := map[string]float64{}
	for _, kv := range strings.Split(rest, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				vals[k] = f
			}
		}
	}
	return t, vals, true
}

func (h *History) scan(name string, from, to int64, fn func(int64, map[string]float64)) {
	f, err := os.Open(name)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if t, vals, ok := parseLine(sc.Text()); ok && t >= from && t <= to {
			fn(t, vals)
		}
	}
}

// each calls fn for every row in the ring since `since`, in time order. The
// ring is in insertion order, which differs when the clock was set back (the
// router has no battery clock and may sync its time after a boot).
func (h *History) each(since int64, fn func(row)) {
	n := h.next
	if h.full {
		n = len(h.ring)
	}
	idx := make([]int, 0, n)
	for i := 0; i < n; i++ {
		if h.ring[i].t >= since {
			idx = append(idx, i)
		}
	}
	sort.SliceStable(idx, func(a, b int) bool { return h.ring[idx[a]].t < h.ring[idx[b]].t })
	for _, i := range idx {
		fn(h.ring[i])
	}
}

// Column calls fn with the highest of the given series for each row since
// `since`; the controller is seeded with it after a restart.
func (h *History) Column(ids []string, since time.Time, fn func(t time.Time, max float64)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.each(since.Unix(), func(r row) {
		best := math.NaN()
		for _, id := range ids {
			i, ok := h.col[id]
			if !ok || i >= len(r.v) || math.IsNaN(float64(r.v[i])) {
				continue
			}
			if v := float64(r.v[i]); math.IsNaN(best) || v > best {
				best = v
			}
		}
		if !math.IsNaN(best) {
			fn(time.Unix(r.t, 0), best)
		}
	})
}

// Trend is how much a series changed over the last window, from a
// straight-line fit through the minute rows: the highest of the given ids,
// or their average. It needs three rows.
func (h *History) Trend(ids []string, average bool, window time.Duration) (float64, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var n, sx, sy, sxx, sxy float64
	since := now().Add(-window).Unix()
	h.each(since, func(r row) {
		v, k := 0.0, 0
		for _, id := range ids {
			i, ok := h.col[id]
			if !ok || i >= len(r.v) || math.IsNaN(float64(r.v[i])) {
				continue
			}
			x := float64(r.v[i])
			if average {
				v += x
			} else if k == 0 || x > v {
				v = x
			}
			k++
		}
		if k == 0 {
			return
		}
		if average {
			v /= float64(k)
		}
		x := float64(r.t - since) // seconds into the window: unix times squared lose precision
		n, sx, sy, sxx, sxy = n+1, sx+x, sy+v, sxx+x*x, sxy+x*v
	})
	den := n*sxx - sx*sx
	if n < 3 || den == 0 {
		return 0, false
	}
	return (n*sxy - sx*sy) / den * window.Seconds(), true
}

// WriteJSON writes {"ids":[...],"rows":[[t,v,...],...]} for the chart,
// averaging into at most maxPoints rows; missing values are null.
func (h *History) WriteJSON(w io.Writer, since time.Time, maxPoints int) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	h.each(since.Unix(), func(row) { n++ })
	per := (n + maxPoints - 1) / max(maxPoints, 1)
	bw := bufio.NewWriter(w)
	bw.WriteString(`{"ids":[`)
	for i, id := range h.ids {
		if i > 0 {
			bw.WriteByte(',')
		}
		bw.WriteString(strconv.Quote(id))
	}
	bw.WriteString(`],"rows":[`)
	sum := make([]float64, len(h.ids))
	cnt := make([]int, len(h.ids))
	var t0 int64
	k, rows := 0, 0
	flush := func() {
		if rows > 0 {
			bw.WriteByte(',')
		}
		rows++
		bw.WriteByte('[')
		bw.Write(strconv.AppendInt(nil, t0, 10))
		for i := range sum {
			bw.WriteByte(',')
			if cnt[i] == 0 {
				bw.WriteString("null")
			} else {
				bw.Write(strconv.AppendFloat(nil, sum[i]/float64(cnt[i]), 'f', 2, 64))
			}
			sum[i], cnt[i] = 0, 0
		}
		bw.WriteByte(']')
	}
	h.each(since.Unix(), func(r row) {
		if k == 0 {
			t0 = r.t
		}
		for i, v := range r.v {
			if !math.IsNaN(float64(v)) {
				sum[i] += float64(v)
				cnt[i]++
			}
		}
		if k++; k == per {
			flush()
			k = 0
		}
	})
	if k > 0 {
		flush()
	}
	bw.WriteString("]}")
	return bw.Flush()
}

// Export streams the stored lines between from and to (unix seconds) as CSV.
func (h *History) Export(w io.Writer, from, to int64) error {
	bw := bufio.NewWriter(w)
	bw.WriteString("# unix_time,id=value,... one line per minute; pump:* are 1/0\n")
	if h.dir == "" { // in memory only: export what the ring holds
		h.mu.Lock()
		defer h.mu.Unlock()
		h.each(from, func(r row) {
			if r.t > to {
				return
			}
			bw.Write(strconv.AppendInt(nil, r.t, 10))
			for i, v := range r.v {
				if !math.IsNaN(float64(v)) {
					fmt.Fprintf(bw, ",%s=%.2f", h.ids[i], v)
				}
			}
			bw.WriteByte('\n')
		})
		return bw.Flush()
	}
	for d := time.Unix(from, 0).UTC().Truncate(24 * time.Hour); d.Unix() <= to; d = d.Add(24 * time.Hour) {
		f, err := os.Open(h.file(d))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			ts, _, _ := strings.Cut(sc.Text(), ",")
			if t, err := strconv.ParseInt(ts, 10, 64); err == nil && t >= from && t <= to {
				bw.WriteString(sc.Text())
				bw.WriteByte('\n')
			}
		}
		f.Close()
	}
	return bw.Flush()
}

// Lines returns up to limit stored lines ("unix,id=value,...") newer than
// after, oldest first, and the time of the last one: what the cloud upload
// has not sent yet. Days already cleaned up are skipped.
func (h *History) Lines(after int64, limit int) ([]string, int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	last := after
	if h.dir == "" {
		h.each(after+1, func(r row) {
			if len(out) >= limit {
				return
			}
			b := strconv.AppendInt(nil, r.t, 10)
			for i, v := range r.v {
				if !math.IsNaN(float64(v)) {
					b = fmt.Appendf(b, ",%s=%.2f", h.ids[i], v)
				}
			}
			out, last = append(out, string(b)), r.t
		})
		return out, last
	}
	from := max(after, now().AddDate(0, 0, -h.days-1).Unix())
	for d := time.Unix(from, 0).UTC().Truncate(24 * time.Hour); !d.After(now()) && len(out) < limit; d = d.Add(24 * time.Hour) {
		f, err := os.Open(h.file(d))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() && len(out) < limit {
			ts, _, _ := strings.Cut(sc.Text(), ",")
			if t, err := strconv.ParseInt(ts, 10, 64); err == nil && t > after {
				out = append(out, sc.Text())
				last = max(last, t)
			}
		}
		f.Close()
	}
	return out, last
}

// EventLog keeps recent events in memory and appends them to a small file.
type EventLog struct {
	mu   sync.Mutex
	ring []Event
	path string
}

type Event struct {
	T   int64
	Msg Msg
}

const maxEvents = 200

func openEvents(path string) *EventLog {
	l := &EventLog{path: path}
	if f, err := os.Open(path); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			ts, msg, ok := strings.Cut(sc.Text(), " ")
			if t, err := time.Parse(time.RFC3339, ts); err == nil && ok {
				l.keep(Event{t.Unix(), Msg{Key: msg}}) // shown as written, in English
			}
		}
		f.Close()
	}
	return l
}

func (l *EventLog) keep(e Event) {
	if len(l.ring) == maxEvents {
		l.ring = append(l.ring[:0], l.ring[1:]...)
	}
	l.ring = append(l.ring, e)
}

func (l *EventLog) Add(m Msg) {
	e := Event{now().Unix(), m}
	log.Print(m)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.keep(e)
	if l.path == "" {
		return
	}
	if st, err := os.Stat(l.path); err == nil && st.Size() > 256<<10 {
		os.Rename(l.path, l.path+".1")
	}
	if f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644); err == nil {
		fmt.Fprintf(f, "%s %s\n", time.Unix(e.T, 0).UTC().Format(time.RFC3339), m)
		f.Close()
	}
}

// Since returns the events at or after t (unix seconds), oldest first.
func (l *EventLog) Since(t int64) []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Event
	for _, e := range l.ring {
		if e.T >= t {
			out = append(out, e)
		}
	}
	return out
}

// Recent returns up to n events, newest first.
func (l *EventLog) Recent(n int) []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Event, 0, n)
	for i := len(l.ring) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, l.ring[i])
	}
	return out
}
