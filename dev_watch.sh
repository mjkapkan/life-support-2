#!/bin/bash

# This script automates the development process.
# It logs app output to app.log and restarts on changes.

LOG_FILE="app.log"
# Truncate log file at the start of the watch session
> $LOG_FILE

# Function to gracefully kill a process and its children
cleanup() {
    echo -e "\n--> Caught signal. Shutting down application..."
    # Robustly kill any running instance of temp-sensor-app
    pkill -f temp-sensor-app || true
    exit 0
}

# Trap Ctrl+C (SIGINT) and other termination signals
trap cleanup SIGINT SIGTERM

while true; do
    echo "--> Building Go application..."
    go build -o temp-sensor-app
    if [ $? -ne 0 ]; then
        echo "--> Build failed. Waiting for file changes..."
        # Log the build failure
        echo "[$(date)] Build failed." >> $LOG_FILE
    else
        # Robustly kill any previous instance before launching
        echo "--> Ensuring previous app instance is stopped..."
        pkill -f temp-sensor-app || true
        sleep 1 # Give it a moment to release resources

        echo "--> Launching application (logging to $LOG_FILE)..."
        # Execute the app as a new process group leader (setsid)
        # and redirect its output to the log file.
        setsid ./temp-sensor-app >> $LOG_FILE 2>&1 &
        APP_PID=$! # Capture PID of the setsid process group leader
        echo "--> App running with PID $APP_PID. Watching for changes..."
    fi

    # Wait for main.go to be modified.
    inotifywait -q -e modify main.go
    echo "--> File change detected! Restarting application..."

    # The cleanup function will handle killing the app on SIGINT/SIGTERM
    # For automatic restarts, we rely on pkill at the start of the loop
    # echo-e "\n----- App Restarting at $(date) -----\n" >> $LOG_FILE
done
