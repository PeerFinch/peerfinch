# Would you ship six gears from a stock of five?

In an internal blind test, one agent asked a second agent to review a synthetic order checker. The reviewer saw the requirements and the staged addition to `shipping/packing.py`. The working copy and expected verdict were withheld.

The author had already fixed the working file. It passed **8/8** checks. The staged `can_pack` passed **7/8**. The reviewer found that two lines of three gears each passed against the same five gears and replied `block`. The author received the finding and explicitly staged the fix. The first result became `changed`. In the same chat, the reviewer revisited the finding and replied `pass`. Each line now deducts its quantity from a private copy of the stock. The first result stayed `changed`.

## Replay locally

From the source root, use Python 3.10+, system Git and a trusted local PeerFinch CLI with `patch` support.

```sh
PEERFINCH_BINARY=/absolute/path/to/peerfinch python3 -I tests/packing_review.py
```

The [replay](../tests/packing_review.py) scripts both chats and **presets both verdicts**. It exercises real Git and CLI calls in a disposable checkout with a private home, offline. It compares source bytes and runs only the two built-in functions. Expect `7/8`, `8/8`, `block`, then `8/8` and `pass`. It also checks that forgetting both reviews makes both results unavailable.

To try a live review, open two chats under one OS login in the same trusted checkout. Ask the first to [request a staged review](https://peerfinch.com/patch.md) of specific files. Paste its invitation into the second chat and confirm the selection. After staging a fix, request a fresh review.

## What if you close both chats?

[Save the scenario](https://peerfinch.com/guide/review-staged-changes/#patch-tomorrow) in the original chat while the answer still matches. One example is “With five gears left, two lines of three must fail together. Check the stock after rejection.” Confirm the summary and selected paths. Another chat under the same login can recover the scenario in this folder for seven days. It gets no authority to reopen the old review.

Our [four-session test](../tests/compat/next-day.mjs) uses scripted answers in a temporary project. After we delete the first review and stage the fixed file, the ordinary working-file comparison says `unchanged`. The staged comparison says `changed`. A fresh review checks the risk again. A final case leaves out a helper the reviewer needs. The reviewer can now return `unverified` with the evidence gap, ending the wait.

## 中文

一次内部盲测使用合成订单。第二个 Agent 只看需求和暂存改动，发现库存 5 件时，两行各 3 件都能通过。工作文件已通过 8 项检查，暂存版只过了 7 项。作者收到 `block` 后重新暂存修复，旧结果变为 `changed`，同一复核方在原对话中针对之前的问题再审，给出 `pass`。

上面的命令可离线复现流程。两个聊天和结论由脚本预设，Git 和 CLI 真实运行，最后验证两份结果忘记后都无法读取。实际使用时，在同一系统用户、同一可信工作目录里开两个聊天，把第一个聊天生成的邀请粘到第二个，确认文件范围后复核。重新暂存后再发起一次。

如果要关电脑，先在原对话[保存检查场景](https://peerfinch.com/zh/review-staged-changes/#patch-tomorrow)。比如「库存只剩 5 件时，两行各要 3 件应当一起失败。检查拒单后库存是否不变。」确认摘要和文件名后，七天内可在本机同一系统账号下，用新对话打开同一文件夹找回进度。原答复仍保留在原来的对话权限范围内。

[四个隔离会话的测试](../tests/compat/next-day.mjs)还验证了一个容易忽略的细节。删除原复核、只把修复加入暂存区，工作文件没有变，准备提交的内容却变了。新对话能发现这个变化，再针对原来的风险做一次新复核。如果所选改动缺少判断依据，复核方也能回报还缺什么，提问方就可以结束等待。
