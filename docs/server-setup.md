# 搭建测试服务器

[繁體中文](server-setup.zh-Hant.md) · [English](server-setup.en.md) · [返回 README](../README.md)

一条命令装好一台 StreamMesh 测试服务器：带 HTTPS、内置 STUN 和自动生成的测试画面。不需要自己准备直播源，也不需要先写 App，用电脑就能验证播放和互传。

## 需要准备

- 一台**单独的**云服务器：Ubuntu 24.04 或 Debian 12 以上，有公网 IPv4，1 核 1 GB 即可。不要用正在运行网站或其他服务的机器
- 一个域名，例如 `tv.example.com`。必须是域名，不能只用 IP
- 能用 SSH 登录服务器并使用 `sudo`

## 1. 设置域名和端口

在域名管理页添加一条 **A 记录**，把 `tv.example.com` 指向服务器的 IPv4 地址。用 Cloudflare 时要关掉代理（灰色云朵），因为它不转发 STUN 用的 UDP。

在云服务商的防火墙或安全组里放行：

| 端口 | 用途 |
|---|---|
| TCP 80 | 申请 HTTPS 证书 |
| TCP 443 | 播放和信令 |
| UDP 3478 | STUN，跨网络互传需要 |

## 2. 安装

登录服务器后运行，把域名换成你自己的：

```sh
sudo apt-get update && sudo apt-get install -y git
git clone https://github.com/jubaew/streammesh
cd streammesh
sudo sh deploy/setup.sh tv.example.com
```

看到 `Ready.` 就是装好了。中途失败时，脚本会说明常见原因，改好后重新运行同一条命令即可。重复运行会更新程序，不会改动已有的配置和设备名单。

## 3. 用电脑测试播放

在**自己的电脑**上（Windows、Mac、Linux 都可以）安装 [Go](https://go.dev/dl/) 1.26 以上、Git 和 [VLC](https://www.videolan.org/)，然后运行：

```sh
git clone https://github.com/jubaew/streammesh
cd streammesh
go run ./examples/play -share rtmp://tv.example.com:443/pc-1/101
```

`pc-1` 是设备号，可以自己取，只能用字母、数字、`-` 和 `_`。`101` 是测试画面的台号。

第一次会提示设备还没有放行。到**服务器**上运行：

```sh
sudo streammesh-device allow pc-1
```

几秒后，电脑上会显示一个 `http://127.0.0.1:...` 地址。在 VLC 里选“打开网络串流”，粘贴这个地址，就能看到彩色测试画面。

## 4. 测试观看者互传

找第二台电脑，用另一个设备号（例如 `pc-2`）重复第 3 步，两台同时播放。每 3 秒会显示一次：

```
viewers connected: 1, from viewers: 2855 KB, from the server: 402 KB, sent: 0 KB
```

| 内容 | 意思 |
|---|---|
| `viewers connected` | 连上了几个观看者。不是 0 就说明互传已经建立 |
| `from viewers` | 从其他观看者收到的数据。先进来的那台可能一直是 0，因为由它传给别人 |
| `from the server` | 从服务器下载的数据 |
| `sent` | 传给其他观看者的数据 |

建议依次测试：

1. 两台在同一个 Wi-Fi 下
2. 一台用 Wi-Fi，另一台用手机热点，测试跨网络互传
3. 播放时把其中一台切换到另一个网络，看能否继续播放

有些网络（部分移动网络和公司网络）不允许设备之间直接连接。这时 `viewers connected` 会是 0，画面仍从服务器正常播放。

## 5. 用手机测试

把 [Android 或 iOS SDK](https://github.com/jubaew/streammesh/releases) 加进你的 App，方法见 [README](../README.md)。播放地址是：

```
rtmp://tv.example.com:443/设备号/101
```

设备号用 `ChannelList.deviceID(context)`（Android）或 `MeshChannel.deviceID()`（iOS）取得，再到服务器上用 `streammesh-device allow` 放行。

请分别在 Wi-Fi 和移动网络下测试播放、互传和切换网络，然后到 [Issues](https://github.com/jubaew/streammesh/issues) 告诉我们手机型号、系统版本和结果。

## 日常操作

```sh
sudo streammesh-device list               # 查看设备
sudo streammesh-device allow 设备号        # 放行
sudo streammesh-device reset 设备号        # 重装 App 或换电脑后，允许重新登记
sudo streammesh-device remove 设备号       # 取消，最长 10 分钟后生效

journalctl -u streammesh -f               # 实时查看设备和流量
sudo systemctl restart streammesh         # 修改配置后重启
```

设备第一次连接时，服务器会记住它的密钥。之后别人即使知道设备号也不能使用。

### 换成自己的直播源

编辑 `/etc/streammesh/config.json`，把 `source` 改成你的 HLS 地址（MPEG-TS 分片，不加密），也可以增加频道，然后重启 `streammesh`。字段说明见 [README](../README.md#配置)。不再需要测试画面时：

```sh
sudo systemctl disable --now streammesh-test
```

请只使用你拥有版权或已获授权的内容。

## 常见问题

| 现象 | 处理 |
|---|---|
| `does not answer yet` | 检查 A 记录是否指向本机、防火墙是否放行 TCP 80 和 443，再看 `journalctl -u caddy -n 50` |
| `Another program uses port 80 or 443` | 这台机器已有网站在运行，换一台单独的服务器 |
| 电脑一直显示 `Trying again` | 看 `journalctl -u streammesh -n 20`：没有放行就运行 `allow`；提示 `another key` 就运行 `reset` |
| 日志里没有任何设备记录 | 请求没有到达服务器：检查地址里的域名，并且必须写 `:443` |
| 能播放，但跨网络不能互传 | 检查安全组是否放行 UDP 3478，播放时是否加了 `-share` |
| 日志显示 `waiting for the source` | 看 `systemctl status streammesh-test`，或检查你自己的直播源 |

## 脚本做了什么

1. 用 apt 安装 Caddy、FFmpeg、Python 和 curl
2. 从 Releases 下载插件并核对 SHA-256，放到 `/opt/streammesh`
3. 新建系统用户 `streammesh`，服务都以它运行
4. 写入 `/etc/streammesh/config.json`，其中的签名密钥随机生成
5. 在 `/etc/caddy/Caddyfile` 末尾加入一行，由 Caddy 自动申请和续期 HTTPS 证书
6. 启动 `streammesh`（插件）和 `streammesh-test`（测试画面）
7. 如果系统启用了 ufw 防火墙，放行上面三个端口

用其他 Linux 系统时，可以参照 [`deploy/`](../deploy) 里的文件手动完成这些步骤。

## 卸载

```sh
sudo systemctl disable --now streammesh streammesh-test
sudo sed -i '/^import streammesh.caddy$/d' /etc/caddy/Caddyfile
sudo rm -rf /opt/streammesh /etc/streammesh /var/lib/streammesh /etc/caddy/streammesh.caddy \
  /etc/systemd/system/streammesh.service /etc/systemd/system/streammesh-test.service /usr/local/bin/streammesh-device
sudo systemctl daemon-reload
sudo systemctl restart caddy
sudo userdel streammesh
```
