package main

import (
	"context"
	"encoding/json"
	"fmt"
	// "io/fs" // Removed unused import
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort" // Re-added sort import
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	historyDir = "history"
	// Example filename: history/2026-01-20-21.log
	historyFilenameFormat = "2006-01-02-15.log" // Go's reference time format for YYYY-MM-DD-HH.log
	cleanupInterval       = 1 * time.Hour
	dataRetentionDuration = 7 * 24 * time.Hour // 1 week
)

type TemperatureData struct {
	Temperature float64 `json:"temperature"`
	Timestamp   int64   `json:"timestamp"` // Unix timestamp for charting
	Error       string  `json:"error,omitempty"`
}

var (
	mu                 sync.RWMutex
	lastTemperature    float64
	lastTemperatureErr error
	// Regex matches "C:" followed by whitespace and a number (e.g. "C: 16.56")
	tempRegex = regexp.MustCompile(`C:\s*([\d\.]+)`)
)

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
	now := time.Now()
	filename := filepath.Join(historyDir, now.Format(historyFilenameFormat))
	
	// Format: unix_timestamp,temperature_celsius\n
	line := fmt.Sprintf("%d,%.2f\n", now.Unix(), temp)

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

	cutoff := time.Now().Add(-dataRetentionDuration)

	for _, file := range files {
		if file.IsDir() {
			continue
		}
		
		filenameWithoutExt := strings.TrimSuffix(file.Name(), filepath.Ext(file.Name()))
		fileTime, err := time.Parse(historyFilenameFormat, filenameWithoutExt)
		if err != nil {
			log.Printf("Skipping unparseable history file %s: %v", file.Name(), err)
			continue
		}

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
	// Set timeout to prevent hanging
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// Command: digitemp_DS9097 -a -q -s /dev/ttyUSB0
	// Relies on the config file created by initializeSensor() in the current dir.
	cmd := exec.CommandContext(ctx, "digitemp_DS9097", "-a", "-q", "-s", "/dev/ttyUSB0")
	cmd.Env = os.Environ()

	output, err := cmd.CombinedOutput()
	outputStr := string(output)

	if err != nil {
		return 0, fmt.Errorf("cmd failed: %w, output: %s", err, outputStr)
	}

	// Parse the output
	matches := tempRegex.FindStringSubmatch(outputStr)
	if len(matches) < 2 {
		log.Printf("Debug - Raw Output: %q", outputStr) // Keep for debugging if parsing fails
		return 0, fmt.Errorf("output did not contain 'C:' temperature data")
	}

	tempStr := matches[1]
	temp, err := strconv.ParseFloat(tempStr, 64)
	if err != nil {
		return 0, fmt.Errorf("failed to parse float '%s': %w", tempStr, err)
	}

	return temp, nil
}

func temperatureUpdater() {
	updateTemp() // Run once immediately

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		updateTemp()
	}
}

func updateTemp() {
	temp, err := getTemperatureFromDigitemp()
	
	mu.Lock()
	defer mu.Unlock()

	if err != nil {
		lastTemperatureErr = err
		log.Printf("Error reading sensor: %v", err)
	} else {
		lastTemperature = temp
		lastTemperatureErr = nil
		log.Printf("Temperature updated: %.2f°C", lastTemperature)
		saveTemperatureToHistory(temp) // Save to history after successful read
	}
}

// readHistoryData reads historical temperature data for a given time range and resolution
func readHistoryData(startTime, endTime time.Time, resolution string) ([]TemperatureData, error) {
	var data []TemperatureData
	// Iterate through possible history files within the time range
	currentHour := time.Date(startTime.Year(), startTime.Month(), startTime.Day(), startTime.Hour(), 0, 0, 0, startTime.Location())
	for !currentHour.After(endTime) {
		filename := filepath.Join(historyDir, currentHour.Format(historyFilenameFormat))
		content, err := os.ReadFile(filename) 
		if err != nil {
			if os.IsNotExist(err) {
				currentHour = currentHour.Add(1 * time.Hour)
				continue
			}
			log.Printf("Error reading history file %s: %v", filename, err)
			return nil, fmt.Errorf("error reading history: %w", err)
		}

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

			entryTime := time.Unix(timestamp, 0)
			// Only include entries within the requested time range
			if (entryTime.After(startTime) || entryTime.Equal(startTime)) && (entryTime.Before(endTime) || entryTime.Equal(endTime)) {
				data = append(data, TemperatureData{
					Temperature: temp,
					Timestamp:   timestamp,
				})
			}
		}
		currentHour = currentHour.Add(1 * time.Hour)
	}

	// AGGREGATION LOGIC STARTS HERE

	aggregatedData := make([]TemperatureData, 0)
	if len(data) == 0 {
		return aggregatedData, nil
	}

	sort.Slice(data, func(i, j int) bool {
		return data[i].Timestamp < data[j].Timestamp
	})

	var currentGroupStartTime time.Time // Declare here
	var sumTemp float64
	var count int

	// Process the first entry to initialize the first group
	currentGroupStartTime = time.Unix(data[0].Timestamp, 0)
	switch resolution { // Truncate to the start of the first group's period
	case "minute":
		currentGroupStartTime = currentGroupStartTime.Truncate(time.Minute)
	case "hour":
		currentGroupStartTime = currentGroupStartTime.Truncate(time.Hour)
	case "day":
		currentGroupStartTime = currentGroupStartTime.Truncate(24 * time.Hour)
	default:
		currentGroupStartTime = currentGroupStartTime.Truncate(time.Minute)
	}
	sumTemp = data[0].Temperature
	count = 1

	for i := 1; i < len(data); i++ { // Start from the second entry
		entry := data[i]
		entryTime := time.Unix(entry.Timestamp, 0)
		
		// Determine which group this entry belongs to
		var entryGroupStartTime time.Time
		switch resolution {
		case "minute":
			entryGroupStartTime = entryTime.Truncate(time.Minute)
		case "hour":
			entryGroupStartTime = entryTime.Truncate(time.Hour)
		case "day":
			entryGroupStartTime = entryTime.Truncate(24 * time.Hour)
		default:
			entryGroupStartTime = entryTime.Truncate(time.Minute)
		}

		if !entryGroupStartTime.Equal(currentGroupStartTime) { // Group changed
			// Finalize the previous group
			aggregatedData = append(aggregatedData, TemperatureData{
				Temperature: sumTemp / float64(count),
				Timestamp:   currentGroupStartTime.Unix(),
			})
			// Start new group
			sumTemp = 0
			count = 0
			currentGroupStartTime = entryGroupStartTime // Set new group start time
		}
		sumTemp += entry.Temperature
		count++
	}

	// Add the last group after the loop finishes
	if count > 0 {
		aggregatedData = append(aggregatedData, TemperatureData{
			Temperature: sumTemp / float64(count),
			Timestamp:   currentGroupStartTime.Unix(),
		})
	}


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
		w.WriteHeader(http.StatusInternalServerError)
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
	endTime := time.Now()
	startTime := endTime.Add(-1 * time.Hour) // Default to last hour
	resolution := "minute"

	if res := r.URL.Query().Get("resolution"); res != "" {
		resolution = res
	}
	if start := r.URL.Query().Get("start"); start != "" {
		if t, err := time.Parse(time.RFC3339, start); err == nil {
			startTime = t
		}
	}
	if end := r.URL.Query().Get("end"); end != "" {
		if t, err := time.Parse(time.RFC3339, end); err == nil {
			endTime = t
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
	// 1. Run initialization immediately on start
	if err := initializeSensor(); err != nil {
		log.Fatalf("Critical error initializing digitemp: %v", err)
	}

	mu.Lock()
	lastTemperatureErr = fmt.Errorf("initializing: waiting for first reading")
	mu.Unlock()

	go temperatureUpdater()
	go func() {
		cleanupHistoryFiles() // Run once on startup
		ticker := time.NewTicker(cleanupInterval)
		defer ticker.Stop()
		for range ticker.C {
			cleanupHistoryFiles()
		}
	}()


	fs := http.FileServer(http.Dir("./static"))
	http.Handle("/", fs)
	http.HandleFunc("/api/temperature", temperatureHandler)
	http.HandleFunc("/api/history", historyHandler) // New history API endpoint

	port := ":8080"
	log.Printf("Server starting on port %s", port)
	log.Fatal(http.ListenAndServe(port, nil))
}