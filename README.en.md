# StreamMesh

StreamMesh is a live streaming protocol with peer-to-peer delivery. Viewers of a channel send segments to each other, so the server carries only part of the traffic. Whatever a peer cannot deliver, or delivers damaged, is fetched from the server without interrupting playback.

[简体中文](README.md) · [繁體中文](README.zh-Hant.md) · [Protocol (Chinese)](PROTOCOL.md)

| Directory | Contents |
|---|---|
| `plugin/` | **Linux server plugin**: `libstreammesh.so` with a C header, loadable from C/C++, Python, PHP, Node and others |
| `server/` | The same server as a Go package |
| `android/`, `ios/` | SDKs for Android (API 24+) and iOS (15+) |
| `mesh/` | The playback engine shared by both |
| `examples/` | Host programs, a test player for computers and an end-to-end check |
| `deploy/` | Sets up a test server with one command |

The plugin has no admin pages, stores no user data and contains no channels. Your own system decides who may watch, through a callback.

> **Status: 1.0.0, not yet tested on real phones.** Automated tests cover loading the plugin, playback and sharing on one machine. Phones, network changes and sharing across networks are not verified yet. Test reports are welcome.

**[Download the compiled plugin and SDKs](https://github.com/jubaew/streammesh/releases)**, or build them yourself as described below.

Want to try it first? **[Set up a test server](docs/server-setup.en.md)** with one command and check playback and sharing on a computer.

## Server

```sh
go build -buildmode=c-shared -trimpath -ldflags='-s -w' -o build/libstreammesh.so ./plugin   # Go 1.26+, gcc
cc -I plugin examples/host.c -o host && ./host build/libstreammesh.so examples/config.json
python3 examples/host.py build/libstreammesh.so examples/config.json
```

`plugin/streammesh.h` documents the C interface and `server/config.go` every configuration field.

- **HTTPS is required.** Put a reverse proxy with a publicly trusted certificate in front (WebSocket allowed, mounted at the root of the host name), or set `cert` and `key`.
- **Set `stun` and `stun_listen`** to connect viewers across networks. Without STUN only viewers in one local network or with IPv6 exchange segments.
- **Load the library after `fork()`.**
- The channel source is a plain HLS playlist with MPEG-TS segments, or segments you push with `sm_push`.

## SDKs

`android/build.sh` creates `mesh.aar`, `ios/build.sh` creates `Mesh.xcframework` (on a Mac). Both install the right `gomobile` into `build/bin` themselves. Add the result and the wrapper sources to your app.

```java
StreamPlayer player = new StreamPlayer(videoView, address, userAgreedToShare);
```
```swift
let player = try StreamPlayer(address: address, sharing: userAgreedToShare)
```

## Privacy

With sharing on, viewers of a channel can see each other's IP address and use upload traffic. Ask for consent before passing `sharing: true`. With `false` the SDK never contacts other viewers.

Only stream content that you own or have licensed.

## Contact

- Questions, bug reports and ideas: open an [issue](https://github.com/jubaew/streammesh/issues), so that others find the answer too
- Email: [jubaewhite@gmail.com](mailto:jubaewhite@gmail.com)
- Report security problems by email, not in public

## License

[Apache License 2.0](LICENSE). Keep [NOTICE](NOTICE) and the license file when you redistribute. Third-party licenses are in [NOTICES.txt](NOTICES.txt).
