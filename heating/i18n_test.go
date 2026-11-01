package main

import (
	"errors"
	"regexp"
	"slices"
	"testing"
	"time"

	"heating/internal/onewire"
)

var placeholder = regexp.MustCompile(`\{\d\}`)

// Every message is translated, and every translation uses the same arguments.
func TestCatalogsMatch(t *testing.T) {
	sameEverywhere := []string{"error", "ev.pump_change", "a.zigbee", "a.pump_forced"}
	for key, en := range catalog["en"] {
		want := placeholder.FindAllString(en, -1)
		slices.Sort(want)
		for _, lang := range languages[1:] {
			tr, ok := catalog[lang][key]
			if !ok {
				if !slices.Contains(sameEverywhere, key) {
					t.Errorf("%s: no %s translation", key, lang)
				}
				continue
			}
			got := placeholder.FindAllString(tr, -1)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("%s/%s uses %v, English uses %v", key, lang, got, want)
			}
		}
	}
	for _, lang := range languages[1:] {
		for key := range catalog[lang] {
			if _, ok := catalog["en"][key]; !ok {
				t.Errorf("%s/%s has no English original", key, lang)
			}
		}
	}
}

func TestMessageFormatting(t *testing.T) {
	m := M("c.min_run", M("c.stove_dropped", deg(69.84), 70.0), dur(150*time.Second))
	if got := m.In("en"); got != "stove 69.8 °C dropped below 70 °C; minimum run time, 2:30 left" {
		t.Errorf("en: %q", got)
	}
	if got := m.In("lt"); got != "katilas 69,8 °C – nukrito žemiau 70 °C; minimalus veikimo laikas, liko 2:30" {
		t.Errorf("lt: %q", got)
	}
	if got := M("c.house_warm", deg(21.7), 21.5).In("uk"); got != "у будинку 21,7 °C – достатньо тепло; опалення відновиться при 21,5 °C або нижче" {
		t.Errorf("uk: %q", got)
	}
	if got := M("unknown text, from the log file").In("lt"); got != "unknown text, from the log file" {
		t.Errorf("raw: %q", got)
	}
	if got := asMsg(errors.Join(onewire.ErrCRC)).In("uk"); got != "пошкоджені дані (помилка CRC)" {
		t.Errorf("error: %q", got)
	}
	if got := asMsg(errMsg("v.house")).In("lt"); got != catalog["lt"]["v.house"] {
		t.Errorf("validation: %q", got)
	}
}
