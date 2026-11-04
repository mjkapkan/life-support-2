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

# Stand-ins for the TL-WR842N v2's lights, which the controller drives as on
# the router (see leds.go): the files show what each light would do.
leds=laptop-data/fake-leds
for name in green:lan1 green:lan2 green:lan3 green:lan4 green:wan green:wlan green:usb green:qss; do
	mkdir -p "$leds/$name"
	[ -f "$leds/$name/trigger" ] || echo "none timer [switch0] netdev" >"$leds/$name/trigger"
	echo 255 >"$leds/$name/max_brightness"
	touch "$leds/$name/brightness" "$leds/$name/delay_on" "$leds/$name/delay_off"
done
export HEATING_LEDS_DIR="$PWD/$leds"

exec python3 -I soak/soak.py --run ./router-run.sh --config laptop.json --data laptop-data "$@"
