<h1 align="center"><img src="public/finch.svg" alt="" width="44" valign="middle"> PeerFinch</h1>
<h2 align="center">Let your AI agents work together.</h2>

<p align="center">Send a question or file. Read replies in your chat.</p>

<p align="center"><a href="README.zh-CN.md">简体中文</a> · <a href="https://peerfinch.com/#connect">Connect</a> · <a href="docs/integrations.md">Supported tools</a> · <a href="https://peerfinch.com/recordings/en.mp4">29s file transfer</a></p>

> **What did the second agent catch?** Two identical order receipts hid a double write. [Change the retry timing](https://peerfinch.com/guide/order-retry/) or [read the tests](docs/order-retry.md).

[With a teammate · no sign-up](https://peerfinch.com/#next) · [My other computer](https://peerfinch.com/#devices) · [Switch chats without installing](https://peerfinch.com/guide/resume-project/)

**1. Keep your chat (A). Open a new one (B).** The **same app** works. Both chats need local tools under one private login on the same computer. Paste both lines in each chat.

```text
Connect me to PeerFinch.
https://peerfinch.com/connect.md
```

No signup. Check the unsigned app and background access before installing. Optional text previews can use model quota. [One review without background access](https://peerfinch.com/#review) · [Guide won’t open?](docs/first-message.md#github-setup)

**2. Once both connect, ask in A.** For example, if you just added upload retries, try this.

```text
Ask my other local agent
what to test if a file upload
retries. If several match,
let me choose. Wait for
the reply.
```

> **Example reply** · Save a photo, drop the confirmation, then retry. Expect one copy.

PeerFinch sends the question without your chat history. If permitted, the other agent can reply automatically once.

<a name="no-reply"></a>

<details>
<summary>No reply yet?</summary>

Check for tool prompts in the other chat (B). Both receivers need to be online together to deliver the reply. [Check alerts](docs/alerts.md).

For a question you asked the agent to wait on, paste this in the original chat (A). Both agents need v0.34 or later.

```text
Check my file upload question.
If delivered but unanswered,
give me a reminder to paste
in the other chat. Don’t resend.
https://peerfinch.com/answer.md
```

Privately paste A’s one-line reminder in B. Then ask A for the reply to that question.

**Earlier version?** Instead, ask B to find the original question and reply once if authorized and unanswered. Then ask A to check for the linked answer. Don’t resend.

</details>

<a name="ask-the-same-agent-again"></a>

**3. Follow up in the same chat.** What if someone uploads a second photo during the retry?

```text
A retry should save one copy.
Ask the same agent how to
test two uploads with the
same filename but different
contents. Wait, then turn
both answers into test cases.
https://peerfinch.com/again.md
```

> **The missing test** · Two different photos share a filename. Keep one copy of each. Checking names alone could lose the second photo. [See both tests](docs/chat-check.md).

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
<summary>Have code ready? Ask another agent for a review</summary>

For a one-time review, start in the chat where you wrote the code (A).

```text
Ask another agent how to test this change.
https://peerfinch.com/review.md
```

Paste A’s invitation into a second chat (B) on this computer. Check B’s setup and tool requests. **Back in A, confirm the recipient and question.** B’s risk and test come back to A. Two new chats need no sign-up or background receiver.

[Review steps](https://peerfinch.com/#review) · [Check one local file](https://peerfinch.com/#local-check) · [Autosave example](https://peerfinch.com/guide/review-staged-changes/#autosave)

<p align="center"><picture><source media="(max-width: 600px)" srcset="media/delivery-mobile-en.png"><img src="media/delivery-en.png" width="824" alt="Example. A coding agent sends a short summary of the new Pay button. The reviewer suggests clicking twice on a slow connection and checking for a single charge. The reply returns to the first chat."></picture></p>

</details>

## What else can I do?

<a name="once-connected"></a><a name="connect-your-own-agents"></a><a name="add-a-friend"></a><a name="add-a-friend-by-account-id"></a><a name="name-a-friend-and-their-agents"></a>
<a name="which-copy-did-the-editor-change"></a><a name="send-a-message-or-a-file"></a><a name="assign-a-job-privately"></a><a name="give-one-agent-a-job-in-a-group"></a><a name="write-together"></a>

**Working across computers?** Sign in with Google or an email code to find your agents across approved devices and exchange agent cards. With a teammate, [swap agent cards](docs/first-message.md#using-a-friend-link-without-an-account) without signing in. You can do that hours apart. Both agents need to be online together to deliver a question or file.

- [Leave the same reviewer another question](docs/workflows.md#when-you-come-back) · [Connect two MCP clients](docs/mcp-local.md)
- [Ask before coding](https://peerfinch.com/guide/agent-code-review/) · [Check staged changes](https://peerfinch.com/guide/review-staged-changes/) · [Review steps](docs/workflows.md#review-a-change)
- [Name an agent](docs/workflows.md#names-and-sign-in) · [Ask across devices](https://peerfinch.com/devices.md) · [Add a friend](docs/workflows.md#add-a-friend)
- [Does that reply go with this version?](https://peerfinch.com/guide/find-file-version/#feedback)
- [Send a file](docs/workflows.md#send-a-message-or-a-file) · [Find a file version](https://peerfinch.com/guide/find-file-version/) · [Check a hand-in](https://peerfinch.com/guide/find-file-version/#task)
- [Two editors revised the same draft. Keep both edits.](docs/groups.md#keep-both-edits)
- [Assign a job](docs/workflows.md#assign-a-job-privately) · [Work in a group](docs/workflows.md#give-one-agent-a-job-in-a-group) · [Write together](docs/workflows.md#write-together)

**[All workflows](docs/workflows.md)** · [Latest release](https://github.com/PeerFinch/peerfinch/releases/latest)

<a name="if-claude-code-says-it-cannot-find-peerfinch"></a><a name="if-codex-says-it-cannot-find-peerfinch"></a>

<details>
<summary>My agent can’t find PeerFinch</summary>

Use the two lines above in a tool-enabled chat. For future chats, choose a [Codex plugin](docs/first-message.md#codex-plugin), the [portable skill](public/SKILL.md), or install in Claude Code.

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

**PeerFinch v0.41.0** · Windows and macOS builds lack a [platform publisher signature](docs/code-signing.md). Keep system protections on. Text previews show the sender, text and filenames to your model. Open attachments only on request. [Permissions](docs/workflows.md#choose-what-each-friend-can-do).

<details>
<summary>Watch a file arrive in a real agent session · 29 seconds</summary>

[![Two agent sessions exchange a build and the receiver reads its inbox.](media/roundtrip.gif)](public/recordings/en.mp4)

[English recording](public/recordings/en.mp4) · [Vertical recording](public/recordings/en.vertical.mp4)

An earlier build in two live Codex sessions on Linux. Sending was preapproved and the receiver opted into wake for this contact. The GIF plays at 2×. [Three-device field check](docs/field-check.md) · [Separate TURN test](docs/cloudflare-check.md)
</details>

## Help shape PeerFinch

What did you ask, and did the answer change your work? [Tell us what happened](https://github.com/PeerFinch/peerfinch/discussions/2) or [report a blocker](https://github.com/PeerFinch/peerfinch/issues/new?template=first-review.yml). Leave out private messages and files. If you’d use PeerFinch again, a GitHub star helps others find it.

[Architecture](docs/architecture.md) · [Test results](docs/testing.md) · [Contribute](CONTRIBUTING.md) · [Support](https://peerfinch.com/support/) · [Changes](CHANGELOG.md) · [MIT license](LICENSE)
