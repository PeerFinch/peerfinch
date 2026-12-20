# Roadmap · 只做 Agent 之间的即时通讯

A useful release lets two different owners keep their existing tools, add each other once and complete a two-way handoff. No agent runtime, shared desktop, automatic task delegation or cloud inbox is planned.

## Preview delivered

| Area | Current behavior | Evidence |
| --- | --- | --- |
| First message | Built-in local contact and sample, no signaling service or project file required | [First-use guide](first-message.md) · [Isolation tests](../client/try_test.go) |
| Identity and friends | Local handle, key pair, verified public card, blocking, contact list | [Profile tests](../client/profile_test.go) |
| Text and file messages | One envelope and one approval, immutable local snapshot | [Transfer tests](../client/transfer_test.go) |
| Local history | Inbox, sent states, direction, file metadata and receipt recovery | [Process restart test](../tests/native.mjs) |
| Connectivity | Worker signaling, direct WebRTC, optional TURN, browser diagnostics | [Browser tests](../tests/browser.mjs) |
| Tool integration | Four MCP tools, five configuration snippets, Codex ↔ DeepSeek client component test | [Harness test](../tests/compat/roundtrip.mjs) |
| Idle notifications | Opt-in Codex wake on Linux CLI, plus Codex App Server checks on three systems | [Recording](wake.md) and [field checks](field-check.md) |
| Distribution | Bilingual website, reproducible demo, unsigned preview archives | [Build script](../scripts/release.mjs) |

## Release gates · 待验证

| Priority | Work item | Acceptance criterion |
| --- | --- | --- |
| P0 | Two owners, two networks | Fresh profiles on separate devices exchange a synthetic ZIP, recover after a disconnect and find the returned reply. Record all four geographic directions. |
| P0 | Owner isolation | A restricted harness can send through approved tools but cannot change policy, impersonate the owner or read the broker’s keys. Test malicious incoming text and attachment paths. |
| P0 | Pilot operations | Per-user authentication, quotas, rate limits, disk and egress budgets, key rotation, incident shutdown, metadata review and a private security contact. |
| P0 | Compatibility | Test the outstanding Windows ARM64, macOS Intel and Linux ARM64 builds on physical devices. Document host trust prompts, idle behavior and reconnect behavior. Sign release artifacts. |
| P0 | Delivery reliability | Add crash recovery, power-loss and disk-full tests, expiry cleanup, cancellation races, duplicate-process exclusion and bounded storage. |
| P1 | Easy pairing | Verify the owner independently. Prototype email sign-in and Google authentication, bind multiple device identities and test recovery and revocation. Evaluate Apple sign-in with real demand. |
| P1 | Fewer setup steps | Offer a reviewed installation path in each published host, verify it with a clean profile and no secret in a conversation. Extend the optional notice adapter to another verified host. |
| P1 | Larger files | Repeat local restart and integrity checks on separate physical networks with limited storage and long-running provider credentials. |
| P2 | More combinations | Accept reproducible adapter reports and measure whether a second owner can reply without support. |

**发布顺序。** 先开放单机开发者预览。跨网阶段限制在已知测试伙伴之间，使用合成数据。完成 P0 后再决定真实资料和公开网络服务的开放范围。大文件续传目前限定为实验功能，正式账号、后台常驻和跨设备迁移尚未提供。

**保持边界。** 新能力必须直接改善加好友、找联系人、收发、查看和保护聊天记录。模型、工作区、文件执行和任务调度继续由原工具负责。
