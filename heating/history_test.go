package main

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestHistoryRingDiskAndOrder(t *testing.T) {
	dir := t.TempDir()
	h, err := openHistory(dir, 14, 1)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC().Truncate(time.Minute).Add(-30 * time.Minute)
	// Ten minutes, then the clock is set back five minutes and runs on.
	for i := 0; i < 10; i++ {
		h.Record(base.Add(time.Duration(i)*time.Minute), map[string]float64{"A": float64(i), "B": math.NaN()})
	}
	for i := 0; i < 3; i++ {
		h.Record(base.Add(time.Duration(5+i)*time.Minute+30*time.Second), map[string]float64{"A": 100})
	}
	h.Record(base.Add(20*time.Minute), map[string]float64{"B": math.NaN()}) // nothing measured: not stored

	var buf bytes.Buffer
	if err := h.WriteJSON(&buf, base.Add(-time.Hour), 720); err != nil {
		t.Fatal(err)
	}
	var out struct {
		IDs  []string     `json:"ids"`
		Rows [][]*float64 `json:"rows"`
	}
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("%v: %s", err, buf.String())
	}
	if len(out.Rows) != 13 {
		t.Fatalf("%d rows, want 13", len(out.Rows))
	}
	for i := 1; i < len(out.Rows); i++ {
		if *out.Rows[i][0] < *out.Rows[i-1][0] {
			t.Fatalf("rows out of time order at %d", i)
		}
	}
	b := 1 + slices.Index(out.IDs, "B") // columns follow the order ids were first seen in, which varies
	if b == 0 || out.Rows[0][b] != nil {
		t.Fatalf("a NaN value should come out as null: ids %v, first row %v", out.IDs, out.Rows[0])
	}

	buf.Reset()
	h.WriteJSON(&buf, base.Add(-time.Hour), 4) // averaged into at most 4 rows
	json.Unmarshal(buf.Bytes(), &out)
	if len(out.Rows) > 4 {
		t.Fatalf("%d rows, want at most 4", len(out.Rows))
	}

	buf.Reset()
	h.Export(&buf, base.Unix(), base.Add(time.Hour).Unix())
	if n := strings.Count(buf.String(), "\n"); n != 14 { // header + 13 lines
		t.Fatalf("export has %d lines:\n%s", n, buf.String())
	}

	// A restart reloads the ring from disk.
	h2, _ := openHistory(dir, 14, 1)
	var got []float64
	h2.Column([]string{"A"}, base.Add(-time.Hour), func(_ time.Time, v float64) { got = append(got, v) })
	if len(got) != 13 || got[len(got)-1] != 9 {
		t.Fatalf("reloaded %v", got)
	}
}

func TestTrend(t *testing.T) {
	h, err := openHistory("", 14, 1)
	if err != nil {
		t.Fatal(err)
	}
	base := now().Add(-12 * time.Minute)
	for i := 0; i <= 12; i++ { // A warms 0.5 °C a minute, B cools 0.1, C wobbles around 20
		h.Record(base.Add(time.Duration(i)*time.Minute), map[string]float64{
			"A": 40 + 0.5*float64(i), "B": 21 - 0.1*float64(i), "C": 20 + 0.05*float64(i%2)})
	}
	for _, tc := range []struct {
		ids  []string
		avg  bool
		want float64
	}{
		{[]string{"A"}, false, 5},      // +0.5 a minute over 10 minutes
		{[]string{"B"}, false, -1},     // -0.1 a minute
		{[]string{"A", "B"}, false, 5}, // the highest: A
		{[]string{"A", "B"}, true, 2},  // the average: (0.5-0.1)/2 a minute
	} {
		if d, ok := h.Trend(tc.ids, tc.avg, 10*time.Minute); !ok || math.Abs(d-tc.want) > 0.01 {
			t.Errorf("%v avg=%v: %.3f %v, want %.2f", tc.ids, tc.avg, d, ok, tc.want)
		}
	}
	if d, _ := h.Trend([]string{"C"}, false, 10*time.Minute); math.Abs(d) > 0.2 {
		t.Errorf("a wobble is no trend: %.3f", d)
	}
	if _, ok := h.Trend([]string{"nope"}, false, 10*time.Minute); ok {
		t.Error("no data should give no trend")
	}
}
