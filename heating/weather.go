package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sync"
	"time"
)

// The outside temperature from Open-Meteo (free, no key), for the house's
// location: the page turns an address into one with OpenStreetMap. A sensor
// with the outdoor role is preferred where there is one; the weather goes
// into the history either way.

// Location is where the house is, only as precisely as the weather needs.
type Location struct {
	Name string  `json:"name"` // town and country, as shown on the page
	Lat  float64 `json:"lat"`  // rounded to 0.01°, about 1 km
	Lon  float64 `json:"lon"`
}

const (
	weatherEvery = 15 * time.Minute // Open-Meteo's current values change every 15 minutes
	weatherFresh = 2 * time.Hour
)

type Weather struct {
	store *Store
	kick  chan struct{}

	mu   sync.Mutex
	url  string // Open-Meteo's forecast endpoint; tests replace it
	temp float64
	at   time.Time
}

func newWeather(store *Store) *Weather {
	return &Weather{store: store, url: "https://api.open-meteo.com/v1/forecast", kick: make(chan struct{}, 1)}
}

func (w *Weather) run() {
	client := &http.Client{Timeout: 20 * time.Second}
	for {
		if loc := w.store.Get().Location; loc != nil {
			w.fetch(client, *loc)
		}
		select {
		case <-time.After(weatherEvery):
		case <-w.kick:
		}
	}
}

func (w *Weather) fetch(client *http.Client, loc Location) {
	w.mu.Lock()
	base := w.url
	w.mu.Unlock()
	resp, err := client.Get(fmt.Sprintf("%s?latitude=%.2f&longitude=%.2f&current=temperature_2m", base, loc.Lat, loc.Lon))
	if err != nil {
		return // keep the last value until it is too old
	}
	defer resp.Body.Close()
	var r struct {
		Current struct {
			Temp *float64 `json:"temperature_2m"`
		} `json:"current"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&r) != nil || r.Current.Temp == nil {
		return
	}
	w.mu.Lock()
	w.temp, w.at = *r.Current.Temp, time.Now()
	w.mu.Unlock()
}

// Now is the outside temperature, if fetched in the last two hours.
func (w *Weather) Now() (float64, time.Time, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.temp, w.at, !w.at.IsZero() && time.Since(w.at) < weatherFresh
}

// Moved forgets the last value, which was for another place, and fetches anew.
func (w *Weather) Moved() {
	w.mu.Lock()
	w.at = time.Time{}
	w.mu.Unlock()
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

func (l Location) validate() error {
	if len(l.Name) > 100 || math.IsNaN(l.Lat) || math.IsNaN(l.Lon) || l.Lat < -90 || l.Lat > 90 || l.Lon < -180 || l.Lon > 180 {
		return errMsg("v.location")
	}
	return nil
}
