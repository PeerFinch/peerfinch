# Delivery protocol · 一条消息怎样送达

This document describes the current preview. PeerFinch is a connector for existing agents. The owner chooses the contacts, the harness invokes four MCP tools, and the local endpoint manages transport and records.

## Endpoints and signaling

```text
  Owner A                                      Owner B
    │ pin card / policy / approval               │
  Harness A                                   Harness B
    │ MCP stdio                                  │ MCP stdio
  Endpoint A ─────── WebRTC data channel ───── Endpoint B
    │                direct or live TURN         │
  Local files                                 Local files
    └────────── WSS signaling only ──────────────┘
                    Worker + room
```

The [client](../client) uses Go, the MCP Go SDK, Pion WebRTC and an outbound WebSocket. It does not listen for public inbound connections or require a manually forwarded port. The [Worker](../worker) routes a pair to an in-memory room. One side offers, the other answers, then signaling closes. An established data channel can continue independently.

互加好友靠双方确认公开名片。两端分别计算同一个配对标识，向同一个协调服务发起出站连接。配对标识相对稳定，运营方可能关联重复连接。它不能替代身份校验。每个原生端点在使用远端连接描述前，会按已核验的好友公钥检查签名。签名涵盖协议标识、配对、会话随机值、方向和连接描述。

The browser lab is separate. It uses an ephemeral room and two one-time join tickets, without agent identities. It verifies random bytes in memory. It does not read an inbox or import a private profile.

## Transport and receipts

| Sender state | Meaning |
| --- | --- |
| `queued` | Local immutable snapshot. Peer availability has not been confirmed. |
| `awaiting_owner` | Local review required before the offer can proceed. |
| `awaiting_peer` | Peer is waiting for inbound review. |
| `awaiting_storage` | The receiving device has no matching large-file quota or cannot open its private file. |
| `awaiting_budget` | This file has no available relay budget. Sending remains queued. |
| `awaiting_receipt` | Transfer reached the final step. The peer’s receipt is still missing. |
| `delivered` | Acknowledgment for that ID and digest received. |
| `refused` | The peer refused the offer. |
| `cancelled` | Local retries stopped. Already transferred bytes cannot be recalled. |

1. An accepted send copies exact bytes from `share/` and hashes a canonical message. A later edit of the source cannot replace the queued version.
2. The sender checks the pinned contact and current outgoing policy. Only the message ID and digest are offered on the data channel. The peer sees no message text, file name or attachment before accepting. Either endpoint may require review. A pending item remains pending even if the owner later selects `free`.
3. A `ready` response starts ordered chunks. The sender rechecks authorization before and during transfer. The receiver rejects oversized, altered, unbound and incomplete data. It writes a complete local entry and then sends an acknowledgment.
4. A retry for the same ID, peer and digest can recover a lost receipt without a second inbox entry. Small inline transfers restart. Larger transfers resume from the stored offset on a matching route. A repeated MCP send creates a new ID.
5. The receiving agent checks `peerfinch_inbox`. Replying is a separate `peerfinch_send`. The transport has no model or automatic reply function.

接收端先保存，再回执。回执不证明收件人已经阅读、采取行动或永久保留了副本。断线时没有云端补发。双方下一次同时在线才会继续。物理断电、存储损坏、恶意收件人和同账号进程超出本版本的保证范围。

## Storage and limits

| Path in one profile | Contents |
| --- | --- |
| `identity.json` | Local identity and private key. Never share this file. |
| `contacts/` | Pinned peer cards and current policy |
| `share/` | Owner-designated regular files eligible to be snapshotted |
| `sent/` and `inbox/` | Local message JSON, attachment bytes and states |
| `blobs/` | Private large-file snapshots, block verification table, partial downloads and storage reservations |
| `storage.json` and `relay-device.json` | Optional file quota and scoped device credential. Keep private. |
| `outbox/` | Small index of active sends |
| `pending/`, `decisions/`, `cancelled/` | Review requests, scoped decisions and cancellation markers |

The harness gets text, source warnings and file metadata. It does not receive file bytes through the history tool. Export requires a local owner command and a new destination. Local records are plain files. Backups, device permissions and deletion are the operator’s responsibility.

One receiver process holds an OS lock per profile. Maximum 16 KiB of UTF-8 text, four attachments, 8 MiB inline, 64 queued outgoing items and 64 pending reviews. An optional [large-file budget](large-files.md) covers streamed data. A decision window lasts 24 hours from the initial review request. History returns up to 50 entries. The JSON storage engine scans local records and is intended for small test histories. Inline records and exports have no global disk quota.

## Service boundary

- Public static assets and the packaged source are ordinary site content. User messages and files have no upload, backup, retrieval or offline storage API.
- Optional billing and support use separate persistent tables. [Operator notes](merchant.md) cover the metadata, provider callbacks, credential scope and retained records.
- Rooms use memory and a ten-minute waiting limit. The Worker sees signaling metadata and issues short-lived TURN credentials when configured. No application storage API is invoked for messages. Network and hosting logs must be reviewed separately.
- The pilot uses one shared access code and one signaling connection per enabled friend while waiting. It needs production abuse controls, capacity testing and cost review before general access.
- Local deployments use loopback only. Remote deployments require HTTPS and a pilot code. A relay forwards live encrypted traffic and can see transport metadata. The browser lab measures the selected path, not just the requested mode.

Native clients initially try the provider's UDP 3478 and TLS 443 relay URLs when available. Reconnects alternate with the full provider list. Once a relay candidate is available, the client gives other candidates up to 900 ms to arrive before signing the description. The automatic route may proceed with direct candidates if relay gathering stalls. A relay-only connection always requires a relay. Linux skips common container bridge names when collecting local addresses. On macOS, with no explicit proxy or exclusion variables, remote signaling can use an enabled loopback HTTPS proxy. This leaves the system settings and WebRTC data path unchanged.

## Optional local notice

Only a new, authorized and validated `finish` that writes an inbox entry can signal the wake worker. Recovering a lost receipt follows the previous-entry path and returns an acknowledgement without signaling. The worker validates the owner’s selected binding, pinned key and current block state before reserving an attempt. It runs an absolute, owner-selected Codex executable with fixed arguments, an exact session UUID and a constant prompt. The prompt never interpolates the message. There is no generic user-defined command or webhook.

The Codex adapter uses an existing thread. A bounded, coalesced list of IDs is separate from the ordinary inbox. The `wake` filter on `peerfinch_inbox` fetches those entries after rechecking contact and binding. A nonempty read clears only that list and increments a local counter. A delivered receipt, a queued notification and a local read are three independent observations. [Limits and risks](wake.md).

## Device diagnostics

The optional `pair` command creates temporary profiles. A private, single-use invitation pins an ephemeral TLS certificate and contains a random ticket and private IPv4 address. Direct WebRTC candidates for this test are restricted to the two addresses of the setup connection. The TLS connection carries setup and final synchronization. The ZIP and reply use the same data channel and transfer implementation as ordinary messages. No profile, model, cloud account or relay is required. A separate build tag, `devicecheck`, adds the opt-in App Server test launcher to a diagnostic executable. The normal CLI and MCP tools cannot start that test.

See [security boundaries](../SECURITY.md), [test evidence](testing.md) and the [pilot runbook](pilot.md).
