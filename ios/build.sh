#!/bin/sh
# Builds ios/Mesh.xcframework on a Mac. Needs Go 1.26+ and Xcode.
set -eu
cd "$(dirname "$0")/.."
. ./tools.sh
if ! xcrun --sdk iphoneos --show-sdk-path >/dev/null 2>&1; then
	# Only the command line tools are selected: use Xcode for this build.
	xcode=$(ls -d /Applications/Xcode*.app 2>/dev/null | head -n 1)
	if [ -z "$xcode" ]; then
		echo "Xcode is not installed." >&2
		exit 1
	fi
	export DEVELOPER_DIR="$xcode/Contents/Developer"
fi
echo "Building, this takes a few minutes"
gomobile bind -target=ios/arm64,iossimulator/arm64 -iosversion=15.0 -ldflags='-s -w' -o ios/Mesh.xcframework ./mesh
echo "Done: ios/Mesh.xcframework"
