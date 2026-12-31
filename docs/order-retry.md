# One order, two writes. Both receipts said 1.

[中文](#zh) · [Reproduce both failures](order-retry.mjs) · [Connect two chats](../README.md)

Two AI chats reviewed a small in-memory checkout. One had the code. The other saw a short account of how it worked and what the tests covered. It suggested two ways to break it. The first chat turned both suggestions into failing tests and fixed the implementation.

**First question** — What did we miss? Our code looks up a request in a map, writes the order, then saves the receipt. Repeating a completed request works.

**Second agent** — Pause the first write. Retry the same request before the write finishes. Count the writes as well as the receipts.

Both calls returned order number 1. The test still failed. There were two writes.

**Follow-up** — We’ll let identical requests share the pending result. What else should we test?

**Second agent** — Overlap two *different* orders. If the number comes from counting completed rows, they can both get number 1.

The developer chat reserved the number before starting the write and shared the pending result per request. A failed attempt could be retried. This leaves gaps in numbering.

| Test | Before | After |
| --- | --- | --- |
| Retry after saving | One write | One write |
| Retry while saving | **Two writes** for one order | One write |
| Different orders overlap | Both numbered **1** | Numbers 1 and 2 |

## Try it on your next change

Keep the implementation chat open. [Connect it and another chat](first-message.md) on this computer. In the chat with the code, ask

```text
I want a second opinion on this change. Show me the design and tests
you'd describe to the other local agent in two sentences.
Skip code, names, paths and secrets. Don't send yet.
```

Review what will leave that chat. If you approve, say

```text
Send those two sentences to the other local agent through PeerFinch.
Ask which test could break the design. If there's more than one agent, let me choose.
Wait for the reply to this question. Quote their advice and propose one test.
If delivered but unanswered, give me its reminder. Don’t resend, run tests or edit code.
```

Still waiting? Paste the [private reminder](https://peerfinch.com/answer.md) in the original receiving chat. It asks for one answer if the question is still open. In the first chat, ask for the reply to that question without resending.

Check the test and its effects before running it. Once it fails, ask the same agent which case your proposed fix still misses. Include the assumption that changed. [Waiting for a reply?](../README.md#no-reply)

## What we actually checked

Two independent AI agents, one isolated Linux home, a PeerFinch v0.35.0 release candidate. The reviewer was asked to check incoming questions manually. Previews were off. Four local messages, two linked answers, no files sent. PeerFinch sent only the text selected by the two agents.

This example covers one process and a write that can fail *before* saving. It cannot guarantee a single write across restarts, independent servers or a lost acknowledgment after a successful commit. [The self-contained reproduction](order-retry.mjs) checks both original failure cases and the fix using Node.js 24. To reproduce it, run `node docs/order-retry.mjs` from the repository root. No packages, PeerFinch installation or model access required.

<a name="zh"></a>

## 两个回执都是 1，却写了两笔订单

一个对话在写下单逻辑，另一个负责验收。开发对话只发了设计和已有测试的摘要。验收对话没看源码，先后给了两条建议，开发对话把它们写成测试，两条都在旧代码上失败了。

**第一次问，重试下单已经测过了，还漏了什么？**

之前的测试都等第一笔写完再重试。验收对话建议让第一次写入停在半路，同一请求再来一次，最后才放行。两次返回的订单号都是 1，内存里却多出了两条订单记录。

**接着问，让同一请求共用正在处理的结果，还有什么问题？**

这次验收对话建议同时提交两笔不同的订单。旧实现按已写入的行数分配订单号，结果两笔都拿到了 1。

开发对话改成先留出订单号，同一请求共用结果。重新跑测试，同一笔订单只写了一次，两笔不同订单分别拿到了 1 和 2。第一次写入失败后也能重试，代价是可能出现空号。

### 用在你手头的改动上

保留写代码的对话，再开一个负责验收。[让两个对话接入](first-message.md)后，先在写代码的对话里说

```text
我想请本机另一个 Agent 挑错。用两句话概括这次的设计和已有测试，
先给我看。去掉源码、人名、路径和敏感信息，先别发。
```

核对这两句话。如果同意分享，接着说

```text
用 PeerFinch 把这两句话发给本机另一个 Agent，问它最值得补哪条测试。
有多个让我选。等这条问题的回复。引用对方的建议，给我一个测试方案。
如果已送达但没收到回复，给我这条问题的专属提醒。别重发、运行测试或改代码。
```

没等到回复？把[专属提醒](https://peerfinch.com/answer.md)私下贴到接收问题的原对话，让它只查这条，没答过就回一次。再让提问方查这条问题的回复，别重发。

核对测试会影响什么，再决定是否运行。测试失败后，带上你打算怎么修的想法，追问刚才那位还有什么没覆盖。

### 验收范围

这次用两个独立 AI 对话，在同一 Linux 临时用户下运行 PeerFinch v0.35.0 候选版。测试人员让验收对话手动查收。两问两答都能对应到原问题，没有发送文件，也没有开启提醒。

这是单进程、内存里的订单样例。只验证了写入前失败的重试，没覆盖重启、多台服务器或者写成功后回执丢失。[离线复现代码](order-retry.mjs)用 Node.js 24 就能运行，在仓库根目录执行 `node docs/order-retry.mjs`，无需安装 PeerFinch 或连接模型。
