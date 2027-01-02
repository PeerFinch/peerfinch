# One invitation, one follow-up · 用同一张邀请追问

[中文](#中文) · [English](#english)

## 中文

活动名单上只剩两个人，该发两条提醒。名单对了，提醒里却少了一个报名号。下面的七条记录都是虚构的，只核对名单，不联系任何人。

在同一台电脑的同一私人系统账号下打开两个可信对话。两边都需要本机工具和可区分的会话标识。首次使用要核验未签名的 PeerFinch v0.45 或更高版本。无需账号、后台接收或项目文件。

**可选，首问前告诉 A。**「明天还要核对名单。请在这个对话保留[找回和清理的方式](https://peerfinch.com/once-here.md)，先让我确认。」两边都需 v0.47 或更高版本。默认关闭，事后不能补开。A 私下保留首问回执，发追问仍需它。给 B 的邀请不能代替回执。

**1. 把下面两行发给 A。** 核对并确认问题，只把收到的一张私密邀请贴到 B。若 A 已结束等待，回 A 说「看答复」。

```text
活动报名按提交先后列出号码、联系人和状态。21 蓝 待确认，22 橙 待确认，23 紫 待确认，24 蓝 待确认，25 绿 待确认，22 橙 已确认，23 紫 已取消。每号看末次状态。只催待确认，每位联系人一条，列全对应号码。只拟名单，不发通知。我想先筛待确认，再按联系人只留首行。请另一对话检查谁会被误催，等我追问。
https://peerfinch.com/ask-twice.md
```

**2. 把改法给 A。** 确认这次追问，不用再贴邀请。B 答完首题后可在前台等一次，最多 60 秒。错过就回到原对话 B 说「看看追问」，再请 A「看追问答复」。

```text
我改成每号先取最后一行，再筛待确认，仍按联系人只留第一行。请刚才的对话逐号查漏，给出每条提醒应列的号码。
```

**3. 核对最后一版。** 22 已确认，23 已取消，都不用催。蓝有 21 和 24 两个待确认号，只留首行就会漏掉 24。应该给蓝列出 21、24，给绿列出 25，每个报名号恰好出现一次。

两位内部测试 Agent 用一张邀请跑通了这两轮。B 第一轮已经指出两种错误，第二轮用新规则逐号核对。首轮若已解决问题，直接用结果就好。

**隔天回原对话 A。** 两轮从首问创建起共用 24 小时，追问不会延长时限。到期后不能再读问答。B 和新对话都不能替 A 查答复或删除。

- **A 还保留回执。** 说「给我看追问答复」或「删除这两轮问答」。过期后仍可删除。
- **回执丢了，首问前选过找回。** 说「找出追问题面里有『只留第一行』的那一轮，给我看答复」。用你确认过的那轮问题里的词，不能按答案搜索。要删除时说「列出可清理的首问时间，我选一条再删」。过期后也能列时间和过期状态。选定一条后，须在列出后 5 分钟内确认删除。超时就重新列，时间相同不要猜。
- **既没回执，也没选找回。** PeerFinch 无法查回或单独删除这条记录。

**想保留原话？** 在 24 小时内回原对话 A 说「[把追问和答复的原话连同我的决定存到这个项目](https://peerfinch.com/keep-check.md)」。A 需要 v0.57+、稳定的对话标识和原回执。确认轮次、原文、标题、决定和项目文件夹。下次用新对话在原文件夹按标题找回，只会看到选中的一轮。

两个模型都能看到文字。本机明文保留到删除为止，聊天工具可能另存文字和私码。想换对话继续，可以趁结论还在时请 A 在项目文件夹里[单独保存判断和下一步](https://peerfinch.com/decision.md)。这份记录可查看 7 天，需单独删除。

## English

Two names, two reminders. Even with the right recipients, one registration is missing. Use these seven fictional sign-up records to check the list without contacting anyone.

Use two trusted chats with local tools and distinct session IDs on one computer under the same private OS login. Verify the unsigned PeerFinch v0.45 or later on first use. No account, receiver or project files required.

**Optional, before sending the first question.** Tell A, “I’ll check this list tomorrow. Ask me to enable [lookup and cleanup in this chat](https://peerfinch.com/once-here.md).” Both chats need v0.47+. This is off by default and can’t be added later. A keeps the private receipt needed to send the follow-up. B’s invitation can’t replace it.

**1. Paste both lines in A.** Approve the question and paste only the private invitation in B. If A stopped waiting, ask A for the reply.

```text
Event sign-ups show ID, contact and status, oldest first. 21 Blue pending, 22 Orange pending, 23 Purple pending, 24 Blue pending, 25 Green pending, 22 Orange confirmed, 23 Purple cancelled. Use each ID’s latest status. Include only pending IDs. List them all in one reminder per contact. Do not contact participants. My plan is to keep the first pending row per contact. Ask another chat who would get a reminder by mistake. Wait for my follow-up.
https://peerfinch.com/ask-twice.md
```

**2. Give A the revision.** Approve the follow-up. Keep the original invite. B can wait once for up to 60 seconds after answering. If that wait ended, say “Check my follow-up” in B, then ask A for the second answer.

```text
I now take the last row per ID, filter pending rows and still keep the first per contact. Ask the same chat to check for missing IDs and list the IDs for each reminder.
```

**3. Check the final list.** Orange confirmed 22 and Purple cancelled 23. Both drop out. Keeping just one row per contact loses Blue’s second pending registration. Blue needs 21 and 24 together, Green needs 25. Each pending ID appears exactly once.

In our internal two-agent run B already spotted both errors in the first pass. The second pass checked the revised rule against all five IDs. Stop after one answer if it settles the question.

**Tomorrow, return to the original chat A.** Both rounds share a 24-hour access window from the first question. The follow-up doesn’t extend it. After expiry you can’t read either round. Neither B nor a new chat can retrieve or delete the record for A.

- **A still has the receipt.** Say “Show the follow-up answer” or “Delete both rounds.” Deletion still works after expiry.
- **A lost the receipt and you opted in before asking.** Say “Show the answer to the follow-up that mentioned ‘first per contact’.” Use words from that round’s approved question. Answers aren’t searchable. To delete, say “List the times I asked so I can choose one.” Even after expiry, A can list first-question times and expiry status. Choose one unambiguous entry and confirm deletion within 5 minutes of listing it. After that, ask for a fresh list.
- **No receipt and no prior opt-in.** PeerFinch can’t retrieve or individually delete this record.

**Want the exact words?** Within 24 hours ask the original chat A to [keep the follow-up, its answer and your decision](https://peerfinch.com/keep-check.md). A needs v0.57+, a stable chat ID and its receipt. Confirm the round, quotes, title, decision and folder. Later, ask a new chat in that folder for the title. Only the chosen round is in the note.

Both models see the text. Local plaintext remains until removed. Chat tools may retain text and codes. To continue in another chat, ask A to [save the decision and next check separately](https://peerfinch.com/decision.md) in the project folder while the conclusion is available. That note is readable for seven days and needs separate deletion.

## 核对名单 · Check the result

| 名单 / Draft | 蓝 / Blue | 橙 / Orange | 紫 / Purple | 绿 / Green | 提醒条数 / Messages | 正确覆盖 / Pending IDs covered |
| --- | --- | --- | --- | --- | --- | --- |
| 初稿 / Original | 21 | 22 | 23 | 25 | 4 | 2 of 3 |
| 改法一 / Latest state only | 21 | — | — | 25 | 2 | 2 of 3 |
| 改法二 / Group all pending IDs | 21, 24 | — | — | 25 | 2 | 3 of 3 |

## 复测 · Reproduce

在仓库根目录用 Python 3.10 或更高版本复测。脚本模拟答复并枚举五个报名号的全部 3,125 种去向，只有一种分配符合规则。

From the repository root with Python 3.10+, run the scripted example. Each ID goes to one of four contacts or no one. Exactly one of 3,125 assignments meets the rules.

```sh
python3 -I -B tests/registration_review.py --show
```

加上 `--cli /path/to/peerfinch`，可以在 Linux 的临时用户目录验证即时追问、超时补取和删除。仅使用已核验的可执行文件。脚本里的答复是固定规则生成的，不衡量模型效果。

On Linux, add `--cli /path/to/peerfinch` with a verified executable to test an immediate follow-up, manual pickup after timeout and deletion in an isolated temporary home. This replay uses scripted answers. It measures no model performance.
