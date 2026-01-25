package main

import (
	"fmt"
	"log"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"time"
)

func init() {
	if os.Getenv("EMULATE_SENSOR") == "true" {
		if err := emulateHistoryData(); err != nil {
			log.Fatalf("Critical error emulating history data: %v", err)
		}
	}
}

func getTemperature() (float64, error) {
	if os.Getenv("EMULATE_SENSOR") == "true" {
		return getEmulatedTemperature()
	}
	return getTemperatureFromDigitemp()
}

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

// emulateHistoryData generates fake historical temperature data for the last 30 days.
func emulateHistoryData() error {
	historyDir := "history"
	log.Println("Emulating historical data...")

	// Clear history directory
	err := os.RemoveAll(historyDir)
	if err != nil {
		return fmt.Errorf("failed to clear history directory: %w", err)
	}
	err = os.MkdirAll(historyDir, 0755)
	if err != nil {
		return fmt.Errorf("failed to create history directory: %w", err)
	}

	now := time.Now().UTC()
	for i := 0; i < 30; i++ {
		day := now.AddDate(0, 0, -i)
		for h := 0; h < 24; h++ {
			hour := time.Date(day.Year(), day.Month(), day.Day(), h, 0, 0, 0, time.UTC)
			if hour.After(now) {
				continue
			}

			filename := filepath.Join(historyDir, hour.Format("2006-01-02-15")+ ".log")
			f, err := os.OpenFile(filename, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
			if err != nil {
				return fmt.Errorf("failed to open history file: %w", err)
			}

			for s := 0; s < 3600; s += 10 {
				timestamp := hour.Add(time.Duration(s) * time.Second)
				if timestamp.After(now) {
					break
				}
				// Simulate a sine wave for temperature variation over a day
				secondsInDay := 24 * 60 * 60
				secondOfDay := timestamp.Hour()*3600 + timestamp.Minute()*60 + timestamp.Second()

				// Base temperature 18, amplitude 5
				baseTemp := 18.0
				amplitude := 5.0

				// Calculate the sine wave value
				radian := (float64(secondOfDay) / float64(secondsInDay)) * 2 * math.Pi
				sinValue := math.Sin(radian)

				// Add some noise
				noise := (rand.Float64() - 0.5) * 0.5 // a little noise

				temp := baseTemp + (sinValue * amplitude) + noise
				line := fmt.Sprintf("%d,%.1f\n", timestamp.Unix(), temp)
				if _, err := f.WriteString(line); err != nil {
					return fmt.Errorf("failed to write to history file: %w", err)
				}
			}
			f.Close()
		}
	}

	log.Println("Finished emulating historical data.")
	return nil
}