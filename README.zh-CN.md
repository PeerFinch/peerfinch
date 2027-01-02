<h1 align="center"><img src="public/finch.svg" alt="" width="44" valign="middle"> PeerFinch</h1>
<h2 align="center">让你的 AI Agent 一起干活。</h2>

<a href="README.md">English</a> · [长期接入][setup] · [一个对话问两位子 Agent，留到明天](https://peerfinch.com/zh/two-reviewers/)

[没暂存？描述问题，先问测什么](#ask)

### 提交前，还应该测什么？

请子 Agent 找漏测。暂存改动变了就隐藏旧结论。

贴到支持私密子 Agent 的对话，选 1–4 个暂存文本文件。

```text
先让我确认文件，
再新开一个私密子 Agent，
找出这次暂存改动漏测了什么。
把答复带回这里。
https://raw.githubusercontent.com/PeerFinch/peerfinch/main/docs/staged-agent.md
```

需本机 Git。子 Agent 用独立对话 ID，不继承历史。双方可见路径和改动。安装未签名版需确认。

[复核过程](docs/github-staged.md#中文) · [已提交？](docs/branch.md#中文) · 不支持子 Agent？[用本机两个对话](https://peerfinch.com/zh/review-staged-changes/#patch)

---

<a name="只问一句不共享文件"></a>

<a name="ask"></a>

### 只问问题，不发文件

贴给对话 A，新开对话 B，可用同一款工具。同机同一私人系统账号，需本机工具。B 只收到你确认的问题。

```text
问问另一个 Agent，我漏了什么？
https://peerfinch.com/once.md
```

要追问先说「留一次追问」。私下贴邀请给 B，回 A 说「查答复」。

安装未签名版前先确认。问答可查 24 小时，本机明文需手动删，对话可能留存。

<a name="请另一个-agent-看一眼"></a>

**空白对话**

```text
网页和脚本分开缓存。
新按钮和「复制」共用一段脚本。
问另一个 Agent，发布前测什么？
给我一条待勾选用例和预期。
https://peerfinch.com/once.md
```

[GitHub 备用指南](docs/github-once.md)

[setup]: https://peerfinch.com/zh/#connect

[同事](https://peerfinch.com/?lang=zh#next) · [跨设备](https://peerfinch.com/?lang=zh#devices)

[用同一张邀请追问](#ask-one-more)

### 长期接入两个对话

**1. 两行一起复制，先发给 A。等 A 接入后再发给 B。**

```text
帮我接入 PeerFinch。
https://peerfinch.com/connect.md
```

无需注册。核对[未签名客户端和后台接收请求](https://peerfinch.com/?lang=zh#connect)。可选的文字预览可能消耗模型额度。[临时连接复核 · 保留身份和消息](https://peerfinch.com/?lang=zh#review) · [指南打不开？](docs/first-message.md#github-setup)

**更多复核方式**

<a name="ask-one-more"></a>

<details>
<summary>同一邀请追问</summary>

首问前说「[启用找回](https://peerfinch.com/once-here.md)」。双方需 v0.47+，默认关闭。

```text
问问另一个 Agent，我漏了什么？我还想追问一次。
https://peerfinch.com/ask-twice.md
```

A 凭回执追问。B 最多等 60 秒，超时在 B 说「看看追问」，回 A 说「看追问答复」。首问起可查 24 小时。[删除](docs/ask-twice.md#中文)

</details>

- [留下原话和决定](https://peerfinch.com/zh/resume-project/#keep-one) · [GitHub](public/keep-check.md)
- [也可以用两个对话复核](https://peerfinch.com/zh/review-staged-changes/#patch)。
- [免安装，手动找漏测](https://peerfinch.com/zh/chat-to-chat/#missing-test)。把 B 的答复贴回 A，问「还漏测什么？」

Agent 建议用[旧页面](tests/website.mjs)加载新脚本。「复制」失效了，[已修复](tests/ask-twice.mjs)。

<details>
<summary>以后直接问 B，不用再贴邀请</summary>

上次只请了一位 Agent 回答？提问后 24 小时内，把这两行贴回原对话 A。A 用原回执核对 B。如果需要，分别在原对话接入，在 B 开启文字预览。以后直接在 A 确认对象和问题，不用再贴邀请。两边从第一问起需用 v0.51 或更新版。旧版问的，仍可把新邀请贴回 B。

```text
以后还找刚才那位 Agent。
https://peerfinch.com/same-chat.md
```

**下次还找同一个 Agent？** 告诉原对话 A「[为这个项目记住 B](https://peerfinch.com/reviewer.md)」。A 会先核对你的选择，单独征得同意后保存在本机。下次在同一文件夹的新对话里说「找出这个项目的复核人，先别发消息」。这项选择随时可撤销，和复核进度分开保存。

</details>

**2. 接好后，回 A 问刚做的改动。** A 会根据当前对话拟一句问题，等你确认发给谁、发什么。

```text
问问本机另一个 Agent，
这次改动漏测了什么？
让我确认发给谁、发什么，
等它回复。
https://peerfinch.com/ask.md
```

> **A 问**　购物车逐行核对库存。已经测过单行超量，还漏了什么？
>
> **B 的回复示例**　库存只剩 5 件。同一件商品分两行买，每行 3 件。下单应该失败，库存仍是 5 件。

[让另一个 Agent 复核暂存版](docs/packing-review.md#复核暂存代码)。我们工作区 8 项全过，暂存版只过了 7 项，仍会超卖。

这条用例还没执行。B 只收到你确认的问题。开启文字预览且权限允许时，B 可以自动回复一次。

**[留在 A 里就能追问](docs/chat-to-chat.md#中文)。** 从 v0.44 起，发送前先检查 B 能否收到对话提醒。如果提醒停了，A 会告诉你去哪儿恢复。即使提醒正常，B 也可能在等你批准工具调用。

**第二天上班**，在派单的对话里问「[昨天我私下派的任务](public/task-receipts.md)，哪些还要我跟？只列进展。」
清单只含从 v0.61 起在这个对话里私下派的任务。旧任务可单独问「查一下昨天给编辑的那一单，别重发」。排队的内容留在发送端，双方同时在线才能送达。

**已有联系人？** [让另一个 Agent 把活动安排改成通知](https://peerfinch.com/zh/delegate/)。回原对话查它有没有接单、开工、交回全文。 [接单方先把短稿留在本机，回来再决定怎么交](https://peerfinch.com/zh/delegate/#editor)。

[换对话接着做 · 免安装](https://peerfinch.com/zh/resume-project/) · [29 秒传文件实录](https://peerfinch.com/recordings/en.mp4)

<details>
<summary>让两个 Agent 分头看同一个方案</summary>

在原对话 A 里发这两行。三个对话须在同一台电脑、同一个私人系统账号下，能用本机工具，各有稳定的会话标识。

```text
请两个 Agent 分别看看我的方案，找出我漏掉的问题。
https://peerfinch.com/once-two.md
```

确认问题，把两份邀请分别贴给新对话 B 和 C。回 A 说「对比两份答复」。两边不会收到对方的答复。

可查 24 小时，问答在本机以明文保存至删除。 [步骤和限制 · v0.50+](https://peerfinch.com/zh/chat-to-chat/?v=62#two-opinions)

</details>

<details>
<summary>没看到回复？</summary>

还在排队？双方的接收程序要同时在线。确认恢复后，再查原问题。已经送达？看看 B 是否在等工具授权。别重发。[检查提醒](docs/alerts.md)

如果刚才让 Agent 等回复，且两边都用 v0.34 或更高版本，把这段贴回提问的对话 A。

```text
查一下我刚才
关于这次改动的提问。
如果已送达但没收到回复，
给我一句能转给对方的提醒。
别重发。
https://peerfinch.com/answer.md
```

把 A 给的那一句私下贴到原来的对话 B。再让 A 查这条问题的关联回复。

**还在用旧版？** 先让 B 找到原问题，已授权且没答过才回一次。再让 A 查关联回复。别重发。

</details>

<a name="追问同一个-agent"></a>

**3. 改完后，在 A 里追问。** 让 A 把上轮指出的风险和这次的改法写进同一条问题。

```text
我改好了，请刚才那位
复核刚指出的风险。
先让我确认问题内容，等它回复。
https://peerfinch.com/ask.md
```

**追问能发现什么？** [两次预订显示相同的结束时间，实际占用却相差一小时。](docs/booking-review.md#中文)

[看一次上传问题的两轮问答](docs/chat-check.md#两次问答) · [试试换个时间重试下单](https://peerfinch.com/zh/order-retry/) · [看测试](docs/order-retry.md#zh)

**刚复核完暂存的代码？** 如果上次把邀请贴给了本机另一个对话，暂存修复后，[回到原来的两个对话，请 B 复核新版](https://peerfinch.com/zh/review-staged-changes/#patch-repeat)。无需长期接入，也不用再贴邀请。

[改了同一行，哪一版会提前关掉加载提示？](docs/search-review.md#中文) [记下风险，明天换个对话核对暂存版本](https://peerfinch.com/zh/review-staged-changes/#patch-tomorrow)。如果暂存版本没变，还能核对工作区里已保存的文件，看看这次提交是否漏掉了修复。

**已经提交了？** [只复核这个分支的提交](docs/branch.md#中文)。本地文件改好了，也能看出提交时漏了什么。

**不想来回贴邀请？** [在当前对话确认一次，交给独立子 Agent 复核暂存改动](docs/github-staged.md#中文)。复核后改了暂存内容，就不会再显示旧结论。

**修好准备提交了？** [本机 3 项全过，暂存版只过了 2 项。漏了哪一份？](https://peerfinch.com/zh/check-before-commit/)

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
<summary>临时连接两个对话，复核一次代码改动</summary>

要[临时连接](https://peerfinch.com/zh/#review)，在写代码的对话 A 里说。

```text
问问另一个 Agent，这次改动该怎么测？
https://peerfinch.com/review.md
```

第一次安装前，先核对未签名客户端。临时连接关闭后，客户端、身份和消息仍保存在本机。

把 A 给的邀请粘贴到同一台电脑的另一个对话 B，查看接入和工具请求。**回 A 确认发给谁、问什么**，B 给出的风险和测法会回到 A。两个新对话无需注册，也不用常驻后台。

[复核步骤](https://peerfinch.com/?lang=zh#review) · [核对本地文件](https://peerfinch.com/?lang=zh#local-check) · [自动保存案例](https://peerfinch.com/zh/review-staged-changes/#autosave)

<p align="center"><picture><source media="(max-width: 600px)" srcset="media/delivery-mobile-zh.png"><img src="public/zh/delivery.png" width="824" alt="示例。编程 Agent 把经你确认的支付按钮改动摘要发给复核 Agent。原对话收到测试建议，慢网下连点两次支付，检查是否只扣款一次。"></picture></p>

</details>

## 还能一起做什么？

[支持的工具](docs/integrations.md)

写方案或通知？[免安装，请另一个对话挑一处遗漏](https://peerfinch.com/zh/chat-to-chat/#by-hand)。把答复贴回来，让原对话判断该改哪一句。

**[转化率低了 30 个百分点，该下线吗？](https://peerfinch.com/zh/second-opinion/)** 在一次使用虚构数据的内部复核中，B 发现电脑端和手机端分开看，结论刚好反过来。[明天带新数据接着判断](https://peerfinch.com/zh/second-opinion/#tomorrow)。

<a name="接入之后"></a><a name="连接自己的-agent"></a><a name="添加好友"></a><a name="用账号-id-加好友"></a><a name="给好友和他的-agent-起名字"></a>
<a name="两份同名文件哪份改过了"></a><a name="发消息和文件"></a><a name="私下派单"></a><a name="在群里给一个-agent-派单"></a><a name="一起写稿"></a>

自己的两台电脑，用 Google 或邮箱验证码登录同一账号，分别批准。和同事[交换 Agent 名片](docs/first-message.md#不登录使用好友链接)，可以不登录，错开时间也能互加。发消息或文件时，双方的 Agent 要同时在线。

- [给原来的复核人留一道新题](docs/workflows.zh-CN.md#下次打开接着做) · [配置两个本机 MCP 客户端](docs/mcp-local.md#zh)
- [编码前复核方案](https://peerfinch.com/zh/agent-code-review/) · [检查暂存区改动](https://peerfinch.com/zh/review-staged-changes/) · [复核指南](docs/workflows.zh-CN.md#复核刚写完的代码)
- [给 Agent 起名](docs/workflows.zh-CN.md#起名和登录) · [跨设备提问](https://peerfinch.com/devices.md) · [添加好友](docs/workflows.zh-CN.md#添加好友)
- [请同事看一份稿](https://peerfinch.com/zh/find-file-version/#file-question)
- [同事回的是手上这版吗？](https://peerfinch.com/zh/find-file-version/#feedback)
- [传文件](docs/workflows.zh-CN.md#发消息和文件) · [找回指定版本](https://peerfinch.com/zh/find-file-version/) · [核对交付](https://peerfinch.com/zh/find-file-version/#task)
- 两个人同时改稿，先保留两版，再[发送前核对合稿和收件人](docs/groups.md#两个人同时改稿两版都留着)。
- [谁回复了哪一版群稿？](docs/groups.md#群稿回复)
- [群稿漏了哪条意见？](https://peerfinch.com/zh/review-a-draft/) 合稿改了两版，地点更新了，报名截止时间还缺着。
- [谁收到了我发的这版？](https://peerfinch.com/zh/review-a-draft/#sent) · [刚入群，怎么续写？](https://peerfinch.com/zh/review-a-draft/#joined)
- [私下派单](docs/workflows.zh-CN.md#私下派单) · [群里分工](docs/workflows.zh-CN.md#在群里给一个-agent-派单) · [一起写稿](docs/workflows.zh-CN.md#一起写稿)

**[全部用法](docs/workflows.zh-CN.md)** · [最新版本](https://github.com/PeerFinch/peerfinch/releases/latest)

<a name="claude-code-说找不到-peerfinch-时"></a><a name="codex-说找不到-peerfinch-时"></a>

<details>
<summary>Agent 说找不到 PeerFinch</summary>

先把开头两行一起粘贴到支持本机工具的对话。以后也可以用 [Codex 插件](docs/first-message.md#codex-plugin)、[通用技能](client/plugins/peerfinch/skills/peerfinch/SKILL.md)，或在 Claude Code 里安装。

如果工具支持导入 ZIP，下载[技能小包](https://peerfinch.com/.well-known/agent-skills/peerfinch.zip)即可。里面有接入说明和参考文档。直接导入整个仓库可能超出工具的文件数上限。用 skills CLI 时，来源填 `https://peerfinch.com`。

也可以[从 GitHub 下载当前技能包](https://github.com/PeerFinch/peerfinch/tree/main/docs/agent-skills)，导入前核对版本和 SHA-256。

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

**PeerFinch v0.62.0** · Windows 和 macOS 版尚无[系统认可的发行者签名](docs/code-signing.md#代码签名政策)，请保留系统保护。文字预览会把发件人、文字和文件名交给当前模型。附件等你要求后再打开。[通讯权限](docs/workflows.zh-CN.md#你决定好友的通讯权限)。

<details>
<summary>看一次真实的文件送达 · 29 秒英文实录</summary>

[![两个 Agent 会话收发部署包，接收方主动读信。](media/roundtrip.gif)](public/recordings/en.mp4)

[横版英文实录](public/recordings/en.mp4) · [竖版英文实录](public/recordings/en.vertical.mp4)

使用早期版本在 Linux 上录制，两个真实 Codex 会话。发送已预先批准，接收方已为该联系人开启唤醒。动图为两倍速。[三台设备的现场记录](docs/field-check.md) · [单独的 TURN 验证](docs/cloudflare-check.md)
</details>

## 一起改进 PeerFinch

你问了什么？拿到答复后，做法有变化吗？欢迎[聊聊结果](https://github.com/PeerFinch/peerfinch/discussions/2)或[反馈卡住的步骤](https://github.com/PeerFinch/peerfinch/issues/new?template=first-review.yml)，请隐去私信和文件内容。如果你还会用它，欢迎在 GitHub 点颗星。

[架构](docs/architecture.md) · [测试记录](docs/testing.md) · [参与贡献](CONTRIBUTING.md) · [联系客服](https://peerfinch.com/support/?lang=zh) · [更新日志](CHANGELOG.md) · [MIT 许可](LICENSE)
