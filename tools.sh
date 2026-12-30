# Read by ios/build.sh and android/build.sh: finds Go and installs gomobile into
# build/bin, in the version that go.mod names.
export PATH="$PATH:/opt/homebrew/bin:/usr/local/go/bin:/usr/local/bin"
if ! command -v go >/dev/null; then
	echo "Go is not installed. Get it from https://go.dev/dl/ and run this again." >&2
	exit 1
fi

# Downloads are repeated when the connection drops, other errors stop at once.
online() {
	try=1
	while ! "$@" 2>build/step.log; do
		cat build/step.log >&2
		if [ $try -ge 4 ] || ! grep -qiE 'stream error|INTERNAL_ERROR|time(d )?out|connection re|dial tcp|EOF|no such host|TLS handshake|GOAWAY| 50[0-9]' build/step.log; then
			return 1
		fi
		try=$((try + 1))
		echo "Connection lost, attempt $try" >&2
		export GODEBUG=http2client=0
		sleep 3
	done
}

mkdir -p build/bin
echo "Downloading modules"
online go mod download
GOBIN="$PWD/build/bin"
export GOBIN PATH="$GOBIN:$PATH"
mobile=$(sed -n 's#^[[:space:]]*golang.org/x/mobile \([^ ]*\).*#\1#p' go.mod)
if [ "$(cat build/bin/version 2>/dev/null)" != "$mobile" ]; then
	echo "Installing gomobile $mobile"
	online go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
	echo "$mobile" > build/bin/version
fi
