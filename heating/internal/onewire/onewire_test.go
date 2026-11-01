package onewire

import (
	"errors"
	"math"
	"testing"
)

func TestCRC8(t *testing.T) {
	// Worked example from Maxim application note 27.
	if got := crc8([]byte{0x02, 0x1C, 0xB8, 0x01, 0x00, 0x00, 0x00}); got != 0xA2 {
		t.Fatalf("crc8 = %#x, want 0xA2", got)
	}
	r := SimROM(0x123456)
	if _, err := ParseROM(r.String()); err != nil {
		t.Fatal(err)
	}
}

func TestSearchFindsEveryDevice(t *testing.T) {
	p := NewSimPort()
	// Serials chosen so the ROMs share long prefixes and branch at many bits.
	want := map[ROM]bool{}
	for _, s := range []uint64{1, 2, 3, 0x800000, 0x800001, 0xFFFFFFFFFFFF} {
		r := SimROM(s)
		p.AddDevice(r, 20)
		want[r] = true
	}
	m := New(p)
	got, err := m.Search()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("found %d devices, want %d: %v", len(got), len(want), got)
	}
	for _, r := range got {
		if !want[r] {
			t.Fatalf("unexpected ROM %s", r)
		}
		delete(want, r)
	}
}

func TestConvertAndRead(t *testing.T) {
	p := NewSimPort()
	temps := map[ROM]float64{SimROM(1): 74.3125, SimROM(2): -10.125, SimROM(3): 0}
	for r, v := range temps {
		p.AddDevice(r, v)
	}
	m := New(p)
	m.ConvertWait = 0

	// Before any conversion the scratchpad holds the power-on value.
	if v, err := m.ReadTemp(SimROM(1)); err != nil || v != 85 {
		t.Fatalf("before conversion: %v, %v; want 85", v, err)
	}
	if err := m.ConvertAll(); err != nil {
		t.Fatal(err)
	}
	for r, want := range temps {
		got, err := m.ReadTemp(r)
		if err != nil || math.Abs(got-want) > 1.0/16 {
			t.Fatalf("%s: %v, %v; want %v", r, got, err, want)
		}
	}
	if para, err := m.Parasitic(); err != nil || para {
		t.Fatalf("parasitic = %v, %v", para, err)
	}

	p.SetPresent(SimROM(2), false)
	if _, err := m.ReadTemp(SimROM(2)); !errors.Is(err, ErrNoData) {
		t.Fatalf("missing sensor: %v, want ErrNoData", err)
	}
}

func TestEmptyBus(t *testing.T) {
	m := New(NewSimPort())
	if roms, err := m.Search(); err != nil || roms != nil {
		t.Fatalf("search on empty bus: %v, %v", roms, err)
	}
	if _, err := m.ReadTemp(SimROM(1)); !errors.Is(err, ErrNoPresence) || !BusFault(err) {
		t.Fatalf("read on empty bus: %v", err)
	}
}

func TestDecode(t *testing.T) {
	for _, c := range []struct {
		family byte
		sp     []byte
		want   float64
	}{
		{0x28, []byte{0x91, 0x01, 0x4B, 0x46, 0x7F, 0xFF, 0x0F, 0x10}, 25.0625},
		{0x28, []byte{0x5E, 0xFF, 0x4B, 0x46, 0x7F, 0xFF, 0x02, 0x10}, -10.125},
		{0x28, []byte{0x97, 0x01, 0x4B, 0x46, 0x1F, 0xFF, 0x09, 0x10}, 25.0}, // 9-bit: low bits ignored
		{0x10, []byte{0x32, 0x00, 0x4B, 0x46, 0xFF, 0xFF, 0x0C, 0x10}, 25 - 0.25 + 4.0/16},
	} {
		sp := append(c.sp, crc8(c.sp))
		got, err := decode(c.family, sp)
		if err != nil || got != c.want {
			t.Errorf("decode(%#x, % x) = %v, %v; want %v", c.family, sp, got, err, c.want)
		}
	}
	if _, err := decode(0x28, make([]byte, 9)); !errors.Is(err, ErrNoData) {
		t.Errorf("all-zero scratchpad: %v, want ErrNoData", err)
	}
}
