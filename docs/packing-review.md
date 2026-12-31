# Would you ship six gears from a stock of five?

In an internal blind test, one agent asked a second agent to review a synthetic order checker. The reviewer saw the requirements and the staged addition to `shipping/packing.py`. The working copy and expected verdict were withheld.

The author had already fixed the working file. It passed **8/8** checks. The staged `can_pack` passed **7/8**. The reviewer found that two lines of three gears each passed against the same five gears and replied `block`. The author received the finding and explicitly staged the fix. The first result became `changed`. In the same chat, the reviewer revisited the finding and replied `pass`. Each line now deducts its quantity from a private copy of the stock. The first result stayed `changed`.

## Replay locally

From the source root, use Python 3.10+, system Git and a trusted local PeerFinch CLI with `patch` support.

```sh
PEERFINCH_BINARY=/absolute/path/to/peerfinch python3 -I tests/packing_review.py
```

The [replay](../tests/packing_review.py) scripts both chats and **presets both verdicts**. It exercises real Git and CLI calls in a disposable checkout with a private home, offline. It compares source bytes and runs only the two built-in functions. Expect `7/8`, `8/8`, `block`, then `8/8` and `pass`. It also checks that forgetting both reviews makes both results unavailable.

To try this eight-check example, open two chats under one OS login in the same trusted checkout. Ask the first to [request a staged review](https://peerfinch.com/patch.md) of specific files. Paste its invitation into the second chat and confirm the selection. This example starts a separate review after staging the fix.

<a name="recheck"></a>

## One invitation, three staged versions

In a separate internal test on Linux, two live Codex chats reviewed a synthetic `packing.py` with one invitation. The reviewer caught an order for **half a gear**. Adding cases for `0.5` and `True` brought the suite to eleven checks. Even the author's initial working copy passed only **9/11**.

| Staged revision | Checks passed | Reviewer's finding |
| --- | --- | --- |
| Check each line alone | 7/11 | `block` · With one item left, two lines requesting one each both pass. |
| Remember just the previous item | 8/11 | `block` · Put a box between two lines of three gears. The second line sees all five gears again. |
| Track stock per item on a copy and require positive integers | 11/11 | `pass` · Two gears, one box and three more gears fit exactly. Input stock stays intact. |

Each time the author staged a fix, the old finding disappeared. Both original chats approved the same scope again. The [author requested the next round](https://peerfinch.com/recheck.md) and the [reviewer picked it up](https://peerfinch.com/recheck-review.md). Each round replaced the previous question and answer in one local record. The original 24-hour deadline held. Neither chat started a receiver.

**Scripted replay requires PeerFinch v0.43+** and the same Python and Git setup as above.

```sh
PEERFINCH_BINARY=/absolute/path/to/peerfinch python3 -I tests/packing_review.py --recheck
```

The script presets approvals and verdicts. It checks all three staged versions against built-in functions, rejects stale replies and compares the final working copy with the index. Reverting the working copy gives `different_files` while the staged pass remains valid. Staging the reversion returns only `changed`. The original result code erases the single review. The replay never executes checkout or message text.

## What if you close both chats?

[Save the scenario](https://peerfinch.com/guide/review-staged-changes/#patch-tomorrow) in the original chat while the answer still matches. One example is “With five gears left, two lines of three must fail together. Check the stock after rejection.” Confirm the summary and selected paths. Another chat under the same login can recover the scenario in this folder for seven days. It gets no authority to reopen the old review.

Our [four-session test](../tests/compat/next-day.mjs) uses scripted answers in a temporary project. After we delete the first review and stage the fixed file, the ordinary working-file comparison says `unchanged`. The staged comparison says `changed`. A fresh review checks the risk again. A final case leaves out a helper the reviewer needs. The reviewer can now return `unverified` with the evidence gap, ending the wait.

## 中文

一次内部盲测使用合成订单。第二个 Agent 只看需求和暂存改动，发现库存 5 件时，两行各 3 件都能通过。工作文件已通过 8 项检查，暂存版只过了 7 项。作者收到 `block` 后重新暂存修复，旧结果变为 `changed`，同一复核方在原对话中针对之前的问题再审，给出 `pass`。

上面[第一条命令](#replay-locally)可离线复现这八项检查。两个对话和结论由脚本预设，Git 和 CLI 真实运行。这个例子在重新暂存后单独发起第二次复核，最后验证两份结果删除后都无法读取。

### 一次邀请，三轮复核

另一次内部实测中，同一台 Linux 电脑上的两个真实 Codex 对话只用一次邀请，就复核了三版模拟订单代码。复核方发现竟能买 **半个齿轮**。补测 `0.5` 和 `True` 后，一共 11 项检查，起初的工作文件也只通过了 9 项。

1. **暂存版 7/11，要求修复。** 库存只剩 1 件，分两行各买 1 件，逐行检查竟然都通过。
2. **暂存版 8/11，仍需修复。** 第一版修复只记住上一行商品。买 3 个齿轮、1 个箱子，再买 3 个齿轮，最后一行又看到了全部 5 个齿轮。
3. **暂存版 11/11，通过。** 用库存副本按商品逐项扣减，只接受正整数。先买 2 个齿轮和 1 个箱子，再买 3 个齿轮，刚好够，原库存不变。

每次暂存修复后，旧结论都会隐藏。两边在原对话分别重新确认范围，[提问方发起下一轮](https://peerfinch.com/recheck.md)，再请[复核方查看](https://peerfinch.com/recheck-review.md)。新问答替换上一轮记录，仍在首次提问 24 小时后失效。全程无需启动接收程序。

**三轮脚本回放需要 PeerFinch v0.43 或更高版本。** 运行[带 `--recheck` 的命令](#recheck)。授权和结论由脚本预设，只运行内置函数。最后仅回退工作文件时，暂存版仍通过。把回退也加入暂存区后，只返回 `changed`。原来的结果码可以删除这唯一一份复核记录。

### 关掉两个对话后怎么继续？

如果要关电脑，先在原对话[保存检查场景](https://peerfinch.com/zh/review-staged-changes/#patch-tomorrow)。比如「库存只剩 5 件时，两行各要 3 件应当一起失败。检查拒单后库存是否不变。」确认摘要和文件名后，七天内可在本机同一系统账号下，用新对话打开同一文件夹找回进度。原答复仍保留在原来的对话权限范围内。

[四个隔离会话的测试](../tests/compat/next-day.mjs)还验证了一个容易忽略的细节。删除原复核、只把修复加入暂存区，工作文件没有变，准备提交的内容却变了。新对话能发现这个变化，再针对原来的风险做一次新复核。如果所选改动缺少判断依据，复核方也能回报还缺什么，提问方就可以结束等待。
