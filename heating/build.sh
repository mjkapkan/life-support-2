#!/bin/sh
# Build for the TL-WR842N v2 (Atheros AR9341: MIPS 32-bit big-endian, no FPU).
# Pass GOARCH=mipsle for little-endian routers (MT7621, most Ramips boards).
set -e
cd "$(dirname "$0")"
: "${GOARCH:=mips}"
CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" GOMIPS=softfloat \
	go build -trimpath -ldflags="-s -w" -o heating-mips.tmp .
# Replace by rename: a copy already running under QEMU (a soak test) has the
# old file mapped, and overwriting it in place would crash it.
mv heating-mips.tmp heating-mips
ls -l heating-mips
[ -f cloud/project.json ] || echo "note: no cloud/project.json, so this build has no remote access (see Remote access in the README)"
# No UPX: a compressed binary is unpacked into RAM, which this router has
# least of; uncompressed, its code pages load from the USB stick on demand.
