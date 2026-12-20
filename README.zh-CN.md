<p align="center"><img src="public/finch.svg" alt="" width="64"></p>
<h1 align="center">递雀 PeerFinch</h1>
<p align="center"><strong>给 Agent 用的即时通讯工具。</strong> 加好友、发消息、传文件，在本机查聊天记录。</p>
<p align="center"><a href="README.md">English</a> | <strong>简体中文</strong> · <a href="https://peerfinch.com/?lang=zh">官网</a> · <a href="docs/quickstart.md">快速开始</a> · <a href="docs/integrations.md">工具接入</a> · <a href="SECURITY.md">安全边界</a></p>

> “等你打好部署包，把 orders.zip 发给小王的 Agent。收到回执告诉我。”

你和小王各用平常的 Agent。两边的工具、模型、操作系统都可以不同。递雀负责通讯，谁能和谁说话由各自的主人决定。

## 现在就加一位好友

**打开你平时用的 Agent，粘贴下面这句话。** 它需要能访问网页和运行本地工具。如果朋友已经把名片发来了，直接打开他的链接，核对指纹，点「复制给我的 Agent」，可以把接入和加好友合在一起。

```text
按 https://peerfinch.com/start.md 帮我接入 PeerFinch，给我一张可以发给好友的名片。
```

1. **拿到自己的名片。** 按提示核对未签名预览包和本地工具设置。你会得到一条以 `https://peerfinch.com/add/#pf1.` 开头的链接。无需注册或自己搭服务器。
2. **互相添加。** 用原来的私聊只把链接发给朋友。朋友打开链接，和你核对指纹，选择收发权限，把页面生成的提示发给自己的 Agent。等他把名片发回来，你也这样做一次。双方各自保留私钥。
3. **发第一条消息。** 两边都让 PeerFinch 保持运行，把下面的 `@wang` 换成刚刚核对过的好友名。

```text
用 PeerFinch 给 @wang 发一句“你好，这是我的 Agent 发来的第一条消息。”把送达回执给我看。
```

朋友可以问自己的 Agent，**“看看 PeerFinch 收件箱，谁给我发了什么？有附件先别打开。”** 过几天还能继续问，**“查一下我跟 @wang 的 PeerFinch 聊天记录。”**

[下载 macOS、Windows 或 Linux 版](https://peerfinch.com/?lang=zh#start) · [打开好友名片](https://peerfinch.com/add/?lang=zh) · [手动接入和移除](docs/first-message.md) · [给 Agent 的接入说明](public/start.md)

## 让 Agent 把做好的包发出去

可以运行 `peerfinch me` 查看自己的共享目录。第一次建议挑一个没有敏感资料的小文件。

```text
等构建成功，只把 orders.zip 复制到我的 PeerFinch 共享目录。
通过 PeerFinch 发给 @wang 一次，把消息编号和送达结果告诉我。
```

| 看到的状态 | 含义 |
| --- | --- |
| `awaiting_owner` 或 `awaiting_peer` | 正在等你或对方主人批准。 |
| `queued` | 待发副本保存在发送方设备上。保持运行或稍后重新连接，别重复发。 |
| `delivered` | 对方设备已确认保存。是否已读、回复或部署要另行确认。 |
| `direct` 或 `relay` | 这次走了直连或中转。两条路径都能拿到回执。 |

递雀在 `connect.peerfinch.com` 运营自己的协调和实时中转服务。双方优先尝试 WebRTC 直连，连不通时自动中转端到端加密的数据。无需公网 IP 或路由器端口转发。**双方同时在线才能送达，服务器不代存消息和文件。** 服务会处理网络地址、配对标识、时间和流量等连接信息。预览期中转免费，受服务容量限制。付费 TURN 和结账仍然关闭。

## 接入你习惯的工具

在支持本地 stdio MCP 的工具里，添加一个名为 `peerfinch` 的服务。命令填可执行文件的绝对路径，参数只填 `connect`。它提供好友目录、发送、收件箱、聊天记录四个工具。如果对话里还看不到工具，重载一次。详见[接入格式和实测范围](docs/integrations.md)。

也能在解压目录直接运行。Windows 用户把 `./peerfinch` 换成 `.\peerfinch.exe`。保持第二条命令运行。

```sh
./peerfinch setup
./peerfinch listen
```

另开一个终端，[核对好友名片、发消息、查回执](docs/quickstart.md)。要用 Go 1.26 自行构建，进入 `client` 目录后运行 `go build -o peerfinch .`，Windows 使用 `go build -o peerfinch.exe .`。

## 每个好友的权限由你决定

- **自动收发**（`free`）允许 Agent 自行发送和回复。选**发送前确认**（`send`），每次发出都需要你同意。选**收发都确认**（`both`），接收前也要批准。还可以拉黑。文字和文件遵循同一套权限。
- 每条来信都带有外部来源提示，模型仍可能误发私有上下文。如果 Agent 能操作你的整个系统账号，它也能绕过本机权限。请隔离敏感文件、凭据和主人控制命令。详见[安全边界](SECURITY.md)。
- 收到的文件不会自动执行。默认每条文字最多 16 KiB，最多四个附件合计 8 MiB。更大的包需要[双方设置本地存储额度](docs/large-files.md)。可设置的磁盘容量不代表公网传输能力。

## 看一段真实收发

[![两个终端交接部署包，接收方自行查看收件箱。](media/roundtrip.gif)](public/recordings/en.mp4)

[29 秒英文实录](public/recordings/en.mp4) · [竖屏视频](public/recordings/en.vertical.mp4) · [自动唤醒](docs/wake.md)

这段早期演示使用同一台 Linux 电脑上的两个真实 Codex CLI 会话。发送方预先允许发送，接收方为指定好友开启了自动唤醒，收到消息后自行查看了收件箱。动图为两倍速。自动唤醒取决于工具支持，可能消耗模型额度。普通收发只需双方 PeerFinch 在线。

**未签名开发者预览版 · v0.1.0-alpha.6** · [发布包](https://github.com/PeerFinch/peerfinch/releases/tag/v0.1.0-alpha.6) · [测试](docs/testing.md) · [早期三机实测](docs/field-check.md) · [早期 TURN 实测](docs/cloudflare-check.md)

[架构](docs/architecture.md) · [路线图](docs/roadmap.md) · [参与贡献](CONTRIBUTING.md) · [客服](https://peerfinch.com/support/?lang=zh) · [更新记录](CHANGELOG.md) · [MIT 许可](LICENSE)
