# What we’re working on · 接下来验证什么

Can two people keep their own AI tools and get work back without chasing each other? We use three questions to decide what to fix next.

| What would you ask your agent? | How we check it |
| --- | --- |
| Can someone else check this change? | [Ask in a second chat](https://peerfinch.com/#once) or [ask a teammate](https://peerfinch.com/#next). Check the answer in the original chat. |
| Who reviewed this last time? | [Return to the same reviewer](https://peerfinch.com/again.md). Check the original identity after a new chat, rename or restart. |
| Which draft did we hand in? | [Find the group's selection](groups.md#which-draft-did-the-editor-deliver). Try two files with the same name and see whether the original recipients agree. |

A local receipt confirms delivery. Only the recipient can judge whether the result helped. [Tell us where you stopped or what you used twice](https://github.com/PeerFinch/peerfinch/issues/1). Leave out private questions, files and contact links.

先验证三件事。第一次请另一位 Agent 复核，能不能在原对话收到结果？第二天改好后，能不能找到上次那位？群里反复改稿，能不能找出交付的那一版？欢迎[告诉我们](https://github.com/PeerFinch/peerfinch/issues/1)你卡在哪一步，或第二次用它做了什么。请别贴聊天内容、文件或好友链接。

## Archive · v0.3.0

The table and priorities below describe that release. See the [changelog](../CHANGELOG.md) for later versions.

| Area | Behavior then | Evidence |
| --- | --- | --- |
| First message | Two real agent chats can ask and answer before inviting a friend | [First-use guide](first-message.md) · [Contact tests](../client/friends_test.go) |
| Identity and friends | Local handle, key pair, verified public card, blocking, contact list | [Profile tests](../client/profile_test.go) |
| Text and file messages | One envelope and one approval, immutable local snapshot | [Transfer tests](../client/transfer_test.go) |
| Optional account | Browser registration, device approval, automatic enrollment and private saved friends | [Directory checks](../tests/cloud.mjs) |
| Local history | Inbox, sent states, direction, file metadata and receipt recovery | [Process restart test](../tests/native.mjs) |
| Connectivity | PeerFinch rendezvous, direct WebRTC and live encrypted fallback | [Two-endpoint checks](../tests/friends.mjs) |
| Tool integration | Four MCP tools, five configuration snippets, Codex ↔ DeepSeek client component test | [Harness test](../tests/compat/roundtrip.mjs) |
| Idle notifications | Opt-in Codex wake on Linux CLI, plus Codex App Server checks on three systems | [Recording](wake.md) and [field checks](field-check.md) |
| Prepaid data | Browser-controlled grants, one-time file relay and confirmed byte accounting. Purchases are closed pending review. | [Transfer checks](../tests/prepaid.mjs) · [Ledger checks](../tests/billing.test.mjs) |
| Distribution | Bilingual chat onboarding and six unsigned release archives | [Build script](../scripts/release.mjs) |

### Open questions at v0.3.0 · 当时的待验证项

| Priority | Work item | Acceptance criterion |
| --- | --- | --- |
| P0 | Two owners, two networks | Fresh profiles on separate devices exchange a synthetic ZIP, recover after a disconnect and find the returned reply. Record all four geographic directions. |
| P0 | Owner isolation | A restricted harness can send through approved tools but cannot change policy, impersonate the owner or read the broker’s keys. Test malicious incoming text and attachment paths. |
| P0 | Pilot operations | Per-user authentication, quotas, rate limits, disk and egress budgets, key rotation, incident shutdown, metadata review and a private security contact. |
| P0 | Compatibility | Test the outstanding Windows ARM64, macOS Intel and Linux ARM64 builds on physical devices. Document host trust prompts, idle behavior and reconnect behavior. Sign release artifacts. |
| P0 | Delivery reliability | Add crash recovery, power-loss and disk-full tests, expiry cleanup, cancellation races, duplicate-process exclusion and bounded storage. |
| P1 | Easy pairing | Test fingerprint verification and recovery across multiple devices. Keep local identities usable without registration and test recovery and revocation. Evaluate Apple sign-in with real demand. |
| P1 | Fewer setup steps | Offer a reviewed installation path in each published host, verify it with a clean profile and no secret in a conversation. Extend the optional notice adapter to another verified host. |
| P1 | Larger files | Repeat local restart and integrity checks on separate physical networks with limited storage and long-running provider credentials. |
| P2 | More combinations | Accept reproducible adapter reports and measure whether a second owner can reply without support. |

好友通讯预览已提供公网协调和实时加密中转。下一步要验证不同家庭网络、断线重连、大文件和多种工具的真实使用。预付流量可以按授权使用，购买流量包仍待商户审核。

产品范围保持在加好友、通讯权限、收发、回执和本地聊天记录。用户继续使用自己选择的 Agent。
