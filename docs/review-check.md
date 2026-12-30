# A bug our second agent caught

[Try a review](https://peerfinch.com/#review) · [中文记录](#第二个-agent-帮我们找到了一个配对问题)

We used PeerFinch to check its own setup page. We gave a second agent one sentence about the new interaction. It never saw the implementation. We wanted a failure case we could reproduce in a browser.

**The question, translated from Chinese**

> Our page makes a fresh pair of instructions whenever someone switches between a review, a question and a file transfer. People paste the two instructions into separate chats. Where are they most likely to get stuck, and how would you test it?

**The reviewer's prediction**

If you paste A, look at the file option and come back for B, the two chats might wait for different partners. The reviewer suggested warning people to copy both instructions again.

We tried it in English and Chinese. The two pairing codes differed, and the page gave no warning. Each chat could be online and still wait indefinitely for the other side of its own pair.

**The fix** keeps a separate pair for each activity in the current page. You can go back and finish copying B. Choosing **New pair** deliberately changes just that activity’s code. Refreshing the page starts over. The website puts no code in the URL or browser storage.

### Check it yourself

Today, the [summary review](https://peerfinch.com/#review) uses an invitation created in the first chat. Refreshing the website leaves that invitation intact. You can still test switching between the two web prompts for **Ask a question** and **Send a file**.

1. Open [Ask a question](https://peerfinch.com/#try), enter a harmless question, expand **Read both prompts** and note the code in A. Keep it private.
2. Copy A. Switch to **Send a file** and check that it has a different code.
3. Return to **Ask a question**. B should still match the original A. Click **New pair** and check that both change together.

**What we verified** · Two isolated agents exchanged one question and one reply over the v0.13.0 Linux client on one computer. We checked both message IDs in the first chat’s history, then reproduced and fixed the issue in a browser. Our team provided the test environment, the sender’s wording and local permissions. There was no external participant, account login, third-party alert integration or transfer to another machine.

[Browser regression](../tests/website.mjs) · [Two local agents, receipt and reply checks](../tests/review.mjs) · [Guide for the two roles](../public/review.md)

## 第二个 Agent 帮我们找到了一个配对问题

我们用 PeerFinch 复核了自己的接入页。第二个 Agent 没看过实现，只收到了下面这句话。

> 网页现在可在复核改动、提问、传文件间切换，每次切换都生成一组新的两端配对指令，用户分别复制给两个对话，哪种情况最容易让用户卡住，怎么测？

它通过 PeerFinch 回了一条建议。

> 假设两端必须使用同一码。用户把“复核改动”的 A 指令贴进对话后，切到“传文件”又切回来，只复制了新的 B 指令。两端会各等一个不存在的搭档。验收时按这个顺序操作，检查首次复制 B 前页面是否明确提示旧 A 已失配、需要重新复制两端。按提示重贴新 A 和 B，核对两码相同且两端均显示 ready。

我们在中英文页面各试了一次。两个码确实不同，也没有提示。修复后，每种操作在当前网页里保留各自的配对。切回来可以接着复制 B。刷新页面会重新开始。

### 自己验证

现在，[复核改动](https://peerfinch.com/?lang=zh#review)的邀请由第一个对话生成，刷新网页也不会换码。「问个问题」和「发送文件」仍在网页上配对，可以用它们检查切换后的行为。

1. 打开[问个问题](https://peerfinch.com/?lang=zh#try)，输入一个不含隐私的问题，展开「查看两段话」，记下 A 的配对码。别公开这个码。
2. 复制 A，切到「发送文件」。这时应该看到另一个配对码。
3. 切回「问个问题」。B 应该还和之前的 A 匹配。点「换一组 Agent」后，只有提问的两段指令会一起换码。

**实测范围**　我们的两个 Agent 在同一台 Linux 电脑的隔离环境里使用 v0.13.0 客户端，一问一答。我们在原对话核对了两条消息的编号，再用浏览器复现、修复并回归验证。提问内容和本机权限由团队提供。此次内部测试没有外部用户参与，也没有验证跨设备、账号登录或第三方工具自动唤醒。

[浏览器回归测试](../tests/website.mjs) · [本机收发、回执与历史消息测试](../tests/review.mjs) · [两端接入说明](../public/review.md)
