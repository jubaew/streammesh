#!/bin/sh
# Builds android/mesh.aar. Needs Go 1.26+, JDK 17, Android SDK 34, NDK r27c and
#   go install golang.org/x/mobile/cmd/gomobile@latest && gomobile init
set -eu
cd "$(dirname "$0")/.."
gomobile bind -target=android/arm64,android/arm -androidapi 24 -ldflags='-s -w -checklinkname=0' -o android/mesh.aar ./mesh
echo "android/mesh.aar"
