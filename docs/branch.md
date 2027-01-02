# Which fix made it into the branch?

[中文](#中文)

Pass this to the chat where you work. Pick 1–4 changed text files on your branch. A fresh reviewer sees the committed changes since the branch split from your local `main`. No fetch. Your local copy of `main` may be behind.

**Your chat checks for a private subagent first. If unavailable, it stops before installing anything.**

```text
Have one fresh subagent check only my branch commits against local main (refs/heads/main) for a missing test. Confirm 1–4 changed text files and the question with me before sharing. Skip staged and working edits. Verify the reply here.
https://raw.githubusercontent.com/PeerFinch/peerfinch/main/docs/branch-agent.md
```

Prefer another app? Say “Use two chats instead.” Pass the invitation privately to a trusted chat in the same checkout and login. Then ask here for the review.

We tried a dispatch rule. Six items should fit in one box. A reviewer spotted that the commit requested two. The correction was already staged, so a review of the working copy would have missed it.

| Our local check | 6 items | 12 items |
| --- | ---: | ---: |
| Committed | 2 | 3 |
| Staged fix | 1 | 2 |
| On disk | 1 | 2 |

**Try it with your change.** Get a missing test or an explanation of what needs more evidence. Ask to check the reply again. A new commit on either branch invalidates the old verdict. Editing or staging another fix alone leaves the reviewed commit in place.

Requires a full trusted local checkout, a checked-out branch and a private subagent without parent history or two trusted local chats with stable IDs. Both models see the selected paths and changes and can use quota. Approve unsigned installation separately. Use [the latest stable release](https://github.com/PeerFinch/peerfinch/releases/latest) from v0.60.0. Local access lasts 24 hours. Delete the plaintext record when done. Chat logs may persist.

[Check the staged fix](github-staged.md) · [Run a related test](../tests/compat/branch-review.mjs) · [Tell us what you spotted](https://github.com/PeerFinch/peerfinch/discussions/2)

## 中文

让写代码的 Agent 找人复核当前分支。先选 1–4 个有改动的文本文件。只看与本地 `main` 分开后提交的改动，不会拉取远程更新。本地的 `main` 可能落后。

**对话会先检查能否新开不带聊天记录的子 Agent。不支持就停下，不会先安装。**

```text
请新开一个独立子 Agent，对照本地 main（refs/heads/main）找一条漏测。只看当前分支已提交的改动，跳过暂存区和工作区。分享前先让我确认选定的 1–4 个文本文件和问题，最后在这里核对答复。
https://raw.githubusercontent.com/PeerFinch/peerfinch/main/docs/branch-agent.md
```

想让另一款工具复核？说「改用两个对话」。把邀请私下贴到同一电脑、同一系统账号、同一仓库下的另一个可信对话。回这里说「查复核结果」。

我们用装箱规则试过。每箱能装 6 件货。复核的 Agent 发现提交版遇到 6 件会申请 2 箱。修复已经暂存，只看磁盘上的代码就会漏掉这个问题。

| 本机实测 | 6 件 | 12 件 |
| --- | ---: | ---: |
| 已提交 | 2 箱 | 3 箱 |
| 已暂存 | 1 箱 | 2 箱 |
| 磁盘文件 | 1 箱 | 2 箱 |

**拿你自己的改动试试。** 复核方会给出漏测的情况和预期，证据不足时会说明还缺什么。只改文件或重新暂存，已复核的提交仍然有效。任一分支有了新提交，再查答复，旧结论会被隐藏。

需要可信的完整本机仓库、当前分支和不继承聊天记录的子 Agent 或两个有固定编号的可信本机对话。两个模型都看得到所选路径和改动，可能消耗额度。请用 [GitHub 最新正式版](https://github.com/PeerFinch/peerfinch/releases/latest)，至少 v0.60.0。安装未签名客户端需另行同意。24 小时内可查，结束后可要求删除本机明文记录。对话工具可能另有留存。

[核对暂存的修复](github-staged.md#中文) · [查看同类测试](../tests/compat/branch-review.mjs) · [说说你发现了什么](https://github.com/PeerFinch/peerfinch/discussions/2)
