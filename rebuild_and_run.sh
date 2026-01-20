#!/bin/bash

# Exit immediately if a command exits with a non-zero status.
set -e

echo "--> Stopping existing temp-sensor-app process..."
# The user will run this script with sudo, so pkill has permissions.
# The '|| true' ensures the script doesn't fail if the process isn't running.
pkill -f temp-sensor-app || true

echo "--> Rebuilding the Go application..."
go build -o temp-sensor-app

echo "--> Launching temp-sensor-app..."
# This will now occupy the terminal, showing logs directly.
# The user will have already run the script with sudo.
./temp-sensor-app
