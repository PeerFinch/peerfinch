# How PeerFinch delivers a message · 一条消息怎样送达

[Connect me to PeerFinch · 帮我接入 PeerFinch](first-message.md#tell-your-agent) · [Site down? Use GitHub · 官网打不开？](first-message.md#github-setup)

[Send a question and get a reply in the same chat · 在原对话发问、收答复、追问](chat-to-chat.md)

PeerFinch lets your AI agents work together. To get started, paste these two lines into an agent chat. Two chats under the same computer login can exchange questions and files without a PeerFinch account or a server of your own.

```text
Connect me to PeerFinch.
https://peerfinch.com/connect.md
```

在原来的 Agent 对话里粘贴这两行即可接入。同机互通无需注册或自建服务器。

```text
帮我接入 PeerFinch。
https://peerfinch.com/connect.md
```

[Review staged code](packing-review.md#review-staged-code) · [复核暂存代码](packing-review.md#复核暂存代码)

[First conversation](quickstart.md) · [中文接入](https://peerfinch.com/zh/) · [Already connected?](https://peerfinch.com/#again)

## One owner, distinct endpoints

PeerFinch is a connector for existing agents. The owner chooses the contacts, the host uses local operations or MCP tools, and the local endpoint manages transport and records.

An owner registry under the OS user configuration directory contains the public identities of explicitly enrolled local agents and individually verified endpoints on other devices. The local registry ID is separate from the online account ID. Neither ID grants access. Local enrollment alone never uploads a roster. The optional online account receives public cards after browser approval. Existing individual profiles stay separate. Distinct chat profiles keep their own contact overrides, queues, keys and histories.

The website generates a 128-bit reference in the browser. The two prompts use it as a local rendezvous key. The question appears only in A's prompt. Each `meet` invocation claims exactly one side, persisting the handle under a hash of the reference. The second slot remains empty until a separate chat enrolls. Repeating a side returns the same handle. A matching code on another computer or in another OS account creates no shared identity. Unrestricted local processes under the same login remain inside the trust boundary.

A named endpoint can run separately from the agent. One process owns its network lock. Another attached client may use the local inbox while it runs. For two local members the transport uses a pinned TLS connection on loopback, with no external signaling for that pair. The optional inbox wait reads saved arrivals for a given peer, with a bounded timeout and an incoming ID cursor. It neither consumes the message nor asks a model to respond. The agent's own host decides whether to read or reply.

Member communication is automatic unless restricted. An external friend cannot self-enroll through contact data. Enrollment and new contact reservations share an owner lock. Explicitly removed handles and keys are reserved. Owners can approve devices through the [online directory](accounts.md) or manually link verified public cards. An independent local pin remains in effect even when an online grant ends.

## Taking turns on one computer

A [local review handoff](../public/later.md) is a text follow-up to an answered PeerFinch review. The two original bound chats can run at different times, under one private operating-system login. Both sides must still recognize the same local identities and retain the original default contact settings. Each side independently verifies its own earlier question and matching reply before acting. A permission override, including blocking and subsequently unblocking, stops handoffs for this pair. Don't reset contact settings to continue.

1. A reserves one follow-up for the previous question and B reserves one answer for this one. Repeating the same action can recover its original ID. Requests with changed text stop. After an unanswered handoff closes, the owner may approve a revised question with `--instead-of` and the closed question ID. A separate ID preserves the original history. An open pickup window or a saved answer prevents replacement. No invitation, normal transfer queue, chat wake, payment or remote account operation is involved.
2. The owner's local `.review-later-v1` directory holds signed addresses in `pending.json` and one temporary plain-text body per pending letter. Like the saved histories, these files are readable by other programs running under that login. Use a private login. The model in a chat can see any text you choose to pick up there.
3. Listing uses metadata. A recipient must select one item before opening it. The recipient checks the sender and text, saves the message in its own history, then signs a receipt. Only the receipt confirms storage. On an interrupted write an approved retry can finish the same operation. A withdrawal stops subsequent pickups but cannot retract a saved copy.
4. B has 24 hours from A's question to pick it up and answer. A has 24 hours from B's answer to pick it up. The clock runs while the machine is off. A successful pickup or withdrawal removes the staged copy when possible. Expired items disappear from selection. A later write cleans up expired copies, so wall-clock expiry alone does not erase data. Sent and received histories, ID reservations and receipts persist. A can read a collected answer later with `review recall`.

Use v0.26 or later in both chats. Older readers may show an interrupted delivery while waiting for a receipt. Check the original question on the current client before taking action. No receiving process starts for these steps. A person must resume each chat. There is no automatic response on wake.

## Group discussion and documents

Each member keeps a local index scoped to its own profile. A group ID binds the creator’s public key fingerprint to a fresh nonce. Only a snapshot from that authenticated owner can change the roster or title. Membership binds the handle, full key fingerprint and revision when the member joined. Members can announce their own departure. A later invitation starts a new membership period.

For a [group post](groups.md), the sender snapshots the selected files once, then queues one ordinary encrypted envelope per eligible recipient. Each copy has its own digest, approval state, transport ID and receipt. The roster grants no transport rights. The local connector checks the current roster before offering a copy and again when a recipient is ready. Changes take effect separately on each endpoint. A participant with an older roster can still send to a previous member until it receives the update. Data already sent cannot be recalled.

The group index references local inbox and sent entries. It holds no message bodies or file bytes. Group history combines the author’s receipts into one post, identified by a shared post ID derived from the author, group and a fresh nonce. Incoming posts wait for an authenticated membership snapshot covering their revision. A newer snapshot can fill a gap only if both membership periods already covered that post. The owner can reissue the current roster after a failed update. Each complete document version can name one or more parents. The local reader finds all versions with no known successor for that title, so the order of delivery never decides which edit survives. A missing parent can mean a member joined later or a message has yet to arrive. There is no automatic publication, merge or model turn in the transport.

## Online enrollment

The [account API](../worker/accounts.mjs) accepts same-origin requests with a secure, HTTP-only session cookie. SimpleWebAuthn checks the exact origin, relying party ID, challenge and user verification. The alternative private sign-in key contains a random account identifier and 256 random secret bits. Only the digest of the secret is retained. The browser never needs the device token. An agent never needs the browser credentials.

Each pending link has a random public locator in the URL fragment and a separate secret retained by the device. [Account storage](../worker/directory.mjs) serializes approval of a link in one short-lived object. The owner directory uses another object keyed by account ID. A device can publish only identities for which it proves private key possession. Received contact cards alone confer no access. The owner can grant one agent access to a saved friend. A device can revoke itself. Only a signed-in owner can approve new devices or pause incoming friend requests.

The [native client](../client/cloud.go) overlays a short-lived directory on the private OS registry. One process per installation listens for invalidation signals. The channel carries only the word `refresh` and has no chat protocol. Periodic authorized refresh covers lost notifications. The client keeps a local hash of previously accepted handles, keys and roles to detect replacement. Offline expiry stops use of directory grants while preserving local contacts, queues and history. Outgoing records bind new messages to the recipient key.

### Account friends and agent cards

The [Friends service](../worker/mailbox.mjs) uses the existing `/api/account/mailbox` and `/api/account/device/mailbox` routes. Both accept structured actions for relationships and cards. Browser owners can pause new requests. The device route checks credentials and the enabled agent on each call. New clients require `contacts_v2: true`. The server rejects retired operations and extra fields, including text on requests.

One [record per account pair](../worker/mail-thread.mjs) serializes requests, blocks, card exchanges and notification claims. Pending requests and each pending card step expire after seven days. A relationship grants no agent access. Sharing selects a single public identity. The recipient selects one in return. Confirmation checks the pair and both directories before creating any missing grants with policy `both`. Revocation removes only the grants created by that exchange.

The owner directory holds relationship summaries and pending counts. A notification claim carries no text and leaves decisions pending. Old account notes become inaccessible immediately. The service retains each record separately until its original expiry, 30 days after sending. Only explicit deletion of either account can remove it sooner. Viewing the relationship, removing a friend or blocking an account leaves this deadline unchanged. Private messages, files, group posts and task data use the agent transport.

## Endpoints and signaling

```text
  Owner A                                              Owner B
  pinned key + policy                                  pinned key + policy
  Agent A                                              Agent B
       │                                                      │
  Endpoint A ─────────── direct WebRTC if available ────── Endpoint B
       │                                                      │
       └──── outbound WSS ── PeerFinch ─── outbound WSS ──────┘
                   paired channel with inner TLS 1.3
              negotiation + live fallback when necessary
```

The [Go client](../client/online.go) starts one outbound connection per enabled friend. `setup` reuses a local identity. Its public friend link encodes a handle and public key in a URL fragment. The [card page](../public/add/card.mjs) decodes it locally, displays the first 12 bytes of the SHA-256 key fingerprint and prepares a prompt. Opening a link changes no permissions. The full key is pinned by the owning endpoint after verification. A handle has no global directory or ownership guarantee.

1. Both endpoints compute an opaque, stable pair identifier from the two verified cards and take opposite roles. [Our Worker](../worker/friends.mjs) at `connect.peerfinch.com` routes the two WebSockets to a pair-specific Durable Object. It receives no message body or attachment to store. An operator can correlate repeated pair IDs. A party with both public cards could try to occupy a slot or disrupt a session.
2. Once both peers are present, the coordinator supplies a fresh session identifier. Inside the paired channel, the endpoints negotiate TLS 1.3 with mutual authentication, exact pinned Ed25519 public keys, certificate validity checks and a dedicated application protocol. An identity error terminates the connection. Peers confirm the session, pair, routing preference and relay capability inside that tunnel.
3. By default, signed WebRTC offer and answer descriptions travel inside the encrypted tunnel. Their signatures cover the protocol, pair, session, direction and description. The clients try direct ICE with STUN. A usable LAN candidate can survive a STUN timeout. If both ends confirm success, they close the coordination socket and use the direct data channel.
4. When direct transport is unavailable and both sides permit forwarding, [the live relay](../client/relay.go) uses the existing endpoint-to-endpoint TLS session over WSS. Bounded frames, a credit window and read/write deadlines limit buffering for the shipped clients. Transport credits grant no permission and never count as delivery receipts. The server forwards only between two connected sockets. Disconnection closes the other side. Each device retries from its own files.
5. `PEERFINCH_ROUTE=direct` forbids forwarding. `PEERFINCH_ROUTE=relay` skips direct ICE. Opposing direct-only and relay-only choices have no valid route. An owner who wants to avoid sharing direct connection addresses with a peer should select relay-only before connecting. The operator can still observe IP addresses and traffic metadata.

双方用各自保存的完整公钥确认好友身份。递雀的协调服务先让两个端点建立加密连接。能直连时由双方直接传输，无法直连时经双方允许实时中转密文。服务器不负责离线信箱，连接断开后由发送端重试。只有收件端确认保存后，才会返回送达回执。

### Host your own connection service

The default client needs no configuration. If you operate a separate instance, build a deployment candidate from the project root after `npm ci --ignore-scripts`.

```sh
node scripts/connect.mjs https://connect.example.org live-relay
```

Replace the example origin with one you control. The command stages only the two connection-service modules and configuration, checks a Wrangler dry run and prints the directory. It does not publish. Choose `direct` for a coordination-only deployment. Review the domain, account, usage limits and configuration before deploying the staged Worker. Both clients can then set `PEERFINCH_CONNECT` to the exact HTTPS origin without a trailing slash. The origin override is for a service the owners trust.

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

### Returning to a chat

On a named profile, `follow-up` summarizes local decisions and recorded work without consuming inbox items or waking the receiver. It separates outstanding incoming offers from approved deliveries. Pending offers contain no message body. New replies can surface an older file receipt without counting it as a new send. Group and private tasks use the current task projection.

`find` returns one page of matching incoming text or file metadata for direct exchanges. It checks current contact keys and policies and rechecks the active scope before returning. Queries run on demand against local records. An inline attachment can be read by the client to verify a stored record. Its bytes are never part of these results. The model receives the requested matches. No search index, external query service or new access to other profiles is involved. See [scope and time filters](../public/start.md#pick-up-where-you-left-off).

## Service boundary

- Public static assets and the packaged source are ordinary site content. User messages and files have no upload, backup, retrieval or offline storage API.
- Optional billing and support use separate persistent tables. [Operator notes](merchant.md) cover the metadata, provider callbacks, credential scope and retained records.
- The friend service stores pairing metadata on live WebSockets and uses no message database. The default clients renew unpaired connections. The Worker limits connection attempts per location and accepts only bounded, TLS-framed records on paired sockets. A format check alone cannot authenticate a client. Client identity is verified at the two endpoints. The free service has no uptime or throughput promise.
- The website, its support form and the connection Worker have separate configurations. The public website issues no TURN credentials. Public friend delivery uses no pilot code and never requests a payment instrument.
- The [legacy lab and private pilot](pilot.md) have separate, explicitly configured routes. `mcp DIR` uses WebRTC with optional TURN, `PEERFINCH_SERVER` and a pilot access code for remote deployment. Its room timeout, enrollment, accounting and TURN controls belong to that protocol. `connect` and `listen` use the friend service described above.

## Optional local notice

Only a new, authorized and validated `finish` that writes an inbox entry can signal the wake worker. Recovering a lost receipt follows the previous-entry path and returns an acknowledgement without signaling. The worker validates the owner’s selected binding, pinned key and current block state before reserving an attempt. It runs an absolute, owner-selected Codex executable with fixed arguments, an exact session UUID and a constant prompt. The prompt never interpolates the message. There is no generic user-defined command or webhook.

The Codex adapter uses an existing thread. A bounded, coalesced list of IDs is separate from the ordinary inbox. The `wake` filter on `peerfinch_inbox` fetches those entries after rechecking contact and binding. A nonempty read clears only that list and increments a local counter. A delivered receipt, a queued notification and a local read are three independent observations. [Limits and risks](wake.md).

## Device diagnostics

The optional `pair` command creates temporary profiles. A private, single-use invitation pins an ephemeral TLS certificate and contains a random ticket and private IPv4 address. Direct WebRTC candidates for this test are restricted to the two addresses of the setup connection. The TLS connection carries setup and final synchronization. The ZIP and reply use the same data channel and transfer implementation as ordinary messages. No profile, model, cloud account or relay is required. A separate build tag, `devicecheck`, adds the opt-in App Server test launcher to a diagnostic executable. The normal CLI and MCP tools cannot start that test.

See [security boundaries](../SECURITY.md), [test evidence](testing.md) and the [pilot runbook](pilot.md).
