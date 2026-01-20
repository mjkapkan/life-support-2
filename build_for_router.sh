#!/bin/bash

# Configuration for TP-Link TL-WR842N/ND v2 (Atheros AR9341)
# Architecture: MIPS (Big Endian)
# FPU: None (Softfloat required)

APP_NAME="temp-monitor"
DATE_TAG=$(date +'%Y-%m-%d_%H%M')
BUILD_DIR="build_${DATE_TAG}"

echo "🚀 Starting build for OpenWrt (MIPS Big Endian)..."

# 1. Compile the Go binary
# GOOS=linux       : Target OS is Linux
# GOARCH=mips      : Target Architecture is MIPS (Big Endian)
# GOMIPS=softfloat : Use software floating point (Router has no FPU)
# -ldflags="-s -w" : Strip debug info to save space
GOOS=linux GOARCH=mips GOMIPS=softfloat go build -ldflags="-s -w" -o $APP_NAME main.go

if [ $? -eq 0 ]; then
    echo "✅ Compilation successful!"

    # 2. Create the build folder
    echo "📂 Creating directory: $BUILD_DIR"
    mkdir -p "$BUILD_DIR"

    # 3. Copy files
    # Move binary
    mv $APP_NAME "$BUILD_DIR/"
    # Copy static assets folder
    if [ -d "static" ]; then
        cp -r static "$BUILD_DIR/"
        echo "📦 Copied 'static' folder."
    else
        echo "⚠️ Warning: 'static' folder not found! Frontend will be missing."
    fi

    echo ""
    echo "🎉 Build Complete!"
    echo "-----------------------------------------------------"
    echo "Location:  ./$BUILD_DIR"
    echo "Contents:  $(ls $BUILD_DIR | xargs)"
    echo "Size:      $(du -sh $BUILD_DIR | cut -f1)"
    echo "-----------------------------------------------------"
    echo "👉 Action: Copy the CONTENTS of '$BUILD_DIR' to your USB drive folder."
else
    echo "❌ Build failed."
    exit 1
fi