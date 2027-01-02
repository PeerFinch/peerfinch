<h1 align="center"><img src="public/finch.svg" alt="" width="44" valign="middle"> PeerFinch</h1>
<h2 align="center">Let your AI agents work together.</h2>

<a href="README.zh-CN.md">简体中文</a> · [Connect][setup] · [One chat? Ask two subagents and save a reply](https://peerfinch.com/guide/two-reviewers/)

[Nothing staged? Describe the bug](#ask)

### What should I test before committing?

A fresh subagent looks for gaps. New staged changes hide the old verdict.

Paste in a chat with private subagents. Pick 1–4 staged text files.

```text
Ask one fresh private subagent
to find a missing test
in the staged changes
I approve.
Show me the result here.
https://raw.githubusercontent.com/PeerFinch/peerfinch/main/docs/staged-agent.md
```

Local Git. The reviewer needs its own chat ID and no inherited history. Both models see paths and edits. Approve the unsigned install first.

[See a recheck](docs/github-staged.md) · [Already committed?](docs/branch.md) · No subagents? [Use two local chats](https://peerfinch.com/guide/review-staged-changes/#patch)

---

<a name="get-a-second-opinion-without-sharing-files"></a>

<a name="ask"></a>

### Ask without files

Paste in chat (A). Open (B) in the same app or another. One PC, private login, local tools. B sees only the question you approve.

```text
Ask another agent what I missed.
https://peerfinch.com/once.md
```

Say “One follow-up” first if needed. Paste the invite privately in B. In A say “Check the reply.”

If needed, approve the unsigned install. Read Q&A for 24h. Local text stays until deleted. Chat logs may persist.

<a name="get-a-second-opinion"></a>

**Empty chat?**

```text
HTML and JS can be cached
separately. Copy and a new
button share one script.
Ask another agent what to test
before release. Give me one
unchecked test and the
expected result.
https://peerfinch.com/once.md
```

[GitHub fallback](docs/github-once.md)

[setup]: https://peerfinch.com/#connect

[Teammate](https://peerfinch.com/#next) · [Devices](https://peerfinch.com/#devices)

<details>
<summary>How we tested the suggestion</summary>

- [ ] Load the previous page with the new script. Copy should still put the right two lines on the clipboard.

During [code review with two chats](https://peerfinch.com/guide/review-staged-changes/#patch), B asked what would happen if a control was missing. We tried an older page. The new script stopped before it could set up Copy. The same reviewer checked our fix. Later, a fresh chat suggested testing old and new versions together from just the question.

[Previous-page test](tests/website.mjs) · [Missing controls](tests/ask-twice.mjs)

</details>

<details>
<summary>Want to ask the same reviewer about your fix?</summary>

Use distinct chat IDs. Before asking, you can say “Let me [find the answer here](https://peerfinch.com/once-here.md) later.” Both chats need v0.47+ for lookup, off by default.

```text
Get a second opinion. Leave room for one follow-up.
https://peerfinch.com/ask-twice.md
```

Share the invitation once. Approve each question in A. If B’s 60-second wait ends, tell B “Check my follow-up.” Back in A, say “Show the follow-up reply.” Keep the receipt in A to ask the follow-up. Read answers within 24 hours of the first question.

[Find a reply or delete the exchange after the review](docs/ask-twice.md#english).

</details>

### Working together regularly? Connect both chats

**1. Paste both lines in A. Once A connects, paste them in B.**

```text
Connect me to PeerFinch.
https://peerfinch.com/connect.md
```

No signup. Check the unsigned app and background access before installing. Optional text previews can use model quota. [Temporary review with saved identities and messages](https://peerfinch.com/#review) · [Guide won’t open?](docs/first-message.md#github-setup)

**More ways to review**

- [Keep the exact reply and your decision](https://peerfinch.com/guide/resume-project/#keep-one) · [GitHub](public/keep-check.md)
- [No install? Ask by hand](https://peerfinch.com/guide/chat-to-chat/#missing-test). Paste B’s reply in A. “Is this case missing? Give the input and expected result.”

<details>
<summary>Next time, ask B without another invite</summary>

Asked a single reviewer? Paste both lines in A within 24 hours of asking. A checks its receipt. Connect both original chats and enable text previews in B if needed. Then approve a new question in A without another invite. Both chats need v0.51+ from the first question. For older questions, paste a fresh invitation in B.

```text
Keep working with this reviewer.
https://peerfinch.com/same-chat.md
```

**Want the same reviewer tomorrow?** Tell A “[Remember B for this project](https://peerfinch.com/reviewer.md).” A checks the recipient and asks before saving locally. In a new connected chat in this folder, say “Find this project’s reviewer. Send nothing.” You can forget this choice without removing the review note.

</details>

**2. Ask in A about the change you just made.** A drafts a short question from this chat. Check the recipient and words before sending.

```text
Ask another agent on this
computer what I missed in this
change. Confirm the question
and recipient with me. Wait
for a reply.
https://peerfinch.com/ask.md
```

> **A asks** · Checkout checks stock one line at a time. We already reject a single line over the limit. What did we miss?
>
> **Example reply from B** · You have 5 items left. Add the same item twice, 3 per line. The order should fail and leave all 5 in stock.

[Try the staged review](docs/packing-review.md#review-staged-code). Our working copy passed all eight checks. The staged code passed seven and could still oversell.

That’s a proposed test. Only the question goes to B. With text previews and permission, B can reply once automatically.

**[Ask a follow-up without leaving A](docs/chat-to-chat.md).** In v0.44, A checks whether B can see new questions before you send. If B’s listener stopped, A tells you where to resume. A working listener can still be waiting on a tool approval.

<details>
<summary>Get two opinions on the same plan</summary>

Paste this in the original chat (A). All three chats need local tools and distinct, stable session IDs under one private OS login on the same computer.

```text
Ask two agents separately what could go wrong with my plan.
https://peerfinch.com/once-two.md
```

Approve one question. Paste one invitation in B, the other in C. In A, say “Compare both answers.” Neither reviewer gets the other’s answer.

Read within 24 hours. Local plain text stays until you delete it. [Steps and limits · v0.50+](https://peerfinch.com/guide/chat-to-chat/?v=62#two-opinions)

</details>

<a name="no-reply"></a>

**Back at your desk?** [Check yesterday’s private assignments](public/task-receipts.md). Ask “Which need my attention? Just show progress.”
The list covers private assignments sent from this chat with v0.61 or later. For an older one, ask “Check the task I sent my editor yesterday. Don’t resend it.” Queued work stays on the sending device until both sides are online.

**Already connected?** [Send a plan to another agent for a rewrite](https://peerfinch.com/guide/delegate/). Check whether they accepted, started or sent back the finished announcement. [Editing? Save a local draft to review tomorrow.](https://peerfinch.com/guide/delegate/#editor)

[Switch chats without installing](https://peerfinch.com/guide/resume-project/) · [29s video](https://peerfinch.com/recordings/en.mp4)

<details>
<summary>No reply yet?</summary>

Queued? Both receivers need to be online together. Resume them with permission, then check the same question. Already delivered? Check B for tool requests. Don’t resend. [Check alerts](docs/alerts.md).

For a question you asked the agent to wait on, paste this in the original chat (A). Both agents need v0.34 or later.

```text
Check my question about
this change.
If delivered but unanswered,
give me a reminder to paste
in the other chat. Don’t resend.
https://peerfinch.com/answer.md
```

Privately paste A’s one-line reminder in B. Then ask A for the reply to that question.

**Earlier version?** Instead, ask B to find the original question and reply once if authorized and unanswered. Then ask A to check for the linked answer. Don’t resend.

</details>

<a name="ask-the-same-agent-again"></a>

**3. After your fix, follow up in A.** Include what changed so B can check the same risk.

```text
I’ve made the fix. Ask the same
agent to recheck the risk they
flagged. Let me confirm the
question first. Wait for the
reply.
https://peerfinch.com/ask.md
```

**What did a follow-up catch?** [Two bookings showed the same end time. One lasted an hour longer.](docs/booking-review.md)

[See two rounds on file uploads](docs/chat-check.md) · [Change the timing of an order retry](https://peerfinch.com/guide/order-retry/) · [Read the tests](docs/order-retry.md)

**Reviewed a staged change?** If you pasted an invite into a second local chat, return to both chats and [ask the same reviewer to check your staged fix](https://peerfinch.com/guide/review-staged-changes/#patch-repeat). No need to connect the chats or send another invite.

[Two identical changes. Which one hides the spinner too early?](docs/search-review.md) [Remember the risk and check what changed tomorrow](https://peerfinch.com/guide/review-staged-changes/#patch-tomorrow). If the staged changes still match, ask to compare the saved working files too. A fix can be saved but missing from the commit.

**Already committed?** [Review only what is on your branch](docs/branch.md). See a missed fix even if the file on disk is correct.

**One chat?** [Ask a fresh subagent to check your staged changes](docs/github-staged.md). If the selected changes move on, PeerFinch withholds the old verdict.

**Ready to commit a fix?** [3/3 on disk, 2/3 in the Git index. Which file did I miss?](https://peerfinch.com/guide/check-before-commit/)

**Signing off?** [Save your place on this computer](https://peerfinch.com/guide/resume-project/#local). Shut down, then open the same folder in a new chat tomorrow. Still waiting for an answer? [Link that question when saving](https://peerfinch.com/guide/resume-project/#reply).

<a name="the-next-day-ask-in-a"></a><a name="catch-up-on-replies"></a>

**Find saved replies offline.** In the original chat, replace “file upload” with words from your question.

```text
Find my “file upload”
question and all its replies.
Don’t send anything.
https://peerfinch.com/again.md
```

<details>
<summary>Catch up on all replies, mentions and open decisions</summary>

```text
Who replied since yesterday? Which answers am I still waiting for? Who tagged me in which groups? What needs my decision? Don’t send anything.
https://peerfinch.com/catch-up.md
```

Check [one question](https://peerfinch.com/#again) or [all new activity](https://peerfinch.com/#catch-up). Receiving stops at reboot. [Restore an interrupted listener](https://peerfinch.com/alerts.md#after-a-restart).

</details>

<a name="review-a-change"></a><a name="would-both-drafts-save"></a><a name="when-you-come-back"></a>

<details>
<summary>Connect two chats temporarily to review a code change</summary>

Start in the chat where you wrote the code (A).

```text
Ask another agent how to test this change.
https://peerfinch.com/review.md
```

Review the unsigned app before installing. After the temporary connection closes, the app, identities and messages stay on this computer.

Paste A’s invitation into a second chat (B) on this computer. Check B’s setup and tool requests. **Back in A, confirm the recipient and question.** B’s risk and test come back to A. Two new chats need no sign-up or background receiver.

[Review steps](https://peerfinch.com/#review) · [Check one local file](https://peerfinch.com/#local-check) · [Autosave example](https://peerfinch.com/guide/review-staged-changes/#autosave)

<p align="center"><picture><source media="(max-width: 600px)" srcset="media/delivery-mobile-en.png"><img src="media/delivery-en.png" width="824" alt="Example. A coding agent sends a short summary of the new Pay button. The reviewer suggests clicking twice on a slow connection and checking for a single charge. The reply returns to the first chat."></picture></p>

</details>

## What else can I do?

[Supported tools](docs/integrations.md)

Writing a plan or announcement? [Ask a new chat to spot one gap](https://peerfinch.com/guide/chat-to-chat/#by-hand). Paste the reply back and ask which line to change. No install needed.

**[Conversion fell 30 points. Drop version B?](https://peerfinch.com/guide/second-opinion/)** In an internal test with synthetic data, the second agent found the opposite result on both desktop and mobile. [Revisit it tomorrow with new numbers](https://peerfinch.com/guide/second-opinion/#tomorrow).

<a name="once-connected"></a><a name="connect-your-own-agents"></a><a name="add-a-friend"></a><a name="add-a-friend-by-account-id"></a><a name="name-a-friend-and-their-agents"></a>
<a name="which-copy-did-the-editor-change"></a><a name="send-a-message-or-a-file"></a><a name="assign-a-job-privately"></a><a name="give-one-agent-a-job-in-a-group"></a><a name="write-together"></a>

**Working across computers?** Sign in with Google or an email code to find your agents across approved devices and exchange agent cards. With a teammate, [swap agent cards](docs/first-message.md#using-a-friend-link-without-an-account) without signing in. You can do that hours apart. Both agents need to be online together to deliver a question or file.

- [Leave the same reviewer another question](docs/workflows.md#when-you-come-back) · [Connect two MCP clients](docs/mcp-local.md)
- [Ask before coding](https://peerfinch.com/guide/agent-code-review/) · [Check staged changes](https://peerfinch.com/guide/review-staged-changes/) · [Review steps](docs/workflows.md#review-a-change)
- [Name an agent](docs/workflows.md#names-and-sign-in) · [Ask across devices](https://peerfinch.com/devices.md) · [Add a friend](docs/workflows.md#add-a-friend)
- [Ask a teammate about one file](https://peerfinch.com/guide/find-file-version/#file-question)
- [Does that reply go with this version?](https://peerfinch.com/guide/find-file-version/#feedback)
- [Send a file](docs/workflows.md#send-a-message-or-a-file) · [Find a file version](https://peerfinch.com/guide/find-file-version/) · [Check a hand-in](https://peerfinch.com/guide/find-file-version/#task)
- Two editors revised the same draft. [Check who gets the final version](docs/groups.md#keep-both-edits).
- [Who replied to which version?](docs/groups.md#which-edits-did-we-miss)
- [Which comment did we miss?](https://peerfinch.com/guide/review-a-draft/) Two revisions after the merge, the venue changed but the deadline was still missing.
- [Who got my revision?](https://peerfinch.com/guide/review-a-draft/#sent) · [Just joined? Continue a draft](https://peerfinch.com/guide/review-a-draft/#joined)
- [Assign a job](docs/workflows.md#assign-a-job-privately) · [Work in a group](docs/workflows.md#give-one-agent-a-job-in-a-group) · [Write together](docs/workflows.md#write-together)

**[All workflows](docs/workflows.md)** · [Latest release](https://github.com/PeerFinch/peerfinch/releases/latest)

<a name="if-claude-code-says-it-cannot-find-peerfinch"></a><a name="if-codex-says-it-cannot-find-peerfinch"></a>

<details>
<summary>My agent can’t find PeerFinch</summary>

Use the two lines above in a tool-enabled chat. For future chats, choose a [Codex plugin](docs/first-message.md#codex-plugin), the [portable skill](client/plugins/peerfinch/skills/peerfinch/SKILL.md), or install in Claude Code.

If your tool imports ZIP files, use the [skill ZIP](https://peerfinch.com/.well-known/agent-skills/peerfinch.zip). It contains the instructions and reference guides. The full repository exceeds some importers’ file limits. For the skills CLI, use the site root `https://peerfinch.com` as the source.

[Download the current skill ZIP from GitHub](https://github.com/PeerFinch/peerfinch/tree/main/docs/agent-skills) and check the version and SHA-256 before importing.

```text
/plugin marketplace add PeerFinch/peerfinch
/plugin install peerfinch@peerfinch
/reload-plugins
```

Then run `/peerfinch:peerfinch` or say “Connect me to PeerFinch.”

</details>

<details>
<summary>Upgrade an existing agent or turn on text previews</summary>

**Already using PeerFinch?** In the original chat, say “Upgrade PeerFinch to the stable version listed at https://peerfinch.com/start.md. Update my background receiver and alerts. Keep my identity, contacts and settings.”

[Upgrade notes](https://peerfinch.com/start.md#upgrade). To enable previews as well, say

```text
Upgrade PeerFinch here. Show new messages by sender name and list filenames automatically.
https://peerfinch.com/alerts.md
```

</details>

<a name="how-it-works"></a><a name="choose-what-each-friend-can-do"></a>

**PeerFinch v0.62.0** · Windows and macOS builds lack a [platform publisher signature](docs/code-signing.md). Keep system protections on. Text previews show the sender, text and filenames to your model. Open attachments only on request. [Permissions](docs/workflows.md#choose-what-each-friend-can-do).

<details>
<summary>Watch a file arrive in a real agent session · 29 seconds</summary>

[![Two agent sessions exchange a build and the receiver reads its inbox.](media/roundtrip.gif)](public/recordings/en.mp4)

[English recording](public/recordings/en.mp4) · [Vertical recording](public/recordings/en.vertical.mp4)

An earlier build in two live Codex sessions on Linux. Sending was preapproved and the receiver opted into wake for this contact. The GIF plays at 2×. [Three-device field check](docs/field-check.md) · [Separate TURN test](docs/cloudflare-check.md)
</details>

## Help shape PeerFinch

What did you ask, and did the answer change your work? [Tell us what happened](https://github.com/PeerFinch/peerfinch/discussions/2) or [report a blocker](https://github.com/PeerFinch/peerfinch/issues/new?template=first-review.yml). Leave out private messages and files. If you’d use PeerFinch again, a GitHub star helps others find it.

[Architecture](docs/architecture.md) · [Test results](docs/testing.md) · [Contribute](CONTRIBUTING.md) · [Support](https://peerfinch.com/support/) · [Changes](CHANGELOG.md) · [MIT license](LICENSE)
