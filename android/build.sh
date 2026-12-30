#!/bin/sh
# Builds android/mesh.aar. Needs Go 1.26+, JDK 17, Android SDK 34 and NDK r27c.
set -eu
cd "$(dirname "$0")/.."
. ./tools.sh
if [ -z "${ANDROID_HOME:-}" ]; then
	for sdk in "$HOME/Library/Android/sdk" "$HOME/Android/Sdk"; do
		if [ -d "$sdk" ]; then export ANDROID_HOME="$sdk"; fi
	done
fi
if [ -z "${ANDROID_HOME:-}" ]; then
	echo "Android SDK not found. Install Android Studio, or set ANDROID_HOME." >&2
	exit 1
fi
if [ -z "${ANDROID_NDK_HOME:-}" ] && ! ls "$ANDROID_HOME"/ndk/*/source.properties >/dev/null 2>&1; then
	echo "Android NDK not found. In Android Studio: SDK Manager, SDK Tools, NDK (Side by side), version 27.2." >&2
	exit 1
fi
if ! javac -version >/dev/null 2>&1; then
	for jdk in "/Applications/Android Studio.app/Contents/jbr/Contents/Home"; do
		if [ -x "$jdk/bin/javac" ]; then export JAVA_HOME="$jdk" PATH="$jdk/bin:$PATH"; fi
	done
fi
if ! javac -version >/dev/null 2>&1; then
	echo "JDK 17 not found." >&2
	exit 1
fi
echo "Building, this takes a few minutes"
gomobile bind -target=android/arm64,android/arm -androidapi 24 -ldflags='-s -w -checklinkname=0' -o android/mesh.aar ./mesh
echo "Done: android/mesh.aar"
