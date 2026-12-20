# Verification · 复现与证据

Run all commands from the source root unless a step changes the directory. Use temporary local profiles and synthetic payloads. Do not use production secrets or real customer data. A local check never publishes a Worker.

## First delivery from the host · 本机试发

Run `npm run test:try` on Linux with the Claude Code and Codex CLIs on PATH. To check an extracted release instead of building, use `node tests/try-hosts.mjs /absolute/path/to/peerfinch`. This optional check uses isolated home directories, no credentials and no model turns. It verifies a single transfer, registers and removes both hosts, checks Claude Code's connection and drives all four tools through Codex App Server. It matches the transmitted sample digest, confirms that a same-named project file remained untouched and reconnects to a fresh history. This does not test a model's ability to follow the setup prompt.

The default Go tests also check rejection of another contact, a different file, traversal, multiple files and extra arguments, including when a same-named file exists inside the test share. The website checks cover prompt selection, clipboard fallback, the two languages and release links.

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
```

The test creates a temporary Codex home, starts a local Worker, configures a test profile and calls `mcpServer/tool/call` through Codex App Server. It queues a 133-byte sample ZIP while the second endpoint is offline. A real DeepSeek MCP client component registers the same four tools and queries the inbox. The test compares an explicit owner export with [the synthetic ZIP](../tests/fixtures/orders-1.8.2.zip), sends a reply and checks that Codex can retrieve it.

No user account, model turn or desktop UI is involved. The optional evidence line contains only synthetic fixture metadata. A Codex warning about not creating helper aliases in a temporary home does not affect this test. If either client changes its API, record its exact version and the step at which the check fails.

## 已验证和未验证

The [large-file check](large-files.md) is opt-in. It exercises real WebRTC over a local TURN server. Billing tests operate on integer arithmetic, signed protocol fixtures, an isolated SQLite ledger, failure cases and a closed checkout. They never submit a live payment, invent a customer receipt or open a public site.

| 范围 | 本轮本地观察 | 不能据此推断 |
| --- | --- | --- |
| 单元和端点测试 | 原生端点、独立自测包、Worker 账本和网站用例，另跑 Go 并发检测 | 安全审计或任意负载下的可用性 |
| 同机双向 | 两端同时发送，各 8 MiB，校验一致 | 真实外网速率或大文件续传 |
| 双进程与浏览器 | 各自覆盖直连、强制本机 TURN、自动模式，1 MiB 完整收发 | Cloudflare 生产 TURN 使用效果 |
| 空闲会话 | Linux x64 上有 Codex CLI 双会话实录。三台电脑的 Codex App Server 实测均能自动读到正确编号 | 退出后自动启动、睡眠状态、桌面聊天窗口或固定延迟 |
| 两个工具 | Codex App Server ↔ DeepSeek Harness MCP 客户端组件 | 模型自主规划、全平台桌面兼容、闲置时自动唤醒 |
| 操作系统 | Linux x64、Apple Silicon Mac、Windows x64 实际运行了归档中的客户端和自测包 | Intel Mac、Windows ARM64、Linux ARM64 真机验证和代码签名 |
| 不同网络 | 早期 Linux 与 Windows 直连两次超时。后续 [Cloudflare 三机实测](cloudflare-check.md)完成四次 ZIP 往返，Windows 首次中继 1 MiB 超时，TLS 443 复测通过 | 内地与海外区域试点结果、稳定吞吐量、VPN 兼容率 |

## A regression worth keeping

Queue two incoming messages that require approval. Approve only the second one. It must arrive even while the first remains pending. Change the contact to free mode. The earlier pending message must remain held. Drop one acknowledgment after storage and reconnect. The sender must recover the receipt and the receiver must still have exactly one entry for that message ID.
