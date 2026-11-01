#!/bin/sh
# Build for the TL-WR842N v2 (Atheros AR9341: MIPS 32-bit big-endian, no FPU).
# Pass GOARCH=mipsle for little-endian routers (MT7621, most Ramips boards).
set -e
cd "$(dirname "$0")"
: "${GOARCH:=mips}"
CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" GOMIPS=softfloat \
	go build -trimpath -ldflags="-s -w" -o heating-mips .
ls -l heating-mips
# No UPX: a compressed binary is unpacked into RAM, which this router has
# least of; uncompressed, its code pages load from the USB stick on demand.
