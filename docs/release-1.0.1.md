安全修复，**建议所有运行服务端插件的人更新**。

Security fix. **Everyone who runs the server plugin should update.**

**修复 Fixed**

- 取消一台设备的授权后，改过的客户端可以不再续票，只保留信令连接，继续从其他观看者那里收到画面。现在信令和互传会随播放票据一起结束，默认最长 10 分钟。正常的 SDK 不受影响。
- After a device lost its permission, a modified client could stop renewing its ticket, keep only the signaling connection and go on receiving the channel from other viewers. Signaling and sharing now end with the playback ticket, by default within 10 minutes. The regular SDK is not affected.

**更改 Changed**

- 一键搭建的测试服务器默认限制每台设备同时只能播放一路（`max_per_device: 1`）。已经装好的服务器请自己在 `/etc/streammesh/config.json` 里加上这一项。
- Test servers set up with the script now allow one session per device (`max_per_device: 1`). On an existing server, add it to `/etc/streammesh/config.json` yourself.

**怎么更新 How to update**

- 服务端：用新的 `libstreammesh.so` 替换旧文件，然后重启你的程序。接口和配置没有变化。
- Server: replace `libstreammesh.so` and restart your program. The interface and the configuration are the same.
- Android 和 iOS SDK 的代码没有变化，不需要更新。这一页暂时没有 iOS 包时，请使用 [1.0.0](https://github.com/jubaew/streammesh/releases/tag/v1.0.0) 的。
- The Android and iOS SDKs did not change, there is no need to update them. While this page has no iOS package, use the one from [1.0.0](https://github.com/jubaew/streammesh/releases/tag/v1.0.0).

**仍未经过真机测试。** 手机真机、换网络和跨网络互传还没有验证。

**Still not tested on real phones.** Phones, network changes and sharing across networks are not verified yet.

问题反馈请开 [Issue](https://github.com/jubaew/streammesh/issues)。Feedback: open an [issue](https://github.com/jubaew/streammesh/issues).
