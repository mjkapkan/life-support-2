#!/bin/sh
# Runs the router's own build (linux/mips, big-endian, no FPU) on this PC under
# QEMU user-mode emulation, driving the real USB stick and 1-Wire adapter, on
# one core with the router's 16 MB memory limit, and soak-tests it: soak.py
# samples memory, goroutines, open files and data size, and reports the trend.
#
#   soak/router-emulator.sh               run until Ctrl+C
#   soak/router-emulator.sh --hours 12    stop by itself after 12 hours
#
# It uses laptop.json and laptop-data/ like laptop-test.sh, so the paired plugs
# and sensors are the same. Stop any other controller using the ports first.
set -e
cd "$(dirname "$0")/.."

qemu=$(command -v qemu-mips-static || true)
if [ -z "$qemu" ]; then
	cache=${XDG_CACHE_HOME:-$HOME/.cache}/heating
	qemu=$cache/qemu-mips-static
	if [ ! -x "$qemu" ]; then
		echo "Fetching qemu-mips-static from Ubuntu's qemu-user-static package (no root needed)..."
		tmp=$(mktemp -d)
		(cd "$tmp" && apt-get download qemu-user-static >/dev/null && dpkg-deb -x qemu-user-static_*.deb x)
		mkdir -p "$cache"
		cp "$tmp/x/usr/bin/qemu-mips-static" "$qemu"
		rm -rf "$tmp"
	fi
fi

GOARCH=mips ./build.sh >/dev/null
exec python3 -I soak/soak.py --qemu "$qemu" --binary ./heating-mips --config laptop.json --data laptop-data "$@"
