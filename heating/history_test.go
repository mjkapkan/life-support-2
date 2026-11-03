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
