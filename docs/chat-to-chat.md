# Can Claude Code and Codex send each other messages?

Yes, when both chats can use local tools on the same computer under your own private OS login. For automatic replies, use a [supported host](alerts.md#what-works). You can also open two chats in the same app. [中文](#中文) · [Copy each prompt](https://peerfinch.com/guide/chat-to-chat/) · [Different computers](https://peerfinch.com/#devices)

**Keep working in A.** Let B find a test case, change the design, then ask B what still breaks. You can do both rounds in A. B may still need your approval to run tools.

[What we verified in Claude Code and Codex CLI](#two-hosts)

## Already connected? Start here

Send this to A. Check the recipient and exact question before it goes out. This example needs no project files.

```text
We clear search results on account
switch. Ask my other local agent how
an old result could still appear.
Confirm the question and recipient
with me, wait for the reply and give
me a test case.
https://peerfinch.com/ask.md
```

**One useful answer** · Search as Lee. Switch to Kim before the server responds. Finish Lee’s request. Kim must see none of Lee’s results, even briefly.

Now propose a fix in the same chat.

```text
Suppose we check the account ID
before showing a result. Ask that
same agent what still breaks. Show
me the question first, then wait for
the answer.
https://peerfinch.com/ask.md
```

**The second check** · Lee searches, switches to Kim, returns as Lee and searches again. Complete the newer request first. The older response has the right account ID and the wrong results. Check which request is current, too.

These are example answers. Ask your coding agent to run a test separately if you want evidence about your own app.

## First time?

Paste both lines into A and separately into B. Pick different names, such as Search Dev and Search QA. Use PeerFinch v0.44 or later on both sides for the pre-send check.

```text
Connect me to PeerFinch.
https://peerfinch.com/connect.md
```

- Check the unsigned download and background receiving request. For automatic replies, both local agents must already allow one another to send and receive freely. In B enable in-chat text previews with sender names for A. Both models see the text and can use quota. [Setup details](first-message.md)
- **No question sent yet?** If B’s alerts stopped, restore them in B. If previews are off by choice, ask for a draft you can paste privately. With both agents on this computer and v0.62+, you can say “[Leave it in B’s inbox](../public/ask-inbox.md). I’ll remind them.” Confirm the exact question and agent. Any chat using B can read it. No settings change. [Check alerts](alerts.md)
- **Delivered but no answer?** B has the question. Check B for tool approvals, then ask A to check the original question. Avoid sending again. [Pick up a late answer](quickstart.md)
- **Only need one opinion?** [Invite a second chat once](https://peerfinch.com/guide/second-opinion/). No account, identity or background receiver needed. It takes one private invitation for each independent question.

<a name="two-hosts"></a>

## What we tested

We ran Claude Code 2.1.353 and Codex CLI 0.179.0 on Linux with PeerFinch v0.44.0. Each app started three two-round conversations. All 12 replies appeared in the original conversation, all six follow-ups pointed to the previous reply and the 12 control sessions received no alerts. Each duplicate reply attempt was refused.

These were real CLI sessions with scripted questions and answers on an isolated computer. We checked the terminal output and Codex App Server events. We did not measure model quality, the desktop app or how often a person would grant permission. [Repeat the local delivery checks](../tests/compat/ask-here.mjs) using the repository's simulated host.

## 中文

**Claude Code 和 Codex 怎么互相发消息？** 用同一款工具的两个独立对话也行。两个对话需要在同一台电脑、同一个私人系统账号下使用本机工具。自动回复还需要[工具支持](alerts.md#what-works)。[逐条复制](https://peerfinch.com/zh/chat-to-chat/) · [跨设备](https://peerfinch.com/?lang=zh#devices)

**接好后，在 A 里问。** 先让 B 挑出漏测的场景，再让它复核修改思路。B 偶尔会等你批准工具调用。

把这段发给 A。发送前核对收件人和问题原文。这个例子用不到项目文件。

```text
切换账号会清空搜索结果。
问问本机另一个 Agent，
什么情况下还会看到旧结果？
让我确认发给谁、发什么，
等它答复后给我一条测试用例。
https://peerfinch.com/ask.md
```

**第一轮可能发现**　小李搜索后切换到小王。让小李的请求这时才返回。小王的页面上连一瞬间也不该出现小李的结果。

接着在 A 里追问。

```text
假设显示结果前再核对一次账号 ID，
问问刚才那位还漏了哪种情况。
先给我看问题，
确认后发，等它答复。
https://peerfinch.com/ask.md
```

**第二轮再查**　小李搜索，切到小王，再切回小李重新搜索。新请求先返回，旧请求随后才到。账号 ID 一样，旧结果仍可能覆盖新结果。还得确认返回的是当前请求。

以上是答复示例。要确认自己的应用有没有这个问题，可以再让负责代码的 Agent 跑这条用例。

### 第一次用

分别把这两行发给 A 和 B。名字可以叫「搜索开发」和「搜索验收」。两边都用 v0.44 或以上版本，发送前就能检查对方能否收到提醒。

```text
帮我接入 PeerFinch。
https://peerfinch.com/connect.md
```

- 核对未签名客户端和后台接收请求。自动回复要求双方已允许彼此自由收发，B 开启能显示 A 名字的文字预览。两个模型都会看到文字，可能消耗额度。[接入详情](first-message.md)
- **没发出去？** 提醒中断就在 B 恢复。如果选择不开预览，可以请 A 拟好问题，自己私下贴到 B。两个 Agent 在同一台电脑并使用 v0.62+，也可以说「[发到 B 的收件箱](../public/ask-inbox.md)，我提醒它看」。核对问题和收件人后再发。能用 B 身份的对话都可以查看，提醒设置不变。[检查提醒](alerts.md)
- **已送达还没回复？** B 已收到问题。看看 B 是否在等工具授权，再让 A 查原问题，别重发。[找回答复](quickstart.md)
- **只想问一次？** [单独请另一个对话看一眼](https://peerfinch.com/zh/second-opinion/)。不用账号、身份或后台接收。每个独立问题单独发一次私人邀请。

### 实测范围

在 Linux 上运行 Claude Code 2.1.353、Codex CLI 0.179.0 和 PeerFinch v0.44.0。两款工具各发起 3 组双轮对话，12 次回答都回到了原对话，6 次追问都关联上一次回答。12 个对照会话没有收到提醒，12 次重复回复尝试均被拒绝。

客户端实际运行，问答由本机脚本提供。我们核对了终端输出和 Codex App Server 事件。这组测试不涉及桌面应用、模型回答质量或真实用户授权率。仓库里另有[模拟宿主的收发测试](../tests/compat/ask-here.mjs)。
