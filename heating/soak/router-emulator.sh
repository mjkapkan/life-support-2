#!/bin/sh
# Soak-tests the router's own build, run under emulation by router-run.sh
# against the real USB stick and 1-Wire adapter: soak.py samples memory,
# goroutines, open files and data size, and reports the trend.
#
#   soak/router-emulator.sh               run until Ctrl+C
#   soak/router-emulator.sh --hours 12    stop by itself after 12 hours
#
# It uses laptop.json and laptop-data/ like laptop-test.sh, so the paired plugs
# and sensors are the same. Stop any other controller using the ports first.
cd "$(dirname "$0")/.."
exec python3 -I soak/soak.py --run ./router-run.sh --config laptop.json --data laptop-data "$@"
