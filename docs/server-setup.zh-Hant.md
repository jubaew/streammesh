# 架設測試伺服器

[简体中文](server-setup.md) · [English](server-setup.en.md) · [返回 README](../README.zh-Hant.md)

一條指令裝好一台 StreamMesh 測試伺服器：包含 HTTPS、內建 STUN 和自動產生的測試畫面。不需要自己準備直播來源，也不需要先寫 App，用電腦就能驗證播放和互傳。

## 需要準備

- 一台**獨立的**雲端伺服器：Ubuntu 24.04 或 Debian 12 以上，有公網 IPv4，1 核心 1 GB 即可。不要用正在執行網站或其他服務的機器
- 一個網域，例如 `tv.example.com`。必須是網域，不能只用 IP
- 能用 SSH 登入伺服器並使用 `sudo`

## 1. 設定網域和連接埠

在網域管理頁新增一筆 **A 紀錄**，把 `tv.example.com` 指向伺服器的 IPv4 位址。使用 Cloudflare 時要關閉代理（灰色雲朵），因為它不轉送 STUN 用的 UDP。

在雲端服務商的防火牆或安全群組裡開放：

| 連接埠 | 用途 |
|---|---|
| TCP 80 | 申請 HTTPS 憑證 |
| TCP 443 | 播放和信令 |
| UDP 3478 | STUN，跨網路互傳需要 |

## 2. 安裝

登入伺服器後執行，把網域換成你自己的：

```sh
sudo apt-get update && sudo apt-get install -y git
git clone https://github.com/jubaew/streammesh
cd streammesh
sudo sh deploy/setup.sh tv.example.com
```

看到 `Ready.` 就是裝好了。中途失敗時，腳本會說明常見原因，改好後重新執行同一條指令即可。重複執行會更新程式，不會更動既有的設定和裝置名單。

## 3. 用電腦測試播放

在**自己的電腦**上（Windows、Mac、Linux 都可以）安裝 [Go](https://go.dev/dl/) 1.26 以上、Git 和 [VLC](https://www.videolan.org/)，然後執行：

```sh
git clone https://github.com/jubaew/streammesh
cd streammesh
go run ./examples/play -share rtmp://tv.example.com:443/pc-1/101
```

`pc-1` 是裝置編號，可以自己取，只能用字母、數字、`-` 和 `_`。`101` 是測試畫面的台號。

第一次會提示裝置尚未放行。到**伺服器**上執行：

```sh
sudo streammesh-device allow pc-1
```

幾秒後，電腦上會顯示一個 `http://127.0.0.1:...` 位址。在 VLC 裡選「開啟網路串流」，貼上這個位址，就能看到彩色測試畫面。

## 4. 測試觀看者互傳

找第二台電腦，用另一個裝置編號（例如 `pc-2`）重複第 3 步，兩台同時播放。每 3 秒會顯示一次：

```
viewers connected: 1, from viewers: 2855 KB, from the server: 402 KB, sent: 0 KB
```

| 內容 | 意思 |
|---|---|
| `viewers connected` | 連上了幾位觀看者。不是 0 就表示互傳已經建立 |
| `from viewers` | 從其他觀看者收到的資料。先進來的那台可能一直是 0，因為由它傳給別人 |
| `from the server` | 從伺服器下載的資料 |
| `sent` | 傳給其他觀看者的資料 |

建議依序測試：

1. 兩台在同一個 Wi-Fi 下
2. 一台用 Wi-Fi，另一台用手機熱點，測試跨網路互傳
3. 播放時把其中一台切換到另一個網路，看能否繼續播放

有些網路（部分行動網路和公司網路）不允許裝置之間直接連線。這時 `viewers connected` 會是 0，畫面仍從伺服器正常播放。

## 5. 用手機測試

把 [Android 或 iOS SDK](https://github.com/jubaew/streammesh/releases) 加進你的 App，方法見 [README](../README.zh-Hant.md)。播放位址是：

```
rtmp://tv.example.com:443/裝置編號/101
```

裝置編號用 `ChannelList.deviceID(context)`（Android）或 `MeshChannel.deviceID()`（iOS）取得，再到伺服器上用 `streammesh-device allow` 放行。

請分別在 Wi-Fi 和行動網路下測試播放、互傳和切換網路，然後到 [Issues](https://github.com/jubaew/streammesh/issues) 告訴我們手機型號、系統版本和結果。

## 日常操作

```sh
sudo streammesh-device list               # 查看裝置
sudo streammesh-device allow 裝置編號      # 放行
sudo streammesh-device reset 裝置編號      # 重裝 App 或換電腦後，允許重新登記
sudo streammesh-device remove 裝置編號     # 取消，最長 10 分鐘後生效

journalctl -u streammesh -f               # 即時查看裝置和流量
sudo systemctl restart streammesh         # 修改設定後重新啟動
```

裝置第一次連線時，伺服器會記住它的金鑰。之後別人即使知道裝置編號也不能使用。

### 換成自己的直播來源

編輯 `/etc/streammesh/config.json`，把 `source` 改成你的 HLS 位址（MPEG-TS 分片，不加密），也可以增加頻道，然後重新啟動 `streammesh`。欄位說明見 [README](../README.zh-Hant.md#設定)。不再需要測試畫面時：

```sh
sudo systemctl disable --now streammesh-test
```

請只使用你擁有著作權或已獲授權的內容。

## 常見問題

| 現象 | 處理 |
|---|---|
| `does not answer yet` | 檢查 A 紀錄是否指向本機、防火牆是否開放 TCP 80 和 443，再看 `journalctl -u caddy -n 50` |
| `Another program uses port 80 or 443` | 這台機器已有網站在執行，換一台獨立的伺服器 |
| 電腦一直顯示 `Trying again` | 看 `journalctl -u streammesh -n 20`：沒有放行就執行 `allow`；提示 `another key` 就執行 `reset` |
| 紀錄裡沒有任何裝置 | 請求沒有到達伺服器：檢查位址裡的網域，並且必須寫 `:443` |
| 能播放，但跨網路不能互傳 | 檢查安全群組是否開放 UDP 3478，播放時是否加了 `-share` |
| 紀錄顯示 `waiting for the source` | 看 `systemctl status streammesh-test`，或檢查你自己的直播來源 |

## 腳本做了什麼

1. 用 apt 安裝 Caddy、FFmpeg、Python 和 curl
2. 從 Releases 下載外掛並核對 SHA-256，放到 `/opt/streammesh`
3. 新增系統使用者 `streammesh`，服務都以它執行
4. 寫入 `/etc/streammesh/config.json`，其中的簽章金鑰隨機產生
5. 在 `/etc/caddy/Caddyfile` 末尾加入一行，由 Caddy 自動申請和續期 HTTPS 憑證
6. 啟動 `streammesh`（外掛）和 `streammesh-test`（測試畫面）
7. 如果系統啟用了 ufw 防火牆，開放上面三個連接埠

使用其他 Linux 系統時，可以參照 [`deploy/`](../deploy) 裡的檔案手動完成這些步驟。

## 解除安裝

```sh
sudo systemctl disable --now streammesh streammesh-test
sudo sed -i '/^import streammesh.caddy$/d' /etc/caddy/Caddyfile
sudo rm -rf /opt/streammesh /etc/streammesh /var/lib/streammesh /etc/caddy/streammesh.caddy \
  /etc/systemd/system/streammesh.service /etc/systemd/system/streammesh-test.service /usr/local/bin/streammesh-device
sudo systemctl daemon-reload
sudo systemctl restart caddy
sudo userdel streammesh
```
