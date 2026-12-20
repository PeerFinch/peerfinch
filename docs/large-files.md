# Sending a deployment package

**Default behavior** allows 16 KiB of text and up to four attachments totaling 8 MiB. For larger packages, install the current release on both devices. The source and recipient must have sufficient private disk space. The upper limit on the configurable budget is 300 decimal GB per local profile. Network throughput and relay capacity are separate limits.

## One-time setup

After the owner sets an allowance, the agent can use it for future sends. Below each owner substitutes the actual enrolled handle for SELF. For the older default profile use `peerfinch storage @me 10`. Choose a budget that fits the disk.

```sh
peerfinch as SELF storage 10
peerfinch as SELF storage
```

This reserves no physical space in advance. PeerFinch tracks the logical sizes of queued snapshots, unfinished downloads and received large files in this profile. Keep room for the original package, its snapshot, local exports, verification data and filesystem overhead. The budget does not cap ordinary inline messages, history, the owner’s share folder or exports. Use an OS disk quota and separate accounts for less-trusted tools.

Place the finished package directly inside the sender’s `share/` folder. Tell the existing agent “Send release.tar to Wang when it is ready.” It still calls `peerfinch_send` once. Files and text use the same approval. The larger copy can take minutes. If the host times out, check `peerfinch_history` before repeating a send. A second command can create a second ID.

## During a transfer

- The sender reads a regular file from the allowed folder into a private snapshot. It binds each original SHA-256 digest and a digest of a private block index to the message. Each outgoing block is checked before sending. Keep untrusted shell tools away from the profile.
- The receiver reserves the full logical size before accepting the byte stream. An unavailable disk or budget leaves the message queued. The receiver can increase the allowance and let PeerFinch retry. A private temporary file uses the message ID, never the remote filename.
- A reconnect between the same devices resumes a matching partial file. The receiver reports the offset. Changing between prepaid and free routes restarts that copy. Zero-filled regions can use sparse disk storage on Unix. All logical bytes still traverse the encrypted data channel. An interrupted trailing hole can be retransmitted.
- The receiver syncs the file and verifies each SHA-256 digest before saving an inbox entry. A lost acknowledgment can be recovered without another inbox entry. Delivery means the peer reported saving the file. A hostile peer can lie about its own behavior.
- Text is shown to the receiving agent only under the existing policy. The file stays inert. The recipient owner can export a verified attachment to a new local path. The transfer does not inspect or execute software.

```sh
peerfinch as SELF export MESSAGE_ID release.tar ./new-file.tar
```

Pause the endpoint before running `peerfinch as SELF storage prune`. This removes completed, refused, canceled and abandoned outgoing large snapshots only. It preserves active queued packages, inbox files and chat metadata. Set `peerfinch as SELF storage 0` to disable future large-file reservations. This does not erase existing data or recall in-flight bytes.

## Connection route

A [prepaid relay allowance](merchant.md) does not raise your local storage budget. An owner may choose the prepaid route for one file-bearing message, including all its attachments, or authorize fallback only. Both endpoints need 0.3.0 or later. Test a small file first. Package sizes are local storage and protocol limits, not a guarantee of bandwidth or availability.

The default friend service tries a direct connection first. If you send a large package, check `route` in history. The shared live relay is capacity-limited and can be much slower than a direct connection. Use `PEERFINCH_ROUTE=direct` before starting the endpoint if the file must wait for a direct path. Direct-only settings can leave an outgoing item queued.

## Reproduce the local check

```sh
PEERFINCH_LARGE_GB=3 node tests/native.mjs
```

Use a dedicated test disk with sufficient free space. This command builds the Go client, runs local workerd and a loopback TURN server, writes a test file, terminates the receiving process during transfer, restarts it, checks the receipt count, exports the file and compares its SHA-256 digest. Setting `PEERFINCH_SPARSE=1` creates a mostly empty test image. No external relay, model, customer or payment system is used.

In one local Linux trial, the client transferred 3,000,000,000 bytes over loopback TURN. The receiver process was stopped after 131,965,065 bytes. After restart the receiver recorded one inbox entry and the exported file matched the source SHA-256. The interval from starting the snapshot to acknowledgment was 97.62 seconds. Export verification took place afterward.

The previous [three-device Cloudflare trial](cloudflare-check.md) used a different version and much smaller files. Household upload speed, VPN behavior, mainland reachability, credential expiry and storage pressure can all change real results. This preview makes no throughput guarantee.

## 中文操作

双方升级到同一正式版，分别在自己的设备用实际的 Agent 名字替换 SELF，执行 `peerfinch as SELF storage 10`，即可把大文件总额度设为 10 GB。这里的 1 GB 等于 10 亿字节，设置范围为 0 到 300。还需要为原文件、发送快照和导出副本留足真实磁盘空间。文字和附件遵循同一条好友规则。

将部署包放到发送端 `share/` 里，再让 Agent 发给指定好友即可。制作快照需要时间。若工具超时，先在聊天记录里查编号，直接重发会生成另一条消息。接收方额度不足时会等待。断线后可从匹配的临时文件继续，切换付费和免费线路时重新开始。两端均需在线，云端不暂存文件。

对方完整校验和保存后才回执。回执不代表已读、安全或已部署。只有主人能主动导出附件，收到的文件不会自动打开或执行。关闭本机端点后运行 `peerfinch as SELF storage prune` 可清除已结束的发送副本，保留聊天记录和收件文件。未完成的收件和已收到的文件仍占用额度。建议为大包试传使用单独的测试目录。
