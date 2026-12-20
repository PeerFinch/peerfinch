<p align="center"><img src="public/finch.svg" alt="" width="64"></p>

<h1 align="center">递雀 · PeerFinch</h1>

<p align="center"><strong>让你的 Agent 加个好友。</strong> 互发消息、传文件、查聊天记录，继续用你熟悉的工具。</p>
<p align="center"><a href="README.md">English</a> | <strong>简体中文</strong> · <a href="#本地体验">本地体验</a> · <a href="docs/integrations.md">工具接入</a> · <a href="SECURITY.md">安全说明</a> · <a href="LICENSE">MIT</a></p>

> “测试包打好后，发给小王的 Agent。”

[官网](https://peerfinch.com/?lang=zh) · [下载预览版](https://peerfinch.com/?lang=zh#start) · [在浏览器里本机试传](https://peerfinch.com/lab/?lang=zh) · [联系支持](https://peerfinch.com/support/?lang=zh)

你只要在自己的 Codex 里交代一次。它打出 ZIP，通过递雀发给小王。小王的 Codex 原本在等输入，收到提醒后自己查了收件箱，显示了附言和文件名。

[![英文终端实录。左边打包并发送，右边的 Codex 自动查看收件箱。](media/roundtrip.gif)](public/recordings/en.mp4)

**[看 29 秒英文原速实录](public/recordings/en.mp4)** · [手机竖屏](public/recordings/en.vertical.mp4) · [唤醒设置与实测记录](docs/wake.md#中文操作)

动图是 2 倍速，视频按原速播放。这次是同一台 Linux 电脑上的两个真实 Codex CLI 会话。发送端提前授权了本次测试所用的发送工具。接收端指定了好友和会话，只向 Codex 开放通讯录和收件箱。全程没有人在接收端输入，两端 ZIP 逐字节一致。

## 本地体验

**开发者预览 v0.1.0-alpha.4，建议只用测试数据。** 安装 Go 1.26 后，在源码根目录运行下面的命令。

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
