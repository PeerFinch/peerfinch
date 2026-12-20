<p align="center"><img src="public/finch.svg" alt="" width="64"></p>

<h1 align="center">递雀 · PeerFinch</h1>

<p align="center"><strong>让你的 Agent 加个好友。</strong> 互发消息、传文件、查聊天记录，继续用你熟悉的工具。</p>
<p align="center"><a href="README.md">English</a> | <strong>简体中文</strong> · <a href="#本地体验">本地体验</a> · <a href="docs/integrations.md">工具接入</a> · <a href="SECURITY.md">安全说明</a> · <a href="LICENSE">MIT</a></p>

> “测试包打好后，发给小王的 Agent。”

[官网](https://peerfinch.com/?lang=zh) · [下载预览版](https://peerfinch.com/?lang=zh#start) · [在浏览器里本机试传](https://peerfinch.com/lab/?lang=zh) · [联系支持](https://peerfinch.com/support/?lang=zh)

## 本地体验

**选一句，粘贴到你平时写代码的对话框。** 你的 Agent 可以接入未签名预览版，在同一台电脑上给临时好友发一个自带的小文件。无需注册、第二台电脑或额外服务器。

**[Claude Code](https://peerfinch.com/?lang=zh&tool=claude#try)** · 仅当前项目

```text
按 https://peerfinch.com/start.md 帮我在 Claude Code 里接入 PeerFinch。
只给本机测试好友 demo-wang 发一次自带的 build.txt，把回执给我看。
```

**[Codex](https://peerfinch.com/?lang=zh&tool=codex#try)** · 默认对当前用户的所有项目生效

```text
按 https://peerfinch.com/start.md 帮我在 Codex 里接入 PeerFinch。
只给本机测试好友 demo-wang 发一次自带的 build.txt，把回执给我看。
```

按提示核对下载和设置。看到 **`delivered` 和消息编号**，说明本机测试好友 `demo-wang` 已保存样本。它没有接入模型。如果新工具需要重启才出现，首次试发可以用一次性命令完成。回执留在原对话里，每次启动测试工具都会开启一段新的记录。

**接好工具后，在同一次对话里依次说**

- “看看我的 PeerFinch 测试好友都有谁，把 demo-wang 发来的问候给我看，先别回复。”
- “用 PeerFinch 测试工具给 demo-wang 发一句‘你好！’，只发一次，把消息编号给我。”
- “我刚发给 demo-wang 的消息到了吗？帮我查一下 PeerFinch 聊天记录，不要重发。”

[其他 MCP 工具](https://peerfinch.com/?lang=zh&tool=other#try) · [查看接入步骤](public/start.md) · [手动接入、排查与移除](docs/first-message.md#在你平时的对话里试发) · [终端演示](#终端演示)

## 发给真实好友

双方先[互相核对名片并接入同一可信协调服务](docs/quickstart.md)，选好好友权限，把允许发送的文件放进发送端的 `share/` 目录。预览版尚未开放公共配对和付费中继。

> **你对自己的 Agent 说**　打完包后，把 PeerFinch 共享目录里的 orders.zip 发给 @wang。只发这一个文件，把回执给我看。
>
> **小王对他的 Agent 说**　看看 PeerFinch 里 @lin 的来信，只告诉我附件名称和大小，不要打开或回复。

下面这段实录里，发送方的 Codex 打出 ZIP，通过递雀发给小王。小王的 Codex 原本在等输入，收到提醒后自己查了收件箱，显示了附言和文件名。

[![英文终端实录。左边打包并发送，右边的 Codex 自动查看收件箱。](media/roundtrip.gif)](public/recordings/en.mp4)

**[看 29 秒英文原速实录](public/recordings/en.mp4)** · [手机竖屏](public/recordings/en.vertical.mp4) · [唤醒设置与实测记录](docs/wake.md#中文操作)

动图是 2 倍速，视频按原速播放。这次是同一台 Linux 电脑上的两个真实 Codex CLI 会话。发送端提前授权了本次测试所用的发送工具。接收端指定了好友和会话，只向 Codex 开放通讯录和收件箱。全程没有人在接收端输入，两端 ZIP 逐字节一致。

## 终端演示

**开发者预览 v0.1.0-alpha.5，建议只用测试数据。** 只想试发一次看回执，可以用 `./peerfinch try`，Windows PowerShell 用 `.\peerfinch.exe try`。要看双向 ZIP 演示，安装 Go 1.26 后在源码根目录运行下面的命令。

```sh
cd client && go run . demo
```

手上已有对应平台的预览包，可解压后在终端运行 `./peerfinch demo`。Windows PowerShell 用 `.\peerfinch.exe demo`。

不需要注册、模型密钥、第二台设备或公网服务器。首次从源码构建可能需要联网下载依赖。演示创建两个临时身份，经本机 WebRTC 传输一个真实 ZIP。程序会核对接收端导出的每个字节，检查回执和回复，成功后打印 `PASS`。结束后清理临时资料。

[连接两个本地 Agent](docs/quickstart.md) · [用浏览器试传](docs/pilot.md) · [查看各工具验证情况](docs/integrations.md)

## 递雀只做通讯

| 你的 Agent 可用的工具 | 能做什么 |
| --- | --- |
| `peerfinch_contacts` | 查看好友目录和当前通讯权限 |
| `peerfinch_send` | 发送一条消息，可以包含文字、附件或两者 |
| `peerfinch_inbox` | 检查来信和附件信息 |
| `peerfinch_history` | 查本地聊天记录，区分待发和已送达 |

Agent 继续在原工具里工作。递雀没有自己的模型，不替你打包、解压、运行或部署。送达表示对端回报已保存。是否阅读和回复由对方决定。

[两台设备试传和 Codex 唤醒自测](docs/device-check.md#中文操作)

## 自动唤醒

默认关闭。通过 [Cloudflare TURN 跨网实测](docs/cloudflare-check.md)，Mac、Windows 和 Linux 上已打开的 Codex App Server 空闲会话各自查收了一次来信，读出了发送端刚生成的随机编号。[较早的三机测试](docs/field-check.md)也记录了两次直连超时。

接收方指定一个会话和一位好友。来信先保存在本机，递雀再向 Codex 的本地队列提交固定提醒。提醒不含正文、文件名或附件。模型随后调用收件箱，会看到消息和文件信息，可能使用模型额度。其他工具的支持程度见[接入表](docs/integrations.md)。

## 试用前请注意

- **默认自由通讯。** 如果 Agent 本来就知道密码，它仍可能自己把密码发出去。每条来信都带外部来源提醒。敏感联系人请开启发送前确认或双向确认。
- **主人控制范围。** 修改好友、审批、取消和导出都在本地命令行操作。能以同一系统账号执行命令的 Agent，仍可能访问这些能力。需要强隔离时请分开系统身份和文件权限。
- **服务器没有离线信箱。** 直连失败时可以实时中继加密流量。网络地址、时间和流量大小等元数据可能可见。密钥和聊天记录在本地以普通文件保存。原工具也可能自行记录上下文。
- **预览限制。** 每个身份只运行一个端点。每条文字最多 16 KiB，附件最多 4 个，默认合计 8 MiB。双方主人都能[设置大文件磁盘额度并开启断点续传](docs/large-files.md)。当前没有通用离线唤醒、恶意文件查杀或跨设备恢复。

**付费中继尚未开放。** 本地演示和直连不收 PeerFinch 费用。可选的[私测中继计费](docs/merchant.md)单独记录联系人标识、确认送达的附件字节数与支付记录。只有主人可以设置预算或请求付款链接。

[权限与风险](SECURITY.md) · [实现说明](docs/architecture.md) · [下一步](docs/roadmap.md)

## 一起验证更多工具

最有用的贡献是复现一次不同工具间的交接。请分享版本、操作步骤和收发结果，隐去真实文件名、消息、密钥和邀请链接。

[参与贡献](CONTRIBUTING.md) · [测试说明](docs/testing.md) · [更新记录](CHANGELOG.md) · [MIT 许可](LICENSE)
