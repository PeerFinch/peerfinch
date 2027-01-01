# One invitation, one follow-up · 用同一张邀请追问

[中文](#中文) · [English](#english)

## 中文

活动名单上只剩两个人，该发两条提醒。名单对了，提醒里却少了一个报名号。下面的七条记录都是虚构的，只核对名单，不联系任何人。

在同一台电脑的同一私人系统账号下打开两个可信对话。两边都需要本机工具和可区分的会话标识。首次使用要核验未签名的 PeerFinch v0.45 或更高版本。无需账号、后台接收或项目文件。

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

**记录会留多久？** 两个模型都能看到文字。两轮从首问创建起共用 24 小时访问期，本机明文保留到删除为止。请 A「删除这两轮问答」可以清除 PeerFinch 的这条记录。聊天工具自己的历史可能保留文字和私码。还有明天要查的事，可以在项目文件夹里请 A [单独保存判断和下一步](https://peerfinch.com/decision.md)。

## English

Two names, two reminders. Even with the right recipients, one registration is missing. Use these seven fictional sign-up records to check the list without contacting anyone.

Use two trusted chats with local tools and distinct session IDs on one computer under the same private OS login. Verify the unsigned PeerFinch v0.45 or later on first use. No account, receiver or project files required.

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

**What stays on the computer?** Both models see the text. The two rounds share a 24-hour access window from the first question. Local plaintext remains until removed. Ask A to remove both rounds to clear the PeerFinch record. Your chat tools may keep text and codes in their own history. For unfinished work, ask A to [save a separate decision and next check](https://peerfinch.com/decision.md) in the project folder.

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
