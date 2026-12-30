第一个公开版本。StreamMesh 用 P2P 方式传输直播：观看同一频道的人互相传送分片，服务器只供一部分流量。

First public release. StreamMesh streams live video peer to peer: viewers of a channel send segments to each other, so the server carries only part of the traffic.

| 下载 Download | 内容 Contents |
|---|---|
| `linux-amd64` / `linux-arm64` | `libstreammesh.so`、C 头文件和示例 · plugin, C header and examples. Ubuntu 22.04+, Debian 12+ |
| `android` | `mesh.aar` 和 Java 封装 · with the Java wrapper. Android 7.0+ (arm64-v8a, armeabi-v7a) |
| `ios` | `Mesh.xcframework` 和 Swift 封装 · with the Swift wrapper. iOS 15+ (arm64 device and simulator) |
| `source` | 全部源代码 · complete source code |

接入方法见各包内的 `README.md`。
Each package contains `README.en.md` with instructions.

**尚未经过真机测试。** 自动测试已覆盖插件加载、播放和同一台机器上的互传；手机真机、换网络和跨网络互传还没有验证。

**Not yet tested on real phones.** Automated tests cover loading the plugin, playback and sharing on one machine. Phones, network changes and sharing across networks are not verified yet.

问题反馈请开 [Issue](https://github.com/jubaew/streammesh/issues)，其他联系方式见 [README](https://github.com/jubaew/streammesh#readme)。
Feedback: open an [issue](https://github.com/jubaew/streammesh/issues). Other contact details are in the [README](https://github.com/jubaew/streammesh/blob/main/README.en.md#contact).
