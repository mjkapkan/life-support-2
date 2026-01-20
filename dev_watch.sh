#!/bin/bash

# This script automates the development process.
# It logs app output to app.log and restarts on changes.

LOG_FILE="app.log"
# Truncate log file at the start of the watch session
> $LOG_FILE

# Function to gracefully kill a process and its children
cleanup() {
    echo -e "\n--> Caught signal. Shutting down application..."
    if [ ! -z "$APP_PID" ]; then
        # The '-' before the PID sends the signal to the entire process group.
        kill -TERM -$APP_PID 2>/dev/null
        wait $APP_PID 2>/dev/null
    fi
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
        echo "--> Launching application (logging to $LOG_FILE)..."
        # Execute the app as a new process group leader (setsid)
        # and redirect its output to the log file.
        setsid ./temp-sensor-app >> $LOG_FILE 2>&1 &
        APP_PID=$!
        echo "--> App running with PID $APP_PID. Watching for changes..."
    fi

    # Wait for main.go to be modified.
    inotifywait -q -e modify main.go
    echo "--> File change detected! Restarting application..."

    # Kill the previous application process group
    if [ ! -z "$APP_PID" ]; then
        kill -TERM -$APP_PID 2>/dev/null
        wait $APP_PID 2>/dev/null
    fi
    # Add a blank line to the log for separation between runs
    echo -e "\n----- App Restarting at $(date) -----\\n" >> $LOG_FILE
done