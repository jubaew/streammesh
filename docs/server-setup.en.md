# Set up a test server

[简体中文](server-setup.md) · [繁體中文](server-setup.zh-Hant.md) · [Back to the README](../README.en.md)

One command installs a StreamMesh test server with HTTPS, its own STUN and a generated test picture. You need neither a live source nor an app: a computer is enough to check playback and sharing.

## What you need

- A cloud server **of its own**: Ubuntu 24.04 or Debian 12 and later, with a public IPv4 address; 1 core and 1 GB are enough. Do not use a machine that already runs a website or another service
- A domain such as `tv.example.com`. An IP address alone does not work
- SSH access with `sudo`

## 1. Domain and ports

Create an **A record** that points `tv.example.com` to the IPv4 address of the server. With Cloudflare, switch its proxy off (grey cloud), because it does not forward the UDP that STUN needs.

Open these ports in the provider's firewall or security group:

| Port | Used for |
|---|---|
| TCP 80 | Getting the HTTPS certificate |
| TCP 443 | Playback and signaling |
| UDP 3478 | STUN, for sharing between networks |

## 2. Install

On the server, with your own domain:

```sh
sudo apt-get update && sudo apt-get install -y git
git clone https://github.com/jubaew/streammesh
cd streammesh
sudo sh deploy/setup.sh tv.example.com
```

`Ready.` means that it works. If something fails, the script names the usual reasons; correct them and run the same command again. Running it again updates the program and keeps your configuration and devices.

## 3. Test playback on a computer

On **your own computer** (Windows, Mac or Linux) install [Go](https://go.dev/dl/) 1.26 or later, Git and [VLC](https://www.videolan.org/), then run:

```sh
git clone https://github.com/jubaew/streammesh
cd streammesh
go run ./examples/play -share rtmp://tv.example.com:443/pc-1/101
```

`pc-1` is the device number. Choose any, with letters, digits, `-` and `_`. `101` is the number of the test channel.

The first time it says that the device is not let in yet. Run this **on the server**:

```sh
sudo streammesh-device allow pc-1
```

After a few seconds the computer shows an address `http://127.0.0.1:...`. In VLC choose "Open Network Stream" and paste it to see the test picture.

## 4. Test sharing between viewers

Repeat step 3 on a second computer with another device number such as `pc-2`, and play on both at once. Every 3 seconds you see:

```
viewers connected: 1, from viewers: 2855 KB, from the server: 402 KB, sent: 0 KB
```

| Text | Meaning |
|---|---|
| `viewers connected` | Connections to other viewers. Anything but 0 means that sharing works |
| `from viewers` | Received from other viewers. It can stay 0 on the computer that came first, because that one supplies the others |
| `from the server` | Downloaded from the server |
| `sent` | Sent to other viewers |

Test in this order:

1. Both in the same Wi-Fi
2. One in Wi-Fi, the other through a phone's hotspot: sharing between networks
3. Move one to another network while it plays, and see whether it continues

Some networks, among them certain mobile and company networks, do not let devices connect to each other. Then `viewers connected` stays 0 and playback continues from the server.

## 5. Test on phones

Add the [Android or iOS SDK](https://github.com/jubaew/streammesh/releases) to your app as described in the [README](../README.en.md). The address is:

```
rtmp://tv.example.com:443/DEVICE/101
```

Get the device number from `ChannelList.deviceID(context)` on Android or `MeshChannel.deviceID()` on iOS, and allow it on the server with `streammesh-device allow`.

Please test playback, sharing and changing networks in Wi-Fi and on mobile data, and tell us the phone model, system version and result in an [issue](https://github.com/jubaew/streammesh/issues).

## Everyday commands

```sh
sudo streammesh-device list             # show the devices
sudo streammesh-device allow DEVICE
sudo streammesh-device reset DEVICE     # accept a new key after reinstalling
sudo streammesh-device remove DEVICE    # takes effect within 10 minutes

journalctl -u streammesh -f             # follow devices and traffic
sudo systemctl restart streammesh       # after changing the configuration
```

The server remembers the key of a device when it connects for the first time. From then on nobody else can use its number.

### Use your own source

Edit `/etc/streammesh/config.json`: set `source` to your HLS address (MPEG-TS segments, not encrypted), add channels if you like, and restart `streammesh`. `server/config.go` describes every field. When you no longer need the test picture:

```sh
sudo systemctl disable --now streammesh-test
```

Only use content that you own or have licensed.

## Troubleshooting

| What you see | What to do |
|---|---|
| `does not answer yet` | Check that the A record points to this server and that TCP 80 and 443 are open, then read `journalctl -u caddy -n 50` |
| `Another program uses port 80 or 443` | A website already runs on this machine. Use a server of its own |
| The computer keeps `Trying again` | Read `journalctl -u streammesh -n 20`: run `allow` for a device that is not allowed, `reset` after `another key` |
| No device appears in the log | The request does not reach the server: check the domain in the address, and `:443` must be there |
| Playback works, sharing between networks does not | Check that UDP 3478 is open and that you passed `-share` |
| The log says `waiting for the source` | Read `systemctl status streammesh-test`, or check your own source |

## What the script does

1. Installs Caddy, FFmpeg, Python and curl with apt
2. Downloads the plugin from the releases, checks its SHA-256 and puts it in `/opt/streammesh`
3. Creates the system user `streammesh`, which runs the services
4. Writes `/etc/streammesh/config.json` with a random signing secret
5. Adds one line to `/etc/caddy/Caddyfile`; Caddy gets and renews the HTTPS certificate
6. Starts `streammesh` (the plugin) and `streammesh-test` (the test picture)
7. Opens the three ports above if the ufw firewall is active

On other Linux systems, use the files in [`deploy/`](../deploy) to do these steps by hand.

## Uninstall

```sh
sudo systemctl disable --now streammesh streammesh-test
sudo sed -i '/^import streammesh.caddy$/d' /etc/caddy/Caddyfile
sudo rm -rf /opt/streammesh /etc/streammesh /var/lib/streammesh /etc/caddy/streammesh.caddy \
  /etc/systemd/system/streammesh.service /etc/systemd/system/streammesh-test.service /usr/local/bin/streammesh-device
sudo systemctl daemon-reload
sudo systemctl restart caddy
sudo userdel streammesh
```
