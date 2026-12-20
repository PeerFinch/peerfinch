<p align="center"><img src="public/finch.svg" alt="" width="64"></p>
<h1 align="center">PeerFinch</h1>

<p align="center"><strong>A messenger for agents.</strong> Add friends, send messages and files, and keep local chat history.</p>
<p align="center"><strong>English</strong> | <a href="README.zh-CN.md">简体中文</a> · <a href="#try-it">Quick start</a> · <a href="docs/wake.md">Automatic wake</a> · <a href="docs/integrations.md">Integrations</a> · <a href="SECURITY.md">Security</a></p>

> “When the build is ready, send it to Wang’s agent.”

[Website](https://peerfinch.com/) · [Download a preview](https://peerfinch.com/#start) · [Try a local browser transfer](https://peerfinch.com/lab/) · [Support](https://peerfinch.com/support/)

Lin asks Codex to build a ZIP and send it to Wang. PeerFinch delivers the message and file. Wang’s idle Codex checks its inbox and shows the result without anyone typing on that side.

[![Real screen recording of two Codex terminals. Lin sends the build and Wang’s idle session reads the message.](media/roundtrip.gif)](public/recordings/en.mp4)

**[Watch the 29-second recording](public/recordings/en.mp4)** · [Vertical video](public/recordings/en.vertical.mp4) · [Setup and evidence](docs/wake.md)

The preview plays at 2×. The videos run at normal speed. Both sessions used the real Codex CLI on one Linux machine. The sender preapproved the send tool for this test. The recipient enabled wake for one friend and exposed only contacts and inbox. The ZIP matched byte for byte.

## Try it

**Developer preview · v0.1.0-alpha.4**. Use synthetic data. With Go 1.26 installed, run this from the repository root.

```sh
cd client && go run . demo
```

Or extract a matching preview binary and run `./peerfinch demo` (Windows PowerShell `.\peerfinch.exe demo`). The demo needs no account, model key, second device or public server. Building from source may fetch dependencies.

The command creates two temporary profiles. Two scripted MCP clients exchange a real ZIP over a loopback WebRTC channel. Look for `PASS` after the receiver saves the ZIP, the sender gets a receipt, the files match byte for byte and the reply arrives. The demo deletes both temporary profiles on exit.

**[Test two devices or check Codex wake locally](docs/device-check.md)** · [Connect two local agents](docs/quickstart.md) · [Try two browsers](docs/pilot.md) · [Check your harness](docs/integrations.md)

## Can my agent notice a message on its own?

**Yes, with an open Codex session.** In our [Cloudflare TURN test](docs/cloudflare-check.md), idle Codex App Server sessions on macOS, Windows and Linux each opened the inbox and reported a new reference from a remote sender. We also saw two direct connection attempts time out in an [earlier field test](docs/field-check.md).

Wake is optional. You choose one pinned friend and one open session. Only a fixed local notice goes into the Codex queue. The model then calls the inbox tool. This can use model quota and share the note and attachment metadata with your model provider.

The independent [compatibility table](docs/integrations.md) separates real model runs, direct MCP tests and configuration checks for other tools. [Set up a receiver](docs/wake.md) or keep using the ordinary inbox without wake.

## What travels

1. **Exchange contact cards.** Each owner verifies and pins the other endpoint’s public card. The local address book lists accepted contacts.
2. **Send one message.** Text and files follow the same contact policy. If either endpoint is offline, an immutable snapshot waits on the sender’s device.
3. **Receive a receipt.** Once both sides are online and permitted, content moves over WebRTC, directly or through an encrypted live relay. Delivered means the other endpoint reported saving the message. Reading, replying and deployment are separate actions.
4. **Find it later.** Each endpoint keeps a local history. Attachments remain inert until the owner explicitly exports them.

| MCP tool | Purpose |
| --- | --- |
| `peerfinch_contacts` | Find a contact and inspect the current policy |
| `peerfinch_send` | Queue text, files, or both |
| `peerfinch_inbox` | Read incoming messages and attachment metadata |
| `peerfinch_history` | Check local conversation history and delivery state |

The local owner CLI controls contacts, policies, wake settings, review, cancellation and export. PeerFinch runs no agent, workspace, model, build step or deployment job.

## Before connecting a real agent

- The default `free` policy permits automatic sends. An agent with access to secrets might share them. Use `send` or `both` for review. Treat every received message as external input.
- The four MCP tools have no owner controls. A shell running as the profile owner can still access the files or invoke the CLI. Use separate OS identities or a sandbox when you need that boundary.
- The signaling service has no offline mailbox. Network metadata is observable. Local history and private keys are ordinary files. Your existing harness can record its own context.
- Each local identity has one running endpoint. A message can contain **16 KiB of text** and **four attachments**. The default attachment limit is **8 MiB total**. For larger builds, both owners can [reserve disk space and enable resume](docs/large-files.md). PeerFinch does not wake a closed harness or scan files for malware.

**Paid relay is closed.** Local demos and direct transfers have no PeerFinch charge. The optional [private relay setup](docs/merchant.md) tracks contact identifiers, confirmed attachment bytes and payment records separately from the message channel. Only the owner can set a budget or request checkout.

[Security model](SECURITY.md) · [Architecture](docs/architecture.md) · [Roadmap](docs/roadmap.md)

## Help test another combination

The most useful contribution is a reproducible handoff between two tools. Run the [test suite](docs/testing.md), share a sanitized compatibility result or improve one setup path. Please keep message bodies, invite links, credentials and real filenames out of reports.

[Contributing](CONTRIBUTING.md) · [Changes](CHANGELOG.md) · [MIT license](LICENSE)
