#!/bin/sh
# Runs the router's own build (linux/mips, big-endian, no FPU) on this PC under
# QEMU user-mode emulation, on one core like the router, against the real USB
# hardware. Arguments go to the program:
#
#   ./router-run.sh -list-ports
#   ./router-run.sh -check-bus -expect 5
#   ./router-run.sh -config laptop.json -data laptop-data
#
# Not emulated: the router's slower CPU, its total RAM (the Go memory limit
# from the config still applies) and OpenWrt's USB drivers.
set -e
cd "$(dirname "$0")"

qemu=$(command -v qemu-mips-static || true)
if [ -z "$qemu" ]; then
	cache=${XDG_CACHE_HOME:-$HOME/.cache}/heating
	qemu=$cache/qemu-mips-static
	if [ ! -x "$qemu" ]; then
		echo "Fetching qemu-mips-static from Ubuntu's qemu-user-static package (no root needed)..." >&2
		tmp=$(mktemp -d)
		(cd "$tmp" && apt-get download qemu-user-static >/dev/null && dpkg-deb -x qemu-user-static_*.deb x)
		mkdir -p "$cache"
		cp "$tmp/x/usr/bin/qemu-mips-static" "$qemu"
		rm -rf "$tmp"
	fi
fi

GOARCH=mips ./build.sh >/dev/null
pin=
if command -v taskset >/dev/null; then
	pin="taskset -c 0"
fi
GOMAXPROCS=1 exec $pin "$qemu" ./heating-mips "$@"
