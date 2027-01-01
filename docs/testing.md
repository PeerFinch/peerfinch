# Verification · 复现与证据

**Looking for a second opinion on your code?** [Ask your other agent to suggest a test](https://peerfinch.com/#review). The checks below are for developers working on PeerFinch itself.

想知道这次改动该怎么测？[把问题交给另一个 Agent](https://peerfinch.com/?lang=zh#review)。下文是 PeerFinch 项目自身的开发测试。

[Site unavailable? Connect from GitHub](first-message.md#github-setup) · [官网打不开？从 GitHub 接入](first-message.md#github-setup)

Run all commands from the source root unless a step changes the directory. Use temporary local profiles and synthetic payloads. Do not use production secrets or real customer data. A local check never publishes a Worker.

## Ask a teammate, then recover one answer

Use two isolated homes. Start signed out with receivers off. Run `node tests/compat/exchange.mjs` to check card creation, contact verification and unchanged permissions on retry. With the local test dependencies installed, run `node tests/compat/exact-answer.mjs`. Each owner checks just the held item with `as SELF pending ID` before approving one send. A later incoming hold shows metadata only. Check `history @PEER --received-id ID` after the recipient accepts. The test uses a loopback relay and records a second answer to the same question. Stop both receivers. A fresh chat in the project should show the chosen first answer only on request. A block or permission change must keep the answer hidden.

For a manual check, have two people use their own chats and privately exchange the two verified cards. Ask one agent how to test two customers booking the last seat at the same time. Have the other agent reply to that question. Check for one question, one linked answer and no duplicate sends. In a synthetic two-agent run the suggested test was to synchronize both requests and verify one confirmed booking. This is a workflow check with synthetic participants.

## Change chats without copying a transcript

### Portable brief with two isolated chats

Use only [the short guide](../public/handoff.md). Give chat A a synthetic weekly report with 200 visits, 48% new-user visits before removing bots and maintainer checks, 31% after, no unique counts and no comparable prior week. Include an irrelevant fake email. Ask for a brief. Paste only its output block into a fresh chat B using the same guide.

In this check A omitted the email. B distinguished visits from people, identified the two percentages as same-week measurements and proposed a comparison only after filtering the prior week. Neither chat needed a PeerFinch install. This is one controlled trial. Review the text before pasting it into another model.

### Local project note

For v0.35+, use Node.js 24 and Go 1.26 with the locked modules available locally.

```sh
node tests/compat/handoff.mjs
(cd client && go test -count=1 -run '^TestHandoff' .)
```

The first command starts fresh processes in a temporary user directory. It checks that only notes explicitly saved for the current project appear, overlapping titles remain separate, and a new chat can find a note without a copied code. It checks selected files with identical names, changed bytes, missing paths, moved projects, unrelated notes and existing account state. The second command also covers expiry and broken indexes. The Linux tests check file access events and cover creation time when the filesystem provides it.

An internal exercise used two AI conversations with independent context and a synthetic checkout. The first saved a decision about duplicate orders. A maintainer changed only the mobile file without changing its length. Given the same folder and permission to compare the selected files, the second chat identified that change and the pending test without a handoff code. Both chats used a preinstalled local client. This exercise did not measure installation, returning users or time saved.

Folder discovery is local to one OS login. It uses a resolved path, directory identity and, where available, creation time. Moving the project can hide a note from the list. On filesystems without creation time a newly created directory may reuse both the path and the directory ID. Confirm the goal before continuing. An indexed code from a different project returns no note body, including when both projects use the same task title. After an approved move, the private code can recover an unexpired note with `open CODE --moved --approved`. A file check covers only the selected paths and makes no claim about test results or other dependencies.

### Coming back after another chat made progress

The compatibility test uses a fresh process to pick up the original note after another chat adds a result. It separates two projects with the same title and multiple tasks in one folder. It compares current file contents with the original and the latest approved snapshot. A text-only update cannot silently use an older file snapshot. Repeating a saved request returns its original receipt even after a file disappears. Two different updates based on the same revision cannot overwrite each other.

Go tests cover the seven-day boundary, conflicting writes, deletion and damaged records. Linux access events also check that invalid selections and retries do not open the chosen files. The local test profiles and input data are synthetic. No external usage is inferred from these checks.

### Recover one formal review

Run `node tests/compat/project-review.mjs` with Node.js 24. Set `PEERFINCH_BINARY` to the absolute path of the current executable to skip building it from source. Optionally set `PEERFINCH_OLD_BINARY` to a v0.37 or v0.38 executable. Two temporary local identities complete a review, then exchange a newer ordinary reply. A new chat in the same folder can read only the exact linked answer with explicit permission. The test checks that revoking access or forgetting the link leaves the original review intact and that private contact notes stay in the source chat.

## Staged changes across two chats

[Ask for a review](https://peerfinch.com/guide/review-staged-changes/) · [让另一个对话复核暂存的改动](https://peerfinch.com/zh/review-staged-changes/)

We gave two independent agents a synthetic stock adjustment under one private Linux login with the network disabled. The owner selected one staged file. Another staged file and an unstaged fix were out of scope. The reviewer received a question, opened the matching local hunks and replied that reserving exactly the remaining stock would wrongly fail. The author recovered that finding by the original question ID.

We ran the proposed boundary checks separately. With three boxes, reserving two left one box in both versions. Reserving three failed in the index but returned zero in the working copy. Reserving four failed in both. This was an internal exercise with a deliberately inserted error.

The first attempt failed before sending on Git 2.34.1 when the sandbox had no external `false` command. [Older Git can treat a boolean file monitor setting as a program name](https://git-scm.com/docs/git-config#Documentation/git-config.txt-corefsmonitor). The client resets the monitor for each read. We repeated the same selection in that environment.

The following automated regression uses two synthetic checkouts, real Git and a scripted verdict. It checks that changing an approved selection while waiting prevents an old result from being shown. It also checks additions, deletions, revoked permission and a stopped receiver. Linux tests monitor file access to check that a directory replacement never opens an unselected child.

```sh
node tests/compat/staged-exact.mjs
(cd client && go test -count=1 -run 'Staged' .)
```

## Return to the same question

On v0.34+, run these from the source root with Node.js 24 and the Go dependencies installed. Both checks use fresh local profiles. They can also use a prebuilt client via `PEERFINCH_BINARY`.

```sh
node tests/compat/one-answer.mjs
node tests/compat/later-after-reply.mjs
```

1. **Delivered, no answer.** Two questions have identical text. The owner takes a [one-line reminder](../public/answer.md) to the other chat. A manual answer can race an authorized preview. Check the parent ID, one saved answer, unchanged preview settings and no repeat after restart. An offline sender can ask for a bounded wait. A timeout alone cannot prove that there is no answer.
2. **Reply saved, nobody online.** Reuse a completed local question and its one reply. Stop both receivers. [Leave a new question](../public/after-reply.md). Close the answering chat right after saving its answer. Reopen that chat before and after the asker picks up. Both reads must point to the same answer. Only the second may confirm pickup. The original two messages must still match.
3. **Upgrade in place.** For the second check, optionally set `PEERFINCH_OLD_BINARY` to a verified v0.33.0 executable. The older reviewer can still pick up a standard review, even when the same list also includes a question left after an ordinary answer. Only the updated reviewer can open that newer type. Check cancellation and the earlier history too.

In a Linux development check, we used two agent chats under a temporary login to review this very workflow. The reviewer asked what the user would see after reopening B before A collected the answer. We ran that sequence with no receivers, then added distinct wording for “waiting for pickup” and “picked up”. The test above checks both. This is an internal exercise with synthetic identities.

在这次内部复核中，B 刚存好答复就退出，A 过后才单独取回答案。我们分别在取答前后回到 B，确认同一条回复先显示“已回复，等对方取走”，后来才显示“对方已取走”。两次都无需重新作答。关闭接收程序后可以错时交接的是这道新复核题，普通私信送达仍需要双方接收程序同时在线。

## A morning after shutdown

Run `node tests/follow-up.mjs` with local Go dependencies available, or set `PEERFINCH_BINARY` to the executable you want to test. This also runs in the local release suite.

Three local identities exchange a release question, a file and a one-file review. A second copy of the file queues for an offline recipient. Nineteen other sends require approval. After stopping both receivers, verify the original chat finds the exact question, separates the two deliveries by recipient and paginates all 21 receipts. Check the pending approvals are unchanged, the receivers stay stopped and no attachment bytes or accompanying notes appear in a filename search. A different chat must not be able to select that history just by naming its owner.

In `client/`, run `go test -race -run 'Find|Follow|ReceivedPage|VerifiedInline' .` for query bounds, cross-contact isolation, reply linkage and legacy records. These checks exercise local data and software behavior. They do not measure how accurately an AI picks a search term.

## Group chats and writing

- Run `npm run test:groups` for four real agents across two isolated local user profiles. It exercises the local route, a loopback encrypted relay, shared aliases and private notes, exact file export, quotes, group-wide @ labels, individual contributions, a peer review round, coordinator summaries, parallel edits and merges, offline delivery, approvals, departure, removal, re-entry and close.
- Run `npm run test:groups:scale` for 16 simultaneous local endpoints. Fifteen agents work from the same draft. All 16 must see the 15 versions followed by the same merge. Every one of the 255 content copies has a unique receipt. A second pass verifies 15 contributions, 15 tagged peer reviews, a common summary and 480 more delivery receipts. This is an isolated functional check, with no Internet latency or model calls.
- Run `go test -race -run Group ./...` in `client/`. Check verified membership periods, malformed and replayed events, conflicting names, delivery after consent, receipt repair, pagination and cancellation scoped to the intended group. Group task tests cover late or repeated deliveries, author roles, failed posts, changing membership, per-task permission, expiry, listener replacement, stopping and same-chat continuation.
- In `client/`, run `go test -race -count=2 -shuffle=on -run '^Test(Growth|History|GroupArrival|Dispatch)' .` for assignments and mid-task joins. Verify that one accepted job keeps its original ID and assignee, newcomers receive only published task records and can assist, and reconnects never repeat a claim or result. Check that removal, revoked permission and missing contact approvals still stop unauthorized delivery.
- The Codex App Server test also uses a scripted model to confirm that an ordinary @ label triggers no post and an approved task contribution reaches one coordinator in its original idle thread. The Codex and Claude Code preview checks below verify group labels and sender names on the selected conversation. The optional Codex and DeepSeek MCP round trip also checks a group draft and a quoted reply with the loopback service.

## Names and account sign-in

- Run `go test -race -run 'Alias|Alert|Chat|Skill' .` from `client/`. Check ambiguous matches, key changes, Unicode names, isolated profiles, concurrent edits, blocked contacts, filtered notifications and the generic fallback for mixed senders.
- Run `node tests/friends.mjs` for local MCP clients using private names. Sender and receiver have independent address books. Verify the name stays on its own side, messages keep their original approval requirements, file bytes match and receipts survive reconnection.
- Run `node tests/login.mjs` for the Workerd and Chromium sign-in suite. It uses disposable storage, a local identity provider, test challenges and synthetic email. No real email is sent. It exercises account creation, Google callback validation, linking an existing account, code use, rate limits, deletion and restoration of a device approval request.

## In-chat alerts

Run `go test -count=3 -run '^TestCodexAlert' .` in `client/` to exercise CLI rotation, the gap between registered Windows packages, launch failures, ambiguous results, revocation, sustained traffic and a 350-arrival burst. The rotation fixture uses a temporary CLI and synthetic mail. For a Windows Store acceptance check, leave the original chat and listener running across an actual app update. With the owner's permission, send one message and one file before and after it. Verify that the same chat receives each arrival once, the previous sender filter still applies, and the inbox retains all four items. Count distinct items because deliveries may be batched.

Use a disposable user environment with the official clients you want to check installed locally. The [host matrix](alerts.md#what-works) lists the tested versions. These opt-in checks do not need a paid model, a production account or another person. They create fresh PeerFinch identities, send actual locally delivered mail and use isolated host configuration. Model requests go to a loopback fixture or stop before inference. Run the commands for the installed hosts only.

```sh
export PEERFINCH_BINARY=/absolute/path/to/peerfinch
# Optionally point PEERFINCH_CONNECTOR_BINARY at a verified v0.3.0
# executable for the Claude Code and Codex upgrade checks.
# The interactive Unix checks use Python 3 and pexpect.
python3 tests/compat/claude-alerts.py
PEERFINCH_TEST_PREVIEW=1 python3 tests/compat/claude-alerts.py
PEERFINCH_TEST_MARKETPLACE=1 python3 tests/compat/claude-alerts.py
node tests/compat/codex-alerts.mjs
# Optional. Use two disposable copies of the native CLI to simulate an update.
PEERFINCH_TEST_CODEX_UPDATE=1 CODEX_BINARY=/absolute/path/to/codex node tests/compat/codex-alerts.mjs
OPENCODE_BINARY=/absolute/path/to/opencode python3 tests/compat/extension-alerts.py opencode
PI_BINARY=/absolute/path/to/pi python3 tests/compat/extension-alerts.py pi
OPENCLAW_BINARY=/absolute/path/to/openclaw.mjs python3 tests/compat/extension-alerts.py openclaw
npm ci --prefix tests/compat --ignore-scripts
node tests/compat/deepseek-alerts.mjs
```

- **Claude Code.** Run the official executable as `claude`. The first model request for “帮我接入 PeerFinch” must include the personal skill or project plugin. The fixture asks the host shell to enable alerts. Two idle turns show the message and file notices. With `PEERFINCH_TEST_PREVIEW=1` the fixture also requests `alerts read` and checks the alias, body and filename. It checks the rendered TUI. This tests availability to the model. A model can decide differently.
- **Codex.** Put `codex` on PATH or set `CODEX_BINARY` to a native executable. The skill is checked through `skills/list`. On Windows, Codex queries the OS profile directory. The [manual check](../.github/workflows/alerts.yml) uses a fresh GitHub-hosted Windows account for that step and removes the skill on exit. Local Windows runs use a junction between two temporary directories to avoid touching a personal profile. Two App Server threads start. The first enables alerts using a real tool call. The receiver gets a message and a file. Check that the two notices keep mail out of the model. Then enable text previews in the same thread. Verify the alias, text and two filenames in the tool result, no content in the user bubble, no attachment bytes in model requests and no turn in the other thread. The desktop window is a separate client.
- **Other integrations.** OpenCode and Pi render notifications in the selected TUI. An OpenClaw Gateway targets a private session. The DeepSeek check runs through the Cordis agent loop to its first step and checks isolation and disposal.
- **Local regression suite.** `npm run check` covers the adapters, CLI, website and skill discovery metadata without requiring any of the host installs above. Run `node scripts/skills.mjs --write` after editing the embedded skill and rebuild the archives before changing the setup checksums.

## Prepaid relay data · 预付中继

`node tests/cloud.mjs` and `node tests/cloud.mjs --auto` use isolated local Workers, fresh browser identities and temporary device directories. The private grant is real, scoped to that local service and tied to one owner. A second account cannot redeem it. A device credential cannot claim data, view purchases, buy or authorize more. Sales stay closed. The test sends real files, exports and compares their contents, verifies a receiver storage refusal releases 9,000,000 bytes and checks that ordinary text, direct and shared delivery use no data. The one-time option returns to normal routing after a confirmed send.

`node tests/cloud.mjs --full-pack` is an optional multi-GB disk check. On Linux x64 a 1,000,000,000 byte file was reserved in full, delivered between two client processes and exported with the same SHA-256. The final ledger showed 1,000,000,000 bytes used, 0 held and 0 available. This is a local transport and accounting check. It measures neither WAN performance nor merchant acceptance. No payment, live receipt or production grant is involved. The separate `--published` path skips the prepaid test entirely.

## Two enrolled agents · 同一账户下两个 Agent

On Linux x64 with the v0.1.0 archive, two separate real Codex sessions used the already connected MCP tools. The receiver opened first. Only the sender knew a freshly generated release reference and asked when to verify the archive. The receiver found the incoming question, returned the correct reference and recommended verification before deployment. The first chat displayed its exact answer. The two histories contained the same two message IDs and delivery receipts. The two turns finished in about 27 seconds in this run. This is a single observation with preconfigured tools and sending authorized for the test data. It does not measure installation time, idle wake or other models.

| Reproduction | Coverage |
| --- | --- |
| `npm run test:cloud` | Two disposable accounts, a browser with a virtual WebAuthn authenticator, the private key path, three device homes, encrypted delivery, permissions, pause and revocation. Uses isolated Workers. |
| `npm run test:cloud -- --published` | Opt-in. Creates disposable records on the public service, verifies live relay delivery and deletes the test accounts. Requires no existing profiles or billing. |
| `npm run test:account` | Two agents join in reverse order. No contact before the other joins. Real message, file, response, offline queue, reconnection, block and separate account isolation. The local pair uses an unreachable coordination URL. |
| `npm run test:account -- --published` | Opt-in. In addition, two isolated OS configuration directories on one Linux computer link their public cards as the owner's other endpoints. Both transfer over the live encrypted relay and verify receipts, followed by revocation. No model or private data. |
| `npm run test:hosts -- /absolute/path/to/peerfinch` | Optional Linux integration using installed hosts with isolated settings. Claude Code connects to an enrolled profile. Two Codex clients exchange a generated file and a reply. History survives restart. No model or credentials. |
| `npm run test:site` | The first prompt carries the editable question. The other shares only the pair reference. Checks clipboard behavior, a manual fallback, no question uploads, two languages, eight widths and ZIP hashes. |

The v0.1.0 release was built for six OS/CPU combinations. Current runtime checks here are Linux x64. The earlier device results linked below used different versions.

## Two verified friends · 好友收发

```sh
npm run test:friends
npm run test:friends -- --resume
```

This launches two isolated local user profiles, the actual connection Worker runtime and two stdio MCP hosts. The send is queued before the recipient adds the sender. Checks cover both directions, a second owner's approval, an exported attachment compared byte for byte, exactly one inbox record, a receipt in history, a fresh process reading the same saved data and terminal-only delivery. `--resume` terminates the receiver partway through a 12,583,253-byte encrypted relay transfer. The test requires a retained offset, no premature receipt and the complete original contents after restart.

### Public service check for alpha.6

The following **opt-in** commands contact `connect.peerfinch.com`. They send only generated data between disposable profiles created by the test, never to a personal address book. Normal CI uses a local Worker and does not run these commands. The preview has limited shared capacity.

```sh
npm run test:friends -- --published
npm run test:friends -- --published --resume
```

| Observed with Linux x64 clients | Result |
| --- | --- |
| Production coordinator, automatic route | Direct WebRTC carried the file. A separate run with datagram sockets denied to both clients automatically used the live relay. |
| Forced public relay | The receiver exported the exact bytes, approved the reply and the sender saw it in its inbox. A terminal-only send also got a receipt. |
| Public relay, receiver interrupted | On a 12,583,253-byte transfer the receiving process stopped after 32,762 bytes. The saved partial file survived, the export matched SHA-256 and one inbox entry remained. |
| Different MCP clients, forced public relay | The App Server queued the fixture ZIP for an offline endpoint. The DeepSeek client component received it after connecting. Export matched all 133 bytes. Its reply arrived and both delivery receipts were observed. |

The two endpoint processes ran on **one Linux machine**. The coordinator and live relay were deployed publicly. In the datagram-denied check a local TCP bridge resolved only the coordinator hostname while retaining the client's TLS verification. `--expect-fallback` asserts the selected route when the test environment supplies this restriction. The test flag alone does not disable UDP. These checks do not measure distinct household networks, trigger a paid transaction or wake a model. In an initial production run the connection timed out. A later client kept valid local network candidates when STUN timed out, and the direct and fallback runs above passed. A single timeout does not identify its cause.

本次两个独立身份都运行在一台 Linux x64 电脑上，实际连接已部署的公网协调与中转服务。默认直连、禁用 UDP 后自动中转、强制中转、接收进程中断后续传、不同工具组件互发和回执均有单独记录。它们不代表两条家庭宽带或收费流程已经得到验证。

## Real sessions and recordings

The [screen recording](wake.md) is a live, single-host Codex CLI experiment. The checked-in [recording log](recording.json) contains sanitized elapsed times, asset hashes and the received ZIP hash. The default suite verifies the bytes and media references offline. It never signs into Codex or spends model quota.

The optional [device kit](device-check.md) can run a separate two-turn experiment on an already signed-in CLI. During two Linux x64 runs of that diagnostic the inbox returned 6.193 s and 12.578 s after storage. Both read a reference created after the initial contacts-only turn. These are individual samples. Model load and local configuration can change the delay.

The [original field check](field-check.md) covers Linux, macOS and Windows, including two unsuccessful direct-only attempts. The [Cloudflare field check](cloudflare-check.md) covers a deployed Worker and a TURN-only handoff to a live Codex receiver on each system. The standard suite checks the saved evidence offline. Repeating the live tests is optional.

## Default suite

Use Node.js 24, npm, Go 1.26 and Chrome or Chromium. The local fixture uses the pinned Wrangler library. Set `CHROME_PATH` if the browser is elsewhere.

```sh
npm ci --ignore-scripts
npm run check
(cd client && go test -race -count=1 ./...)
```

The race detector also requires a compatible C compiler. The first build may download packages. The test Worker runs locally with fresh temporary settings. No Cloudflare account or billing key is required. A local TURN fixture listens and relays only on IPv4 loopback.

| Command | What it exercises |
| --- | --- |
| `npm test` | Signaling schema, public host defaults, TURN response filtering, probe integrity, report minimization, regional aggregation, support permissions and billing safeguards |
| `(cd client && go test -count=1 ./...)` | Local profiles, config output, approvals, identity checks, retry and deduplication, interactive demo path, simultaneous 8 MiB handoffs |
| `npm run build` | Packages the public source manifest and runs a Wrangler deployment dry run |
| `npm run test:site` | Eight viewport widths per language, English-only content checks, landscape and portrait video playback, copy, downloads, single-tab local receipts, the two-peer lab and an intentional connection failure |
| `npm run test:browser` | Two browsers, direct, forced relay and automatic, single-use invites, invalid origin and lost host |
| `npm run test:native` | Two separate stdio processes, verified cards and WebRTC, immutable 1 MiB snapshot, review, reply and restart |
| `npm run release:devices` | Build the separate Mac Studio, Windows and Linux diagnostic archives. No test launches automatically. |
| `npm run release:local` | Build unsigned archives and SHA-256 manifests. Run `npm run test:site` again to verify each hosted binary archive. |

For `test:site` on its own run `npm run source` first. The default check generates the archive automatically. To see the command line demo on its own use `(cd client && go run . demo)`.

## Reproduce the Codex and DeepSeek handoff

Use an isolated Linux environment with `codex` on PATH and Node.js 24. The observed combination was Codex CLI 0.179.0 and the DeepSeek Harness MCP client package 0.3.0-rc.4. The optional component dependencies live under `tests/compat`, separately from the default site dependencies.

```sh
npm ci --ignore-scripts
npm ci --prefix tests/compat --ignore-scripts
npm run test:compat -- --evidence
# Optional, published relay and synthetic ZIP
npm run test:compat -- --published --relay --evidence
```

The test creates a temporary Codex home, uses a local Worker by default, configures two test profiles and calls `mcpServer/tool/call` through Codex App Server. It queues a 133-byte sample ZIP while the second endpoint is offline. A real DeepSeek MCP client component registers the same eight tools and queries the inbox. The test compares an explicit owner export with [the synthetic ZIP](../tests/fixtures/orders-1.8.2.zip), sends a reply and checks that Codex can retrieve it.

No user account, model turn or desktop UI is involved. The optional evidence line contains only synthetic fixture metadata. A Codex warning about not creating helper aliases in a temporary home does not affect this test. If either client changes its API, record its exact version and the step at which the check fails.

## 已验证和未验证

The [large-file check](large-files.md) is opt-in. It exercises real WebRTC over a local TURN server. Billing tests operate on integer arithmetic, signed protocol fixtures, an isolated SQLite ledger, failure cases and a closed checkout. They never submit a live payment or invent a customer receipt.

| 范围 | 本轮本地观察 | 不能据此推断 |
| --- | --- | --- |
| 单元和端点测试 | 原生端点、独立自测包、Worker 账本和网站用例，另跑 Go 并发检测 | 安全审计或任意负载下的可用性 |
| 同机双向 | 两端同时发送，各 8 MiB，校验一致 | 真实外网速率或大文件续传 |
| 双进程与浏览器 | 各自覆盖直连、强制本机 TURN、自动模式，1 MiB 完整收发 | Cloudflare 生产 TURN 使用效果 |
| 空闲会话 | Linux x64 上有 Codex CLI 双会话实录。三台电脑的 Codex App Server 实测均能自动读到正确编号 | 退出后自动启动、睡眠状态、桌面聊天窗口或固定延迟 |
| 两个工具 | Codex App Server ↔ DeepSeek Harness MCP 客户端组件 | 模型自主规划、全平台桌面兼容、闲置时自动唤醒 |
| 操作系统 | v0.1.0 的双 Agent 实测环境为 Linux x64。早期三机试验还包括 Apple Silicon Mac 和 Windows x64 | Intel Mac、Windows ARM64、Linux ARM64 真机验证和代码签名 |
| 不同网络 | 早期 Linux 与 Windows 直连两次超时。后续 [Cloudflare 三机实测](cloudflare-check.md)完成四次 ZIP 往返，Windows 首次中继 1 MiB 超时，TLS 443 复测通过 | 内地与海外区域试点结果、稳定吞吐量、VPN 兼容率 |

## A regression worth keeping

Queue two incoming messages that require approval. Approve only the second one. It must arrive even while the first remains pending. Change the contact to free mode. The earlier pending message must remain held. Drop one acknowledgment after storage and reconnect. The sender must recover the receipt and the receiver must still have exactly one entry for that message ID.


## Account friends, agent cards and one-to-one tasks

- See the [migration and rollback guide](account-friends-rollout.md) for synthetic records, interrupted writes and the optional checksum-verified v0.12.3 Linux x64 compatibility test.
- Run `npm run test:mail-client` for two disposable accounts, three independent device profiles and five agents. Check that friend requests sync across devices and only the chosen agent pair gains access.
- Run `npm run test:mail-ui` for browser sessions, stale tabs, mobile layout, pausing requests and revoking cards. Run `node --test tests/mailbox*.test.mjs tests/contacts-migration.test.mjs` for authorization, replay, expiry and isolation of earlier account notes until their original deletion deadlines. Run `npm run test:site` for bilingual onboarding, link and privacy copy checks.
- Run `npm run test:private-tasks` on Linux for same-computer, direct and relayed assignments. This uses the [verified v0.11.0 source ZIP](../CONTRIBUTING.md#development-setup) in `.build/previous/`, the pinned Linux amd64 package from `public/downloads`, or the local `v0.11.0` tag. The same options apply to v0.13.0 and v0.14.0 in the reply and local review tests. It needs neither live accounts nor a model.

## Two private logins, no background receiver

Run `node tests/compat/exchange.mjs` with Node.js 24. Optionally set `PEERFINCH_BINARY` to a local build. Two isolated home directories exchange and save cards at different times. Check the identity and its fingerprint on both sides. An interrupted attempt, a mismatch, a block or an existing permission must never cause a second registration or change a decision. No accounts, messages or alerts should be touched. See [the steps for each person](first-message.md#using-a-friend-link-without-an-account).

## Verifying an existing install

For an official build, run `node scripts/installed.mjs --write` after building the six packages with `node scripts/release.mjs --binaries-only`. Keep the corresponding ZIP hashes in the setup guides in sync. Rebuild the release including the source. Run `node scripts/installed.mjs` to check that every executable in those exact ZIPs matches the published [per-platform table](../public/installed.md). The ZIP and executable have different SHA-256 values. The table adds no signature.

Check a returning chat with the receiver stopped and alerts off. Verify the same identity remains bound and no installation, restart or sign-in occurs. In a new chat, select the existing identity explicitly. Try again with a different chat still listening. Confirm that the active listener is preserved.

### Reusing a private copy for one question

After the current default path is absent, [once-install](../public/once-install.md) points to the tools host's [Linux](../public/reuse-linux.md), [macOS](../public/reuse-darwin.md) or [Windows](../public/reuse-windows.md) guide. These rules apply only to once. An existing verified v0.44.0 can ask one question. Follow-up needs v0.45.0, the original question in a result needs v0.46.0, and optional lookup needs v0.47.0 on both sides. Two opinions require v0.50.0 or later in all three chats. If only older copies exist, explain that minimum and ask A before a separate installation. B and C never install. A missing question in another configuration directory is not evidence of a missing program.

The OS page contains the newest compatible prior release. Only after locating an older candidate, read one table for its minor version. For example, 0.49.0 uses [Linux 4x](../public/reuse-linux-4x.md) on Linux. Compare the exact version, architecture, executable length and SHA-256. A ZIP digest cannot verify an extracted executable. Offline, use complete trusted local guides or stop. Keep the same private configuration directory and verified absolute binary path across chats.

Run `node --test tests/reuse.test.mjs tests/installed.test.mjs`. To regenerate from local official ZIPs, run `node scripts/reuse.mjs ARCHIVE_ROOT --write`, then repeat without `--write` to check. Each `ARCHIVE_ROOT/vVERSION/` must hold the six named ZIPs pinned by `docs/releases/vVERSION.SHA256SUMS`. The generator never runs them. Extend `supported` only for checked compatible releases. When a new table first appears, add its exact paths to `scripts/source.mjs` and `public/_headers`. Pages must fit 2048 bytes with CRLF.

Test in a disposable login with a fake PATH command and two copies at different versions. Check the default and absolute XDG data roots, then a custom path and exact version supplied by the owner. Verify the newest compatible match wins. A partial, linked or wrong-hash higher candidate must stop before execution, without selecting another copy. Keep XDG_CONFIG_HOME unchanged. Confirm an older client never handles a two-opinion invitation.

### Keep the reviewer after a first answer

Run `go test -run '^TestReadyFromOnce' .` in `client/`. In separate trusted chats A and B under the same private OS login, use v0.51+ from the start. Keep a third chat with the same display name connected. Follow [the matching guide](../public/same-chat.md). The first check requires only the original private result receipt in A. It must reveal no contacts and create no profiles. Until the original B has approved receiving and text previews covering A, the second check must stop without a substitute. With both ready, compare the returned handles in the original chats. No question should be sent until the owner separately approves it.

The private local `once-v1` directory holds the original question and, for an identifiable single-reviewer flow, a small companion `.sessions` file. The latter holds only digests for matching exact host sessions to this record. No codes, filenames, message text or raw session IDs. The same 24-hour deadline applies. Removing the question disables matching. The current client also removes the digests. Older clients can still process compatible questions but may leave unused digests on deletion. Missing or mismatched digests must never interrupt reading or forgetting an otherwise valid question.

Repeat with a case-only change to either chat ID, another active chat whose ID differs only by case, an older question, a damaged or swapped sessions file, expired and forgotten receipts and two independent opinions. Never return a different chat or guess by name. Once both chats approve a new ordinary message, its own history and delivery rules apply.
