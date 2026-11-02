//go:build !js

package main

import (
	"strings"
	"testing"

	"heating/internal/onewire"
)

func TestBusReport(t *testing.T) {
	p := onewire.NewSimPort()
	for i := uint64(1); i <= 6; i++ {
		p.AddDevice(onewire.SimROM(i), 20+float64(i))
	}
	m := onewire.New(p)
	m.ConvertWait = 0
	var out strings.Builder
	if code := busReport(&out, m, 10, 6); code != 0 || !strings.Contains(out.String(), "All 6 sensors read cleanly in all 10 rounds") {
		t.Fatalf("healthy bus: exit %d\n%s", code, out.String())
	}

	p.SetPresent(onewire.SimROM(4), false) // a broken branch
	out.Reset()
	if code := busReport(&out, m, 10, 6); code != 1 || !strings.Contains(out.String(), "Found 5 sensor(s), but 6 are connected") {
		t.Fatalf("missing sensor: exit %d\n%s", code, out.String())
	}

	empty := onewire.New(onewire.NewSimPort())
	out.Reset()
	if code := busReport(&out, empty, 3, 0); code != 1 || !strings.Contains(out.String(), "No sensor answered") {
		t.Fatalf("empty bus: exit %d\n%s", code, out.String())
	}
}

func TestFindPortRefusesToGuess(t *testing.T) {
	// Only the explicit forms can be tested without USB devices.
	if got, err := findPort("/dev/serial/by-id/x", false); err != nil || got != "/dev/serial/by-id/x" {
		t.Fatalf("explicit path: %q %v", got, err)
	}
	if _, err := findPort("sideways", false); err == nil {
		t.Fatal("accepted a bad setting")
	}
}
