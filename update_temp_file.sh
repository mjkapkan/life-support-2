#!/bin/bash

# This script continuously reads temperature from digitemp and
# writes it to a file. It MUST be run with sudo directly.

set -x # Enable shell debugging

TEMPERATURE_FILE="temperature.txt"
SERIAL_PORT="/dev/ttyUSB0"
UPDATE_INTERVAL=5 # seconds

while true; do
    echo "[$(date)] Running digitemp..."
    # Run digitemp using its full path. Since this script is run with sudo,
    # digitemp itself does not need another sudo call.
    # Redirect all output (stdout and stderr) to TEMPERATURE_FILE
    /usr/bin/digitemp_DS9097 -a -q -s "$SERIAL_PORT" > "$TEMPERATURE_FILE" 2>&1
    
    # We will log the content of the file for debugging
    echo "[$(date)] Content of $TEMPERATURE_FILE after digitemp: $(cat "$TEMPERATURE_FILE")"

    sleep "$UPDATE_INTERVAL"
done