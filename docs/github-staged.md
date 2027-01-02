# Review staged changes in one chat

[中文](#中文)

Already committed? [Check this branch](branch.md)

Use the same chat that wrote the change. You need a tool that can start a private subagent without passing it this chat. Both need local Git on the same trusted computer with a private login.

**Copy both lines.** You choose 1–4 staged text files and approve the question before the reviewer sees the changes.

```text
Ask one fresh private subagent to find a missing test in the staged changes I approve. Show me the result here.
https://raw.githubusercontent.com/PeerFinch/peerfinch/main/docs/staged-agent.md
```

If your tool asks, approve only a verified [official release](https://github.com/PeerFinch/peerfinch/releases/latest) (v0.59.0 or newer). Separate approval for unsigned software. Both models see the selected paths and changes. Model usage and chat logs can apply. Local access lasts 24 hours. Ask to delete the local record when done.

**What to look for.** You get a risk and a specific test, or an explanation of what the reviewer couldn’t verify. Ask for the result again after restaging a different change. PeerFinch should withhold the old verdict. Editing a file on disk alone doesn’t change the staged version.

**After a fix** (v0.60+). Say “I restaged. Ask a fresh subagent to check that risk again.” Confirm the paths and question. No change to the selected staged edits? No new review starts. Switching chats? Ask to save the risk in this project before restaging. It stays available here for seven days. [How this works](../public/patch-revisit.md)

#### We tried it with a booking change

The rule rounds up the day’s total once. A reviewer asked about two one-minute bookings in the same room. We ran the case, then checked a 61-minute booking. The first fix caught one case and missed the other.

| Charged hours | 1 + 1 min | 61 min |
| --- | ---: | ---: |
| Original | 2 | 2 |
| First fix | 1 | 1 |
| After both tests | 1 | 2 |

[See the regression test](../tests/compat/patch-helper-return.mjs) · [Only have two regular chats?](github-once.md)

**Did your review change what you shipped?** [Tell us](https://github.com/PeerFinch/peerfinch/discussions/2) what app you used, whether a reply came back and whether you tried it again. Keep code, file names, invitation codes and screenshots private.

## 中文

已提交？[复核分支](branch.md#中文)

请写代码的 Agent 在当前对话里找人复核。工具需要能新开一个不继承原对话的独立子 Agent。两边在同一台电脑、同一私人系统账号下，使用同一个可信 Git 仓库。

**把这两行一起贴进去。** 先选 1–4 个暂存的文本文件，确认要问什么。

```text
先让我确认文件，再新开一个私密子 Agent，找出这次暂存改动漏测了什么。把答复带回这里。
https://raw.githubusercontent.com/PeerFinch/peerfinch/main/docs/staged-agent.md
```

只用 GitHub 最新正式版，至少 v0.59.0。安装未签名程序需另行同意。同标签下载，按发布页核对 ZIP 大小，按 patch-install.md 和 SHA256SUMS 核对哈希。运行前按 installed.md 核对程序大小与 SHA-256。不符就停，不降级。

两个模型都能看到选中的路径和改动，可能消耗模型额度。24 小时内可查，事后可要求删除本机记录。对话工具可能另存历史。

**留意两件事。** 复核方会指出风险和一个具体测法，证据不足时会说明缺什么。如果重新暂存了不同的改动，再问一次「刚才的复核结果呢」，应该看不到旧结论。只改磁盘文件不会改变暂存版本。

**改完后**（v0.60+），说「我重新暂存了，请新开一个子 Agent 复核这条风险」。核对文件和问题。选中的暂存改动没变，就不会再发起复核。准备换对话时，先在重新暂存前说「把这条风险留在项目里」，七天内可以接着查。[复核说明](../public/patch-revisit.md)

#### 我们用计费代码试了一次

会议室按一天的总时长收费，不足一小时按一小时算。子 Agent 问「同一间房连续订两次，每次一分钟呢？」我们跑完这条，又测了单次 61 分钟。第一次修复只解决了前者。

| 收费时长 | 1 + 1 分钟 | 61 分钟 |
| --- | ---: | ---: |
| 初版 | 2 小时 | 2 小时 |
| 第一次修复 | 1 小时 | 1 小时 |
| 两条都通过 | 1 小时 | 2 小时 |

[查看回归测试](../tests/compat/patch-helper-return.mjs) · [只有两个普通对话？](github-once.md)

**这次复核改变了你的提交吗？** 欢迎[告诉我们](https://github.com/PeerFinch/peerfinch/discussions/2)用的工具、能否取回答复、后来有没有再用。请勿贴代码、文件名、邀请码或截图。
