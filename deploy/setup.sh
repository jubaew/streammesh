#!/bin/sh
# Sets up a StreamMesh test server with a generated test picture on Ubuntu 24.04
# or Debian 12 and later. Run it on a server of its own:
#
#	sudo sh deploy/setup.sh tv.example.com
#
# It installs Caddy (HTTPS), FFmpeg and Python, puts the plugin in
# /opt/streammesh and starts two services. Running it again updates the program
# and keeps the configuration and the devices.
#
# STREAMMESH_TLS=internal uses a certificate that only this machine trusts. That
# is for automatic tests, phones do not accept it.
set -eu
version=1.0.0
sum_amd64=40b64da29c57f8a4c1b1b0cfc0d87116de5a1b69ab18c8c4b3ec32f92c7f4137
sum_arm64=5d4d4c21fe76e1600e52a1e212bc928def32f3a59f6dfd4ed5e7abf773bc2f5e

fail() { echo "$*" >&2; exit 1; }
here=$(cd "$(dirname "$0")" && pwd)
domain=${1:-}
tls=${STREAMMESH_TLS:-public}

echo "$domain" | grep -qE '^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z][a-z0-9-]*$' ||
	fail "usage: sudo sh deploy/setup.sh tv.example.com   (a domain in lower case, not an IP address)"
[ "$(id -u)" = 0 ] || fail "Run this with sudo."
command -v apt-get >/dev/null && command -v systemctl >/dev/null ||
	fail "This script is for Ubuntu 24.04 or Debian 12 and later. On other systems follow the manual steps in docs/server-setup.en.md."
case $(uname -m) in
x86_64) arch=amd64 sum=$sum_amd64 ;;
aarch64) arch=arm64 sum=$sum_arm64 ;;
*) fail "There is no compiled plugin for $(uname -m)." ;;
esac
# Never push another web server aside.
busy=$(ss -Hltnp '( sport = :80 or sport = :443 )' | grep -v '"caddy"' || true)
[ -z "$busy" ] || fail "Another program uses port 80 or 443. Use a server of its own for the test:
$busy"

echo "== Installing Caddy, FFmpeg and Python"
export DEBIAN_FRONTEND=noninteractive
apt-get update -q
apt-get install -qy ca-certificates curl ffmpeg python3
command -v caddy >/dev/null || apt-get install -qy caddy ||
	fail "This system has no Caddy package. Install it as described on https://caddyserver.com/docs/install and run this again."

echo "== Installing the plugin $version ($arch)"
name=streammesh-$version-linux-$arch
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
curl -fsSL --retry 3 -o "$work/plugin.tar.gz" "https://github.com/jubaew/streammesh/releases/download/v$version/$name.tar.gz"
echo "$sum  $work/plugin.tar.gz" | sha256sum -c --quiet || fail "The download is damaged. Run this again."
tar xzf "$work/plugin.tar.gz" -C "$work"
id streammesh >/dev/null 2>&1 || useradd --system --home-dir /var/lib/streammesh --shell /usr/sbin/nologin streammesh
install -d /opt/streammesh /etc/streammesh
install -d -o streammesh -g streammesh -m 750 /var/lib/streammesh
install -m 755 "$work/$name/libstreammesh.so" /opt/streammesh/libstreammesh.so.new
mv /opt/streammesh/libstreammesh.so.new /opt/streammesh/libstreammesh.so
install -m 644 "$here/server.py" /opt/streammesh/server.py
install -m 755 "$here/streammesh-device" /usr/local/bin/streammesh-device
install -m 644 "$here/streammesh.service" "$here/streammesh-test.service" /etc/systemd/system/

if [ ! -e /etc/streammesh/config.json ]; then
	secret=$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')
	(umask 077 && sed -e "s/DOMAIN/$domain/g" -e "s/SECRET/$secret/" "$here/config.json" > /etc/streammesh/config.json)
	chown root:streammesh /etc/streammesh/config.json
	chmod 640 /etc/streammesh/config.json
fi

echo "== Setting up HTTPS for $domain"
sed "s/DOMAIN/$domain/" "$here/streammesh.caddy" > /etc/caddy/streammesh.caddy
[ "$tls" != internal ] || sed -i 's/^\([^\t#].*{\)$/\1\n\ttls internal/' /etc/caddy/streammesh.caddy
grep -qx 'import streammesh.caddy' /etc/caddy/Caddyfile || printf '\nimport streammesh.caddy\n' >> /etc/caddy/Caddyfile
caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >"$work/caddy.log" 2>&1 || fail "$(cat "$work/caddy.log")"
if command -v ufw >/dev/null && ufw status | grep -q '^Status: active'; then
	echo "Opening TCP 80 and 443 and UDP 3478 in ufw"
	for port in 80/tcp 443/tcp 3478/udp; do ufw allow "$port" >/dev/null; done
fi

systemctl daemon-reload
systemctl enable -q caddy streammesh streammesh-test
systemctl restart streammesh-test streammesh
systemctl reload-or-restart caddy

echo "== Waiting for the certificate"
check="curl -fsS -m 10 -o /dev/null"
[ "$tls" != internal ] || check="$check -k"
try=0
until $check "https://$domain/client/ios" 2>"$work/error"; do
	try=$((try + 1))
	if [ $try -ge 24 ]; then
		cat "$work/error" >&2
		systemctl is-active -q streammesh || journalctl -u streammesh -n 20 --no-pager >&2
		fail "https://$domain does not answer yet. Usual reasons:
- the A record of $domain does not point to this server
- the provider's firewall blocks TCP 80 or 443
Correct that and run this again. Details: journalctl -u caddy -n 50"
	fi
	sleep 5
done
cat <<T

Ready. The test channel is

	rtmp://$domain:443/DEVICE/101

Allow a device:     sudo streammesh-device allow DEVICE
See what happens:   journalctl -u streammesh -f
Sharing between networks also needs UDP 3478 open in the provider's firewall.
T
