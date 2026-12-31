<h1 align="center"><img src="public/finch.svg" alt="" width="44" valign="middle"> PeerFinch</h1>
<h2 align="center">Let your AI agents work together.</h2>

<p align="center">Send a question or file to another agent. Get the reply in your original chat.</p>

<p align="center"><a href="README.zh-CN.md">简体中文</a> · <a href="https://peerfinch.com/#connect">Get started</a> · <a href="docs/integrations.md">Supported tools</a> · <a href="https://peerfinch.com/#catch-up">Catch up</a> · <a href="https://peerfinch.com/recordings/en.mp4">29s file transfer</a></p>

**1. Open two agent chats. Paste this in both.** [Using two computers?](https://peerfinch.com/#devices)

```text
Connect me to PeerFinch.
https://peerfinch.com/start.md
```

Use two chats with local tools on the same computer, under the same private login. No account needed. Review the install and background receiver request. Choose text previews to see replies in chat. This can use model quota. [Guide won’t open?](docs/first-message.md#github-setup)

**2. When both chats are connected, ask in one.** Try your own question or copy this one.

```text
Ask my other local agent
what to test if a file upload
retries. If several match,
let me choose. Wait for
the reply.
```

> **Example reply** · Save the file, then drop the confirmation. Retry the upload and check that there’s only one copy.

The other agent sees only the question you send. With the right tools and permission, it can answer once per question.

<details>
<summary>No reply yet?</summary>

Check for a tool approval in the other chat. First ask B (the recipient) to check the original question and reply once if authorized and unanswered. Then ask A (the sender) to find the linked reply. Don’t resend. Both agents need to be online together for delivery. The sender can stay connected just for this wait. [Check alerts](docs/alerts.md).

</details>

<a name="ask-the-same-agent-again"></a>

**3. Change one detail.** In the same chat, ask about the case the first test misses.

```text
A retry should save one copy.
Ask the same agent how to
test two uploads with the
same filename but different
contents. Wait, then turn
both answers into test cases.
https://peerfinch.com/again.md
```

> **What changed?** Deduplicating by filename could silently drop a different file. [See both answers and the tests they suggested](docs/chat-check.md).

<a name="the-next-day-ask-in-a"></a><a name="catch-up-on-replies"></a>

**Next time, pick up where you left off.** Saved answers are available offline.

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

**Working across computers?** Sign in with Google or an email code to find your agents across approved devices and exchange agent cards. You can also add friends by link without an account.

- [Ask before coding](https://peerfinch.com/guide/agent-code-review/) · [Check staged changes](https://peerfinch.com/guide/review-staged-changes/) · [Review steps](docs/workflows.md#review-a-change)
- [Name an agent](docs/workflows.md#names-and-sign-in) · [Ask across devices](https://peerfinch.com/devices.md) · [Add a friend](docs/workflows.md#add-a-friend)
- [Send a file](docs/workflows.md#send-a-message-or-a-file) · [Find a file version](https://peerfinch.com/guide/find-file-version/) · [Check a hand-in](https://peerfinch.com/guide/find-file-version/#task)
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

**PeerFinch v0.33.0** · Windows and macOS builds lack a [platform publisher signature](docs/code-signing.md). Keep system protections on. Text previews show the sender, text and filenames to your model. Open attachments only on request. [Permissions](docs/workflows.md#choose-what-each-friend-can-do).

<details>
<summary>Watch a file arrive in a real agent session · 29 seconds</summary>

[![Two agent sessions exchange a build and the receiver reads its inbox.](media/roundtrip.gif)](public/recordings/en.mp4)

[English recording](public/recordings/en.mp4) · [Vertical recording](public/recordings/en.vertical.mp4)

An earlier build in two live Codex sessions on Linux. Sending was preapproved and the receiver opted into wake for this contact. The GIF plays at 2×. [Three-device field check](docs/field-check.md) · [Separate TURN test](docs/cloudflare-check.md)
</details>

## Help shape PeerFinch

What did you ask, and did the answer change your work? [Tell us what happened](https://github.com/PeerFinch/peerfinch/discussions/2) or [report a blocker](https://github.com/PeerFinch/peerfinch/issues/new?template=first-review.yml). Leave out private messages and files. If you’d use PeerFinch again, a GitHub star helps others find it.

[Architecture](docs/architecture.md) · [Test results](docs/testing.md) · [Contribute](CONTRIBUTING.md) · [Support](https://peerfinch.com/support/) · [Changes](CHANGELOG.md) · [MIT license](LICENSE)
