#!/bin/sh
# Test the real hardware on a Linux PC before it goes to the router: the USB
# hub, the 1-Wire adapter with its sensors and the Zigbee stick, wired exactly
# as they will be on the router. Every step runs the router's own build under
# emulation (router-run.sh), on one core like the router.
#
#   ./laptop-test.sh
#   SENSORS=6 ONEWIRE_PORT=/dev/serial/by-id/... ./laptop-test.sh
#
# SENSORS makes the bus check fail if fewer sensors answer. Set ONEWIRE_PORT
# or ZIGBEE_PORT when other USB serial devices are plugged in (an ESP32 board,
# say): the controller will not guess between them.
set -e
cd "$(dirname "$0")"

echo "== USB serial ports"
./router-run.sh -list-ports || true

echo
echo "== 1-Wire bus (30 rounds, about a minute)"
./router-run.sh -check-bus -port "${ONEWIRE_PORT:-auto}" -expect "${SENSORS:-0}" || true

echo
echo "== Zigbee stick (read only)"
./router-run.sh -check-stick -port "${ZIGBEE_PORT:-auto}" || true

if [ ! -f laptop.json ]; then
	printf '{\n  "listen": "127.0.0.1:8080",\n  "onewire_port": "%s",\n  "zigbee_port": "%s"\n}\n' \
		"${ONEWIRE_PORT:-auto}" "${ZIGBEE_PORT:-auto}" >laptop.json
fi

echo
echo "The controller forms a Zigbee network on the stick the first time, and"
echo "switches any plug you assign to a pump. Its settings go to laptop.json."
printf "Start it now? [y/N] "
read -r answer
case "$answer" in
y | Y) ;;
*) exit 0 ;;
esac
echo "Open http://localhost:8080 . Ctrl+C stops it; the plugs keep their state."
exec ./router-run.sh -config laptop.json -data laptop-data
