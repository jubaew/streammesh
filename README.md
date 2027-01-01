# StreamMesh

StreamMesh 是一种用 P2P 方式传输的直播流媒体播放协议。观看同一频道的人互相传送分片，服务器只供一部分流量；取不到或校验不对时，自动回到服务器下载，播放不中断。

[繁體中文](README.zh-Hant.md) · [English](README.en.md) · [协议说明](PROTOCOL.md)

| 目录 | 内容 |
|---|---|
| `plugin/` | **Linux 服务端插件**：`libstreammesh.so` 和 C 头文件，C/C++、Python、PHP、Node 等都能加载 |
| `server/` | 同一份服务端代码，Go 项目可以直接引用 |
| `android/` | Android SDK（API 24+） |
| `ios/` | iOS SDK（iOS 15+） |
| `mesh/` | 两个平台共用的播放引擎 |
| `examples/` | 接入示例、电脑测试播放器和完整测试脚本 |
| `deploy/` | 一条命令搭建测试服务器 |

插件没有管理页面，不保存用户数据，也不内置任何频道。谁能看由你的系统通过回调决定。

> **当前状态：1.0.1，尚未经过真机测试。** 自动测试已覆盖插件加载、播放和同一台机器上的互传；手机真机、换网络和跨网络互传还没有验证。欢迎反馈测试结果。

**[下载编译好的插件和 SDK](https://github.com/jubaew/streammesh/releases)**，或按下面的步骤自己编译。

想先试一试？按照**[搭建测试服务器](docs/server-setup.md)**，一条命令装好，用电脑就能测试播放和互传。

## 工作方式

```
直播源 (HLS) ──► 你的程序 + libstreammesh.so ──► 第一个观看者 ◄──► 其他观看者
                        │                              WebRTC 互传分片
                        └── 回调：这台设备能看吗？
```

- 分片以 SHA-256 命名，收到后逐片校验，别的观看者改不了内容。
- 设备用本机生成的 P-256 私钥签名，光知道设备号不能冒用。
- 播放票据绑定设备和会话，单独复制链接不能播放。
- 每人最多连接 4 个观看者。

## 服务端：3 步接入

### 1. 编译

需要 Go 1.26+ 和 gcc：

```sh
go build -buildmode=c-shared -trimpath -ldflags='-s -w' -o build/libstreammesh.so ./plugin
```

在哪个系统上编译，就要求运行系统的 glibc 不低于它。请在目标系统或更旧的系统上编译。

### 2. 准备直播源

任何能输出普通 HLS（MPEG-TS 分片）的工具都可以，例如 FFmpeg：

```sh
ffmpeg -re -i 输入 -c:v libx264 -g 50 -keyint_min 50 -sc_threshold 0 -c:a aac \
  -f hls -hls_time 2 -hls_list_size 6 -hls_flags delete_segments /var/lib/streammesh/live.m3u8
```

也可以不用文件，直接调用 `sm_push` 推送分片。

### 3. 加载插件

C：

```c
#include "streammesh.h"

static int authorize(void *user, const char *request) {
    /* request: {"device":"...","fingerprint":"...","ip":"...","channel":101,...} */
    return my_user_can_watch(request) ? SM_ALLOW : SM_DENY;
}

int64_t server = sm_open(
    "{\"listen\":\"127.0.0.1:8090\",\"ip_header\":\"X-Real-IP\","
    "\"channels\":[{\"number\":101,\"name\":\"测试\",\"source\":\"/var/lib/streammesh/live.m3u8\"}]}",
    authorize, NULL);
```

现成的示例：

```sh
cc -I plugin examples/host.c -o host && ./host build/libstreammesh.so examples/config.json
python3 examples/host.py build/libstreammesh.so examples/config.json
go run ./examples/go
```

SDK 只连接 HTTPS，证书必须受系统信任。最简单的办法是在前面放一个 Caddy：

```
tv.example.com {
    reverse_proxy 127.0.0.1:8090 {
        header_up X-Real-IP {remote_host}
    }
}
```

插件要放在域名的根路径，反向代理要允许 WebSocket。也可以不用代理，在配置里填 `cert` 和 `key`。

### 插件接口

| 函数 | 作用 |
|---|---|
| `sm_open` | 按 JSON 配置启动，返回句柄；失败返回 0 |
| `sm_channel` / `sm_remove` | 运行中增加、修改、删除频道 |
| `sm_push` | 推送一个 TS 分片（以关键帧开头，最大 8 MiB） |
| `sm_stats` | 各频道的观看人数、连接数和流量，JSON |
| `sm_close` | 停止 |
| `sm_error` / `sm_free` / `sm_version` | 错误文字、释放字符串、版本 |

所有函数都可以在任意线程调用。**必须在 `fork()` 之后再加载**，PHP-FPM、gunicorn 之类的多进程程序要在子进程里加载，或单独跑一个进程。

### 配置

| 字段 | 默认 | 说明 |
|---|---|---|
| `listen` | 必填 | 监听地址，如 `127.0.0.1:8090` |
| `cert` `key` | 空 | 直接提供 HTTPS 时填写 |
| `media_host` | 与请求相同 | 播放走另一个域名时填写 |
| `secret` | 随机 | 票据签名密钥，至少 16 个字符；多台服务器共用一个域名时要相同 |
| `allow_all` | `false` | 不提供回调时必须设为 `true`，表示任何人都能看 |
| `ticket_seconds` | `600` | 票据有效期，180–86400；续票时会再次调用回调 |
| `max_per_device` | `0` | 每台设备同时播放数，0 为不限 |
| `ip_header` | 空 | 从哪个请求头读取真实 IP，只相信来自本机或内网的连接 |
| `bind_ip` | `false` | 票据只对申请时的 IP 有效 |
| `window` | `6` | 播放清单里的分片数，3–10 |
| `stun` | 空 | 发给观看者的 STUN 地址，如 `stun:tv.example.com:3478` |
| `stun_listen` | 空 | 内置 STUN 的 UDP 监听地址，如 `:3478` |
| `policy` | 见示例 | 是否互传、上传上限、播放器缓冲 |
| `channels` | 空 | `number` `name` `group` `logo` `source` |

**不配置 STUN 时，只有同一局域网或都有 IPv6 的观看者能互传**，其他人仍从服务器正常播放。要跨网络互传，请设置 `stun_listen` 和 `stun`，并放行该 UDP 端口。

`upload_kbps` 不要设得太低。一个分片要在 0.75 秒内传完才有用：2 秒、3 Mbps 的分片需要约 8 Mbps 的上传。

## Android

```sh
sh android/build.sh        # 生成 android/mesh.aar，需要 Go、JDK 17、SDK 34、NDK r27c
```

把 `mesh.aar` 和 `android/src/` 加进项目，合并 `consumer-rules.pro` 和 `network_security_config.xml`，并声明权限 `INTERNET`、`ACCESS_NETWORK_STATE`。

```java
// 后台线程
JSONArray channels = ChannelList.load(context,
    "rtmp://tv.example.com:443/" + ChannelList.deviceID(context) + "/0");
// 主线程
StreamPlayer player = new StreamPlayer(videoView, address, userAgreedToShare);
player.play();
player.stop();   // 换台前先停止
```

## iOS

```sh
sh ios/build.sh            # 在 Mac 上生成 ios/Mesh.xcframework，需要 Go 和 Xcode
```

把 `Mesh.xcframework` 和 `ios/*.swift` 加进项目。`Info.plist` 需要在 `NSAppTransportSecurity` 里打开 `NSAllowsLocalNetworking`，因为播放地址在本机 `127.0.0.1`。

```swift
let list = try await MeshChannel.load("rtmp://tv.example.com:443/\(MeshChannel.deviceID())/0")
let player = try StreamPlayer(address: list[0].Address, sharing: userAgreedToShare)
view.layer.addSublayer(player.layer)
player.play()
```

两个平台都会在换网络后自动继续播放。

编译脚本会自动把 `gomobile` 装到 `build/bin`，不影响系统里的其他工具。

## 隐私

打开互传后，观看同一频道的人能看到彼此的 IP 地址，并会使用上传流量。**请先征得用户同意，再把 `sharing` 设为 `true`。** 设为 `false` 时不会连接任何其他观看者。

## 测试

```sh
go test -race ./...        # 单元测试，含 5 个观看者的真实互传
examples/check.sh          # 生成测试画面，由 C 和 Python 程序加载插件并播放
```

请只传输你拥有版权或已获授权的内容。

## 联系

- 使用问题、错误报告和建议：请开 [Issue](https://github.com/jubaew/streammesh/issues)，其他人也能看到解答
- 邮箱：[jubaewhite@gmail.com](mailto:jubaewhite@gmail.com)
- 安全漏洞请发邮件，不要公开发布

## 许可证

[Apache License 2.0](LICENSE)，可以商用和修改，分发时请保留 [NOTICE](NOTICE) 和许可证文件。第三方组件的许可见 [NOTICES.txt](NOTICES.txt)。
