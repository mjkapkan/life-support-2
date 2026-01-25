package main

import (

	"context"

	"encoding/json"

	"fmt"

		"log"

		"math" // Added for rounding

		"net/http"

	"os"

	"os/exec"

	"path/filepath"

	"regexp"

	"sort"

	"strconv"

	"strings"

	"sync"

	"time"

)



const (

	historyDir = "history"

	// Example filename: history/2026-01-20-21.log

	historyFilenameLayout = "2006-01-02-15" // For parsing, without .log

	historyFileExt        = ".log"

	cleanupInterval       = 1 * time.Hour

	dataRetentionDuration = 365 * 24 * time.Hour // Retain data for 1 year

	rollingAverageSamples = 30

)



type TemperatureData struct {

	Temperature float64 `json:"temperature"`

	Timestamp   int64   `json:"timestamp,omitempty"` // Unix timestamp for charting

	Error       string  `json:"error,omitempty"`

}



var (

	mu                 sync.RWMutex

	lastTemperature    float64

	lastTemperatureErr error

	// Regex matches "C:" followed by whitespace and a number (e.g. "C: 16.56")

	tempRegex          = regexp.MustCompile(`C:\s*([\d\.]+)`)

	temperatureSamples []float64

)



// round rounds a float64 to a specified number of decimal places.

func round(val float64, precision int) float64 {

	ratio := math.Pow(10, float64(precision))

	return math.Round(val*ratio) / ratio

}



// initializeSensor creates the .digitemprc config file in the current directory

func initializeSensor() error {

	log.Println("Initializing sensor configuration...")



	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)

	defer cancel()



	cmd := exec.CommandContext(ctx, "digitemp_DS9097", "-i", "-s", "/dev/ttyUSB0")

	cmd.Env = os.Environ()



	output, err := cmd.CombinedOutput()

	if err != nil {

		return fmt.Errorf("initialization failed: %w, output: %s", err, string(output))

	}



	log.Printf("Sensor initialized successfully. Output:\n%s", string(output))

	return nil

}



// saveTemperatureToHistory appends the current reading to an hourly log file

func saveTemperatureToHistory(temp float64) {

	now := time.Now().UTC() // Save filenames based on UTC hour

	filename := filepath.Join(historyDir, now.Format(historyFilenameLayout)+historyFileExt)



	// Round temperature to 1 decimal place before saving

	roundedTemp := round(temp, 1)

	// Format: unix_timestamp,temperature_celsius\n

	line := fmt.Sprintf("%d,%.1f\n", now.Unix(), roundedTemp)



	f, err := os.OpenFile(filename, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)

	if err != nil {

		log.Printf("Error opening history file %s: %v", filename, err)

		return

	}

	defer f.Close()



	if _, err := f.WriteString(line); err != nil {

		log.Printf("Error writing to history file %s: %v", filename, err)

	}

}



// cleanupHistoryFiles deletes history files older than dataRetentionDuration

func cleanupHistoryFiles() {

	log.Println("Running history file cleanup...")

	files, err := os.ReadDir(historyDir)

	if err != nil {

		log.Printf("Error reading history directory %s: %v", historyDir, err)

		return

	}



	cutoff := time.Now().Add(-dataRetentionDuration).UTC() // Compare in UTC



	for _, file := range files {

		if file.IsDir() {

			continue

		}



		filenameWithoutExt := strings.TrimSuffix(file.Name(), historyFileExt)

		// Parse filenames as UTC

		fileTime, err := time.Parse(historyFilenameLayout, filenameWithoutExt)

		if err != nil {

			log.Printf("Skipping unparseable history file %s: %v", file.Name(), err)

			continue

		}

		fileTime = fileTime.In(time.UTC) // Ensure parsed time is UTC



		if fileTime.Before(cutoff) {

			path := filepath.Join(historyDir, file.Name())

			if err := os.Remove(path); err != nil {

				log.Printf("Error deleting old history file %s: %v", path, err)

			} else {

				log.Printf("Deleted old history file: %s", path)

			}

		}

	}

	log.Println("History file cleanup completed.")

}



func getTemperatureFromDigitemp() (float64, error) {

	// Increased timeout to allow for multiple samples

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)

	defer cancel()



	// Use -n 1 to take 1 sample for averaging

	cmd := exec.CommandContext(ctx, "digitemp_DS9097", "-a", "-q", "-s", "/dev/ttyUSB0", "-n", "1")

	cmd.Env = os.Environ()



	output, err := cmd.CombinedOutput()

	outputStr := strings.TrimSpace(string(output))



	if err != nil {

		return 0, fmt.Errorf("cmd failed: %w, output: %s", err, outputStr)

	}



	lines := strings.Split(outputStr, "\n")

	var totalTemp float64

	var numSamples int



	for _, line := range lines {

		matches := tempRegex.FindStringSubmatch(line)

		if len(matches) < 2 {

			log.Printf("Debug - Skipping unparseable line: %q", line)

			continue

		}

		tempStr := matches[1]

		temp, err := strconv.ParseFloat(tempStr, 64)

		if err != nil {

			log.Printf("Debug - Failed to parse float from line: %q, error: %v", line, err)

			continue

		}

		totalTemp += temp

		numSamples++

	}



	if numSamples == 0 {

		return 0, fmt.Errorf("no valid temperature samples found in digitemp output: %q", outputStr)

	}



	averageTemp := totalTemp / float64(numSamples)

	log.Printf("Calculated average temperature %.2f°C from %d samples", averageTemp, numSamples)



	return averageTemp, nil

}



func getTemperature() (float64, error) {



	if os.Getenv("EMULATE_SENSOR") == "true" {



		return getEmulatedTemperature()



	}



	return getTemperatureFromDigitemp()



}







func temperatureUpdater() {



	updateTemp() // Run once immediately







	ticker := time.NewTicker(2 * time.Second) // Increased interval to 2s



	defer ticker.Stop()







	for range ticker.C {



		updateTemp()



	}



}







func updateTemp() {



	temp, err := getTemperature()







	mu.Lock()



	defer mu.Unlock()







	if err != nil {



		lastTemperatureErr = err



		log.Printf("Error reading sensor: %v", err)



	} else {



		temperatureSamples = append(temperatureSamples, temp)



		if len(temperatureSamples) > rollingAverageSamples {



			temperatureSamples = temperatureSamples[1:]



		}







		var totalTemp float64



		for _, sample := range temperatureSamples {



			totalTemp += sample



		}



		averageTemp := totalTemp / float64(len(temperatureSamples))







		// Round the temperature to 1 decimal place



		roundedTemp := round(averageTemp, 1)



		lastTemperature = roundedTemp



		lastTemperatureErr = nil



		log.Printf("Temperature updated: %.1f°C", lastTemperature)



		saveTemperatureToHistory(roundedTemp) // Save rounded temp to history



	}



}



// readHistoryData reads historical temperature data for a given time range and resolution

func readHistoryData(startTime, endTime time.Time, resolution string) ([]TemperatureData, error) {

	var data []TemperatureData

	// Force all times to UTC for consistency in logging and processing

	startTimeUTC := startTime.UTC()

	endTimeUTC := endTime.UTC()

	log.Printf("readHistoryData: Querying from %s to %s (UTC) with resolution %s", startTimeUTC, endTimeUTC, resolution)



	// Determine aggregation duration based on resolution

	var aggDuration time.Duration

	switch resolution {

	case "minute": // Frontend sends "minute", backend aggregates by 3 minutes

		aggDuration = 3 * time.Minute

	case "hour": // Frontend sends "hour", backend aggregates by 1 hour

		aggDuration = 1 * time.Hour

	case "day": // Frontend sends "day" for month view, backend aggregates by 1 day

		aggDuration = 24 * time.Hour

	default: // Default to 3 minutes for robustness

		aggDuration = 3 * time.Minute

	}

	log.Printf("readHistoryData: Aggregating with %s duration", aggDuration)



	// Start from the earliest hour relevant for startTime (in UTC)

	currentFileHourUTC := time.Date(startTimeUTC.Year(), startTimeUTC.Month(), startTimeUTC.Day(), startTimeUTC.Hour(), 0, 0, 0, time.UTC)



	filesRead := 0

	entriesFound := 0



	for !currentFileHourUTC.After(endTimeUTC) {

		filename := filepath.Join(historyDir, currentFileHourUTC.Format(historyFilenameLayout)+historyFileExt)

		content, err := os.ReadFile(filename)

		if err != nil {

			if os.IsNotExist(err) {

				currentFileHourUTC = currentFileHourUTC.Add(1 * time.Hour)

				continue

			}

			log.Printf("Error reading history file %s: %v", filename, err)

			return nil, fmt.Errorf("error reading history: %w", err)

		}

		filesRead++



		lines := strings.Split(string(content), "\n")

		for _, line := range lines {

			line = strings.TrimSpace(line)

			if line == "" {

				continue

			}

			parts := strings.Split(line, ",")

			if len(parts) != 2 {

				log.Printf("Skipping malformed history line: %s", line)

				continue

			}

			timestamp, err := strconv.ParseInt(parts[0], 10, 64)

			if err != nil {

				log.Printf("Skipping malformed timestamp in history: %s", line)

				continue

			}

			temp, err := strconv.ParseFloat(parts[1], 64)

			if err != nil {

				log.Printf("Skipping malformed temperature in history: %s", line)

				continue

			}



			entryTimeUTC := time.Unix(timestamp, 0).UTC() // Keep entryTime in UTC



			// Only include entries within the requested time range (all in UTC)

			if (entryTimeUTC.After(startTimeUTC) || entryTimeUTC.Equal(startTimeUTC)) && (entryTimeUTC.Before(endTimeUTC) || entryTimeUTC.Equal(endTimeUTC)) {

				data = append(data, TemperatureData{

					Temperature: round(temp, 1), // Round to 1 decimal place when reading from history

					Timestamp:   timestamp,

				})

				entriesFound++

			}

		}

		currentFileHourUTC = currentFileHourUTC.Add(1 * time.Hour)

	}

	log.Printf("readHistoryData: Read %d files, found %d raw entries within range.", filesRead, entriesFound)



	// AGGREGATION LOGIC

	aggregatedData := make([]TemperatureData, 0)

	if len(data) == 0 {

		log.Println("readHistoryData: No data found for aggregation.")

		return aggregatedData, nil

	}



	sort.Slice(data, func(i, j int) bool {

		return data[i].Timestamp < data[j].Timestamp

	})



	var currentGroupStartTimeUTC time.Time

	var sumTemp float64

	var count int



	// Process the first entry to initialize the first group

	currentGroupStartTimeUTC = time.Unix(data[0].Timestamp, 0).UTC()

	currentGroupStartTimeUTC = currentGroupStartTimeUTC.Truncate(aggDuration) // Truncate first entry based on aggDuration



	sumTemp = data[0].Temperature

	count = 1



	for i := 1; i < len(data); i++ {

		entry := data[i]

		entryTimeUTC := time.Unix(entry.Timestamp, 0).UTC()



		entryGroupStartTimeUTC := entryTimeUTC.Truncate(aggDuration)



		if !entryGroupStartTimeUTC.Equal(currentGroupStartTimeUTC) {

			aggregatedData = append(aggregatedData, TemperatureData{

				Temperature: round(sumTemp / float64(count), 1), // Round aggregated temp

				Timestamp:   currentGroupStartTimeUTC.Unix(),

			})

			sumTemp = 0

			count = 0

			currentGroupStartTimeUTC = entryGroupStartTimeUTC

		}

		sumTemp += entry.Temperature

		count++

	}



	// Add the last group after the loop finishes

	if count > 0 {

		aggregatedData = append(aggregatedData, TemperatureData{

			Temperature: round(sumTemp / float64(count), 1), // Round aggregated temp

			Timestamp:   currentGroupStartTimeUTC.Unix(),

		})

	}

	log.Printf("readHistoryData: Returning %d aggregated entries.", len(aggregatedData))



	return aggregatedData, nil

}



// Moved temperatureHandler definition here, directly before main, for compiler clarity

func temperatureHandler(w http.ResponseWriter, r *http.Request) {

	w.Header().Set("Content-Type", "application/json")

	w.Header().Set("Access-Control-Allow-Origin", "*")



	mu.RLock()

	currentTemp := lastTemperature

	currentErr := lastTemperatureErr

	mu.RUnlock()



	resp := TemperatureData{}

	if currentErr != nil {

		resp.Error = currentErr.Error()

		// Do NOT writeHeader(500) here, always return 200 OK for frontend to parse

	} else {

		resp.Temperature = currentTemp

	}



	if err := json.NewEncoder(w).Encode(resp); err != nil {

		log.Printf("Failed to encode JSON: %v", err)

	}

}



func historyHandler(w http.ResponseWriter, r *http.Request) {

	log.Printf("Received /api/history request from %s", r.RemoteAddr)

	w.Header().Set("Content-Type", "application/json")

	w.Header().Set("Access-Control-Allow-Origin", "*")



	// Parse query parameters for time range and resolution

	endTime := time.Now().UTC() // Always work in UTC

	startTime := endTime.Add(-1 * time.Hour) // Default to last hour



	resolution := "minute" // Default resolution



	if res := r.URL.Query().Get("resolution"); res != "" {

		resolution = res

	}



	// Set default start times based on resolution

	switch resolution {

	case "minute": // Last 60 minutes

		startTime = endTime.Add(-60 * time.Minute).UTC()

	case "hour": // Last 24 hours

		startTime = endTime.Add(-24 * time.Hour).UTC()

	case "day": // Last 7 days (frontend sends resolution=hour for this)

		startTime = endTime.Add(-7 * 24 * time.Hour).UTC()

	case "month": // Last month (frontend sends resolution=day for this)

		startTime = endTime.AddDate(0, -1, 0).UTC()

	}



	if start := r.URL.Query().Get("start"); start != "" {

		if t, err := time.Parse(time.RFC3339, start); err == nil {

			startTime = t.UTC() // Ensure parsed start time is UTC

		}

	}

	if end := r.URL.Query().Get("end"); end != "" {

		if t, err := time.Parse(time.RFC3339, end); err == nil {

			endTime = t.UTC() // Ensure parsed end time is UTC

		}

	}



	data, err := readHistoryData(startTime, endTime, resolution)

	if err != nil {

		http.Error(w, err.Error(), http.StatusInternalServerError)

		log.Printf("Error reading history data: %v", err)

		return

	}



	if err := json.NewEncoder(w).Encode(data); err != nil {

		log.Printf("Failed to encode JSON history response: %v", err)

	}

}



func main() {



	// Add a small delay to allow serial port to settle after potential pkill



	time.Sleep(2 * time.Second)







	if os.Getenv("EMULATE_SENSOR") != "true" {



		if err := initializeSensor(); err != nil {



			log.Fatalf("Critical error initializing digitemp: %v", err)



		}



	}







	mu.Lock()



	lastTemperatureErr = fmt.Errorf("initializing: waiting for first reading")



	mu.Unlock()



	go temperatureUpdater()

	go func() {

		cleanupHistoryFiles()

		ticker := time.NewTicker(cleanupInterval)

		defer ticker.Stop()

		for range ticker.C {

			cleanupHistoryFiles()

		}

	}()



	fs := http.FileServer(http.Dir("./static"))

	http.Handle("/", fs)

	http.HandleFunc("/api/temperature", temperatureHandler)

	http.HandleFunc("/api/history", historyHandler)



	port := ":8080"

	log.Printf("Server starting on port %s", port)

	log.Fatal(http.ListenAndServe(port, nil))

}
