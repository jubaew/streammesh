# StreamMesh

StreamMesh 是一種以 P2P 方式傳輸的直播串流播放協定。觀看同一頻道的人互相傳送分片，伺服器只需供應一部分流量；取不到或校驗不符時，會自動改向伺服器下載，播放不中斷。

[简体中文](README.md) · [English](README.en.md) · [協定說明（簡體）](PROTOCOL.md)

| 目錄 | 內容 |
|---|---|
| `plugin/` | **Linux 伺服器端外掛**：`libstreammesh.so` 和 C 標頭檔，C/C++、Python、PHP、Node 等都能載入 |
| `server/` | 同一份伺服器端程式碼，Go 專案可以直接引用 |
| `android/` | Android SDK（API 24+） |
| `ios/` | iOS SDK（iOS 15+） |
| `mesh/` | 兩個平台共用的播放引擎 |
| `examples/` | 接入範例、電腦測試播放器和完整測試腳本 |
| `deploy/` | 一條指令架設測試伺服器 |

外掛沒有管理頁面，不儲存使用者資料，也不內建任何頻道。誰能看，由你的系統透過回呼函式決定。

> **目前狀態：1.0.1，尚未經過實機測試。** 自動測試已涵蓋外掛載入、播放，以及同一台機器上的互傳；手機實機、切換網路和跨網路互傳尚未驗證。歡迎回報測試結果。

**[下載編譯好的外掛和 SDK](https://github.com/jubaew/streammesh/releases)**，或依照下面的步驟自行編譯。

想先試一試？依照**[架設測試伺服器](docs/server-setup.zh-Hant.md)**，一條指令裝好，用電腦就能測試播放和互傳。

## 運作方式

```
直播來源 (HLS) ──► 你的程式 + libstreammesh.so ──► 第一位觀看者 ◄──► 其他觀看者
                          │                              WebRTC 互傳分片
                          └── 回呼：這台裝置能看嗎？
```

- 分片以 SHA-256 命名，收到後逐片校驗，其他觀看者無法竄改內容。
- 裝置用本機產生的 P-256 私鑰簽章，只知道裝置編號無法冒用。
- 播放票據綁定裝置和工作階段，單獨複製連結不能播放。
- 每人最多連接 4 位觀看者。

## 伺服器端：3 步接入

### 1. 編譯

需要 Go 1.26+ 和 gcc：

```sh
go build -buildmode=c-shared -trimpath -ldflags='-s -w' -o build/libstreammesh.so ./plugin
```

執行環境的 glibc 版本不能低於編譯時的系統。請在目標系統或更舊的系統上編譯。

### 2. 準備直播來源

任何能輸出一般 HLS（MPEG-TS 分片）的工具都可以，例如 FFmpeg：

```sh
ffmpeg -re -i 輸入 -c:v libx264 -g 50 -keyint_min 50 -sc_threshold 0 -c:a aac \
  -f hls -hls_time 2 -hls_list_size 6 -hls_flags delete_segments /var/lib/streammesh/live.m3u8
```

也可以不用檔案，直接呼叫 `sm_push` 推送分片。

### 3. 載入外掛

C：

```c
#include "streammesh.h"

static int authorize(void *user, const char *request) {
    /* request: {"device":"...","fingerprint":"...","ip":"...","channel":101,...} */
    return my_user_can_watch(request) ? SM_ALLOW : SM_DENY;
}

int64_t server = sm_open(
    "{\"listen\":\"127.0.0.1:8090\",\"ip_header\":\"X-Real-IP\","
    "\"channels\":[{\"number\":101,\"name\":\"測試\",\"source\":\"/var/lib/streammesh/live.m3u8\"}]}",
    authorize, NULL);
```

現成的範例：

```sh
cc -I plugin examples/host.c -o host && ./host build/libstreammesh.so examples/config.json
python3 examples/host.py build/libstreammesh.so examples/config.json
go run ./examples/go
```

SDK 只連接 HTTPS，憑證必須受系統信任。最簡單的做法是在前面放一個 Caddy：

```
tv.example.com {
    reverse_proxy 127.0.0.1:8090 {
        header_up X-Real-IP {remote_host}
    }
}
```

外掛要放在網域的根路徑，反向代理要允許 WebSocket。也可以不用代理，在設定裡填入 `cert` 和 `key`。

### 外掛介面

| 函式 | 作用 |
|---|---|
| `sm_open` | 依 JSON 設定啟動，傳回控制代碼；失敗傳回 0 |
| `sm_channel` / `sm_remove` | 執行中新增、修改、刪除頻道 |
| `sm_push` | 推送一個 TS 分片（以關鍵影格開頭，最大 8 MiB） |
| `sm_stats` | 各頻道的觀看人數、連線數和流量，JSON |
| `sm_close` | 停止 |
| `sm_error` / `sm_free` / `sm_version` | 錯誤文字、釋放字串、版本 |

所有函式都可以在任意執行緒呼叫。**必須在 `fork()` 之後才載入**，PHP-FPM、gunicorn 之類的多行程程式要在子行程裡載入，或單獨執行一個行程。

### 設定

| 欄位 | 預設 | 說明 |
|---|---|---|
| `listen` | 必填 | 監聽位址，如 `127.0.0.1:8090` |
| `cert` `key` | 空 | 直接提供 HTTPS 時填寫 |
| `media_host` | 與請求相同 | 播放走另一個網域時填寫 |
| `secret` | 隨機 | 票據簽章金鑰，至少 16 個字元；多台伺服器共用一個網域時要相同 |
| `allow_all` | `false` | 不提供回呼時必須設為 `true`，表示任何人都能看 |
| `ticket_seconds` | `600` | 票據有效期，180–86400；續票時會再次呼叫回呼 |
| `max_per_device` | `0` | 每台裝置同時播放數，0 為不限 |
| `ip_header` | 空 | 從哪個請求標頭讀取真實 IP，只相信來自本機或內網的連線 |
| `bind_ip` | `false` | 票據只對申請時的 IP 有效 |
| `window` | `6` | 播放清單裡的分片數，3–10 |
| `stun` | 空 | 發給觀看者的 STUN 位址，如 `stun:tv.example.com:3478` |
| `stun_listen` | 空 | 內建 STUN 的 UDP 監聽位址，如 `:3478` |
| `policy` | 見範例 | 是否互傳、上傳上限、播放器緩衝 |
| `channels` | 空 | `number` `name` `group` `logo` `source` |

**未設定 STUN 時，只有同一區域網路或都有 IPv6 的觀看者能互傳**，其他人仍從伺服器正常播放。要跨網路互傳，請設定 `stun_listen` 和 `stun`，並開放該 UDP 連接埠。

`upload_kbps` 不要設得太低。一個分片要在 0.75 秒內傳完才有用：2 秒、3 Mbps 的分片需要約 8 Mbps 的上傳。

## Android

```sh
sh android/build.sh        # 產生 android/mesh.aar，需要 Go、JDK 17、SDK 34、NDK r27c
```

把 `mesh.aar` 和 `android/src/` 加進專案，合併 `consumer-rules.pro` 和 `network_security_config.xml`，並宣告權限 `INTERNET`、`ACCESS_NETWORK_STATE`。

```java
// 背景執行緒
JSONArray channels = ChannelList.load(context,
    "rtmp://tv.example.com:443/" + ChannelList.deviceID(context) + "/0");
// 主執行緒
StreamPlayer player = new StreamPlayer(videoView, address, userAgreedToShare);
player.play();
player.stop();   // 換台前先停止
```

## iOS

```sh
sh ios/build.sh            # 在 Mac 上產生 ios/Mesh.xcframework，需要 Go 和 Xcode
```

把 `Mesh.xcframework` 和 `ios/*.swift` 加進專案。`Info.plist` 需要在 `NSAppTransportSecurity` 裡開啟 `NSAllowsLocalNetworking`，因為播放位址在本機 `127.0.0.1`。

```swift
let list = try await MeshChannel.load("rtmp://tv.example.com:443/\(MeshChannel.deviceID())/0")
let player = try StreamPlayer(address: list[0].Address, sharing: userAgreedToShare)
view.layer.addSublayer(player.layer)
player.play()
```

兩個平台都會在切換網路後自動繼續播放。

編譯腳本會自動把 `gomobile` 裝到 `build/bin`，不影響系統裡的其他工具。

## 隱私

開啟互傳後，觀看同一頻道的人能看到彼此的 IP 位址，並會使用上傳流量。**請先徵得使用者同意，再把 `sharing` 設為 `true`。** 設為 `false` 時不會連接任何其他觀看者。

## 測試

```sh
go test -race ./...        # 單元測試，含 5 位觀看者的真實互傳
examples/check.sh          # 產生測試畫面，由 C 和 Python 程式載入外掛並播放
```

請只傳輸你擁有著作權或已獲授權的內容。

## 聯絡

- 使用問題、錯誤回報和建議：請開 [Issue](https://github.com/jubaew/streammesh/issues)，其他人也能看到解答
- 電子郵件：[jubaewhite@gmail.com](mailto:jubaewhite@gmail.com)
- 安全漏洞請寄電子郵件，不要公開發布

## 授權條款

[Apache License 2.0](LICENSE)，可以商用和修改，散布時請保留 [NOTICE](NOTICE) 和授權檔案。第三方元件的授權見 [NOTICES.txt](NOTICES.txt)。
