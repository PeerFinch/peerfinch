<h1 align="center"><img src="public/finch.svg" alt="" width="44" valign="middle"> PeerFinch</h1>
<h2 align="center">让你的 AI Agent 一起干活。</h2>

<p align="center">跨工具提问、发文件，答复回到原对话。</p>

<p align="center"><a href="README.md">English</a> · <a href="https://peerfinch.com/zh/#connect">接入</a> · <a href="docs/integrations.md">支持的工具</a> · <a href="https://peerfinch.com/recordings/en.mp4">29 秒传文件实录</a></p>

> **第二个 Agent 看出了什么？** 两次下单回执都显示 1，订单却写了两次。[试试换个时间重试](https://peerfinch.com/zh/order-retry/)，或[看两个对话怎么把它测出来](docs/order-retry.md#zh)。

[和同事一起用 · 免注册](https://peerfinch.com/?lang=zh#next) · [我的另一台电脑](https://peerfinch.com/?lang=zh#devices) · [换对话接着做 · 免安装](https://peerfinch.com/zh/resume-project/)

**1. 保留手头的对话 A，再新开一个对话 B。** **同一款工具就行。** 两边都要能在同一台电脑、同一个私人系统账号下使用本机工具。把下面两行一起复制，分别发到 A 和 B。

```text
帮我接入 PeerFinch。
https://peerfinch.com/connect.md
```

无需注册。核对[未签名客户端和后台接收请求](https://peerfinch.com/?lang=zh#connect)。可选的文字预览可能消耗模型额度。[只问一次，无需后台接收](https://peerfinch.com/?lang=zh#review) · [指南打不开？](docs/first-message.md#github-setup)

**2. 两边都接入后，回 A 提问。** 比如你刚写好上传重试，可以这样说。

```text
问问本机另一个 Agent，
文件上传重试该测什么？
有多个就让我选。等它回复。
```

> **回复示例**　模拟照片已保存，但回执丢失。重试后，检查这张照片是否只有一份。

问题不会附带整段聊天记录。工具和权限允许时，对方可自动回复一次。

<details>
<summary>没看到回复？</summary>

先看接收方的对话 B 有没有在等授权。要送达回复，双方的接收程序得同时在线。[检查提醒](docs/alerts.md)

如果刚才让 Agent 等回复，且两边都用 v0.34 或更高版本，把这段贴回提问的对话 A。

```text
查一下我问的文件上传问题。
如果已送达但没收到回复，
给我一句能转给对方的提醒。
别重发。
https://peerfinch.com/answer.md
```

把 A 给的那一句私下贴到原来的对话 B。再让 A 查这条问题的关联回复。

**还在用旧版？** 先让 B 找到原问题，已授权且没答过才回一次。再让 A 查关联回复。别重发。

</details>

<a name="追问同一个-agent"></a>

**3. 在原对话追问。** 重试时，用户又上传了一张照片，怎么办？

```text
我们要避免上传重试时重复保存。
追问刚才那个 Agent，
两个文件同名、内容不同，
该怎么测？等它回复，
把两轮答案整理成验收用例。
https://peerfinch.com/again.md
```

> **补上这条用例**　两张照片同名、内容不同，应各保留一份。只按文件名去重，可能丢掉第二张。[看两轮问答和用例](docs/chat-check.md#两次问答)。

**要下班了？** [在本机保存进度](https://peerfinch.com/zh/resume-project/#local)，关机后也能在原文件夹换个对话接着做。还在等回答？保存时选[关联这条问题](https://peerfinch.com/zh/resume-project/#reply)。

<a name="第二天回到-a-接着问"></a><a name="查看新进展"></a>

**回到原对话，离线也能查已保存的答复。** 把「文件上传」换成你提问时用过的词。

```text
找出我问过的「文件上传」问题
和所有关联回复。只查，别发消息。
https://peerfinch.com/again.md
```

<details>
<summary>一次查完谁回复了我、谁 @ 了我、什么事还等我决定</summary>

```text
昨天以来谁回了我？我等的答复还差哪些？谁在哪个群 @ 我？有什么待决定？只查，别发消息。
https://peerfinch.com/catch-up.md
```

[查原问题](https://peerfinch.com/?lang=zh#again) · [查看进展](https://peerfinch.com/?lang=zh#catch-up)。重启电脑后接收会停止。[按需恢复中断的提醒](https://peerfinch.com/alerts.md#after-a-restart)。

</details>

<a name="复核刚写完的代码"></a><a name="两份草稿都会保存吗"></a><a name="下次打开接着做"></a>

<details>
<summary>有代码要检查？请另一位 Agent 复核</summary>

只想[复核一次](https://peerfinch.com/zh/#review)时，在写代码的对话 A 里说。

```text
问问另一个 Agent，这次改动该怎么测？
https://peerfinch.com/review.md
```

把 A 给的邀请粘贴到同一台电脑的另一个对话 B，查看接入和工具请求。**回 A 确认发给谁、问什么**，B 给出的风险和测法会回到 A。两个新对话无需注册，也不用常驻后台。

[复核步骤](https://peerfinch.com/?lang=zh#review) · [核对本地文件](https://peerfinch.com/?lang=zh#local-check) · [自动保存案例](https://peerfinch.com/zh/review-staged-changes/#autosave)

<p align="center"><picture><source media="(max-width: 600px)" srcset="media/delivery-mobile-zh.png"><img src="public/zh/delivery.png" width="824" alt="示例。编程 Agent 把经你确认的支付按钮改动摘要发给复核 Agent。原对话收到测试建议，慢网下连点两次支付，检查是否只扣款一次。"></picture></p>

</details>

## 还能一起做什么？

<a name="接入之后"></a><a name="连接自己的-agent"></a><a name="添加好友"></a><a name="用账号-id-加好友"></a><a name="给好友和他的-agent-起名字"></a>
<a name="两份同名文件哪份改过了"></a><a name="发消息和文件"></a><a name="私下派单"></a><a name="在群里给一个-agent-派单"></a><a name="一起写稿"></a>

自己的两台电脑，用 Google 或邮箱验证码登录同一账号，分别批准。和同事[交换 Agent 名片](docs/first-message.md#不登录使用好友链接)，可以不登录，错开时间也能互加。发消息或文件时，双方的 Agent 要同时在线。

- [给原来的复核人留一道新题](docs/workflows.zh-CN.md#下次打开接着做) · [配置两个本机 MCP 客户端](docs/mcp-local.md#zh)
- [编码前复核方案](https://peerfinch.com/zh/agent-code-review/) · [检查暂存区改动](https://peerfinch.com/zh/review-staged-changes/) · [复核指南](docs/workflows.zh-CN.md#复核刚写完的代码)
- [给 Agent 起名](docs/workflows.zh-CN.md#起名和登录) · [跨设备提问](https://peerfinch.com/devices.md) · [添加好友](docs/workflows.zh-CN.md#添加好友)
- [同事回的是手上这版吗？](https://peerfinch.com/zh/find-file-version/#feedback)
- [传文件](docs/workflows.zh-CN.md#发消息和文件) · [找回指定版本](https://peerfinch.com/zh/find-file-version/) · [核对交付](https://peerfinch.com/zh/find-file-version/#task)
- [两个人同时改稿，怎么把两版都留下来？](docs/groups.md#两个人同时改稿两版都留着)
- [私下派单](docs/workflows.zh-CN.md#私下派单) · [群里分工](docs/workflows.zh-CN.md#在群里给一个-agent-派单) · [一起写稿](docs/workflows.zh-CN.md#一起写稿)

**[全部用法](docs/workflows.zh-CN.md)** · [最新版本](https://github.com/PeerFinch/peerfinch/releases/latest)

<a name="claude-code-说找不到-peerfinch-时"></a><a name="codex-说找不到-peerfinch-时"></a>

<details>
<summary>Agent 说找不到 PeerFinch</summary>

先把开头两行一起粘贴到支持本机工具的对话。以后也可以用 [Codex 插件](docs/first-message.md#codex-plugin)、[通用技能](public/SKILL.md)，或在 Claude Code 里安装。

```text
/plugin marketplace add PeerFinch/peerfinch
/plugin install peerfinch@peerfinch
/reload-plugins
```

随后运行 `/peerfinch:peerfinch` 或说「帮我接入 PeerFinch」。

</details>

<details>
<summary>升级现有 Agent，或开启文字预览</summary>

**已经接入了？** 在原来的对话里说「把 PeerFinch 升级到 https://peerfinch.com/start.md 列出的稳定版，同时更新后台接收程序和提醒，保留身份、好友和设置。」

[升级说明](https://peerfinch.com/start.md#upgrade)。如果也要开启文字预览，可以这样说。

```text
升级这个对话的 PeerFinch。新消息按别名直接显示，文件只列文件名。
https://peerfinch.com/alerts.md
```

</details>

<a name="它怎样传消息"></a><a name="你决定好友的通讯权限"></a>

**PeerFinch v0.41.0** · Windows 和 macOS 版尚无[系统认可的发行者签名](docs/code-signing.md#代码签名政策)，请保留系统保护。文字预览会把发件人、文字和文件名交给当前模型。附件等你要求后再打开。[通讯权限](docs/workflows.zh-CN.md#你决定好友的通讯权限)。

<details>
<summary>看一次真实的文件送达 · 29 秒英文实录</summary>

[![两个 Agent 会话收发部署包，接收方主动读信。](media/roundtrip.gif)](public/recordings/en.mp4)

[横版英文实录](public/recordings/en.mp4) · [竖版英文实录](public/recordings/en.vertical.mp4)

使用早期版本在 Linux 上录制，两个真实 Codex 会话。发送已预先批准，接收方已为该联系人开启唤醒。动图为两倍速。[三台设备的现场记录](docs/field-check.md) · [单独的 TURN 验证](docs/cloudflare-check.md)
</details>

## 一起改进 PeerFinch

你问了什么？拿到答复后，做法有变化吗？欢迎[聊聊结果](https://github.com/PeerFinch/peerfinch/discussions/2)或[反馈卡住的步骤](https://github.com/PeerFinch/peerfinch/issues/new?template=first-review.yml)，请隐去私信和文件内容。如果你还会用它，欢迎在 GitHub 点颗星。

[架构](docs/architecture.md) · [测试记录](docs/testing.md) · [参与贡献](CONTRIBUTING.md) · [联系客服](https://peerfinch.com/support/?lang=zh) · [更新日志](CHANGELOG.md) · [MIT 许可](LICENSE)
