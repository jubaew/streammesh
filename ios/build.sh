#!/bin/sh
# Builds ios/Mesh.xcframework on a Mac. Needs Xcode, Go 1.26+ and
#   go install golang.org/x/mobile/cmd/gomobile@latest && gomobile init
set -eu
cd "$(dirname "$0")/.."
gomobile bind -target=ios/arm64,iossimulator/arm64 -iosversion=15.0 -ldflags='-s -w' -o ios/Mesh.xcframework ./mesh
echo "ios/Mesh.xcframework"
