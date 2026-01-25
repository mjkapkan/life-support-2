package main

import (
	"log"
	"math"
	"math/rand"
	"time"
)

// getEmulatedTemperature generates a fake temperature reading for testing.
func getEmulatedTemperature() (float64, error) {
	// Simulate a sine wave for temperature variation over a day
	// and add some random noise.
	now := time.Now()
	secondsInDay := 24 * 60 * 60
	secondOfDay := now.Hour()*3600 + now.Minute()*60 + now.Second()

	// Base temperature 18, amplitude 5
	baseTemp := 18.0
	amplitude := 5.0

	// Calculate the sine wave value
	radian := (float64(secondOfDay) / float64(secondsInDay)) * 2 * math.Pi
	sinValue := math.Sin(radian)

	// Add some noise
	noise := (rand.Float64() - 0.5) * 0.5 // a little noise

	temp := baseTemp + (sinValue * amplitude) + noise

	log.Printf("Generated emulated temperature: %.2f°C", temp)
	return temp, nil
}
