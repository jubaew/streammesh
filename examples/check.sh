#!/bin/sh
# Plays a generated test picture through the plugin, once with the C host and
# once with the Python host. Needs go, cc, python3, openssl and ffmpeg.
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d)
pids=
trap 'kill $pids 2>/dev/null || true; rm -rf "$work"' EXIT
mkdir -p build
go build -buildmode=c-shared -o "$work/libstreammesh.so" ./plugin
cc -Wall -Wextra -I plugin examples/host.c -o "$work/host"
go test -race -c -o "$work/mesh.test" ./mesh
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -subj /CN=tv.example.com \
	-keyout "$work/key.pem" -out "$work/cert.pem" 2>/dev/null
mkdir "$work/hls"
ffmpeg -v error -re -f lavfi -i testsrc2=size=640x360:rate=25 -f lavfi -i sine=frequency=440 \
	-c:v libx264 -preset veryfast -b:v 1500k -g 50 -keyint_min 50 -sc_threshold 0 -c:a aac \
	-f hls -hls_time 2 -hls_list_size 6 -hls_flags delete_segments "$work/hls/live.m3u8" &
pids="$pids $!"
sleep 7
port=18443
for kind in c python; do
	port=$((port + 1))
	cat > "$work/config.json" <<J
{"listen":"127.0.0.1:$port","cert":"$work/cert.pem","key":"$work/key.pem",
 "channels":[{"number":101,"name":"Test","source":"$work/hls/live.m3u8"}]}
J
	if [ $kind = c ]; then
		"$work/host" "$work/libstreammesh.so" "$work/config.json" > "$work/$kind.log" 2>&1 &
		stranger=allow
	else
		python3 examples/host.py "$work/libstreammesh.so" "$work/config.json" > "$work/$kind.log" 2>&1 &
		stranger=deny
	fi
	host=$!
	pids="$pids $host"
	sleep 3
	echo "== $kind host"
	(cd mesh && STREAMMESH_TEST=127.0.0.1:$port STREAMMESH_STRANGER=$stranger "$work/mesh.test" -test.v -test.run TestPlugin) || { cat "$work/$kind.log"; exit 1; }
	kill -TERM $host
	wait $host || { echo "$kind host did not stop cleanly"; cat "$work/$kind.log"; exit 1; }
	tail -n 2 "$work/$kind.log"
done
echo "all good"
