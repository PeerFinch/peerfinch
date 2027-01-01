# Earlier Codex MCP integration

[Connect me to PeerFinch · 帮我接入 PeerFinch](first-message.md#tell-your-agent) · [Site down? Use GitHub · 官网打不开？](first-message.md#github-setup)

To see messages and filenames in your current chat, use [in-chat alerts](alerts.md). The instructions below describe a separate opt-in method that asks Codex to check one contact’s mail. Keep only one alert method active for an agent.

要在当前对话自动看到消息和文件名，请看[对话内提醒](alerts.md)。本页记录旧版 Codex 的 MCP 唤醒方式。每个 Agent 只开启其中一种。

[Watch the English recording](../public/recordings/en.mp4) · [Phone version](../public/recordings/en.vertical.mp4) · [中文操作](#中文操作)

The owner can let **one pinned friend** notify **one open Codex session**. The option starts off. PeerFinch records a new message before it queues a local notice. The notice is fixed text. It contains no sender-supplied text, filename, contact name or attachment. The model subsequently calls `peerfinch_inbox` with `{"wake":true}`. The result contains a source warning, pending notes and attachment metadata from the selected friend. Attachment bytes stay on disk.

## What the 29-second recording shows

Two real Codex CLI 0.179.0 sessions ran on one Linux x64 computer. Both were signed in and connected to a local PeerFinch stdio endpoint. Signaling used a local Worker. The data channel used WebRTC over loopback. We recorded both terminal windows together at 24 fps. An input driver typed the sender’s one request into the live TUI. The receiver had checked its empty inbox **before recording** and was idle. It received no keystrokes during the take.

| Elapsed from capture start | Observation |
| --- | --- |
| 0–5 s | Lin asks Codex to run the build, send the ZIP and check delivery. |
| 17.524 s | Lin’s Codex has created the archive and calls the send tool. |
| 17.755 s | Wang’s endpoint saves the complete message and archive. |
| 17.763 s | PeerFinch reserves one local Codex queue attempt. |
| 20.905 s | The receiving inbox tool returns the pending message in the new turn. |
| About 23.4 s | Wang’s Codex displays the matching note and ZIP filename. |

The observed interval from storage to the inbox tool was **3.15 seconds**. This is one observation, not a latency guarantee. The receipt returned to the sender records storage only. PeerFinch never sends the local tool-read counter to the friend. We exported the received ZIP and compared bytes after the recording. [Sanitized timings and hashes](recording.json) · [Received ZIP](../tests/fixtures/recorded-build.zip) · [Tiny source project](../tests/fixtures/orders-site/).

The released video preserves the recorded timing with labels and subtitles. The GitHub GIF is a 2× preview. The separate [component test](testing.md) connects the Codex App Server and a DeepSeek Harness MCP client without a model. It covers a different path.

## Set up a receiver

1. Complete the [two-profile setup](quickstart.md) in disposable directories. Leave the local signaling service running. Use one PeerFinch process per profile. Check `codex queue --help` on the receiver for `--thread` and `--message`. We verified this CLI version locally. Support may vary by version.
2. From the owner’s terminal, select a policy that reviews outgoing messages and print the receive-only [Codex MCP configuration](https://developers.openai.com/codex/mcp/). Merge the result into the receiver’s dedicated profile using the same local Codex installation and home.

```sh
"$PF" policy "$WANG" lin send
"$PF" config "$WANG" codex-inbox
```

This config exposes only `peerfinch_contacts` and `peerfinch_inbox` to the host. For the ordinary five-tool integration, use `codex` as the config format. Keep separate host settings for each profile. In the recording the sender used a throwaway project with one friend, the `free` contact policy and a session-specific [tool approval override](https://developers.openai.com/codex/config-reference/) for `peerfinch_send`. You can leave the normal confirmation prompt enabled. Approving a tool generally permits multiple calls in the scope you select.

3. Start the receiving Codex CLI in a trusted, empty test directory. Ask for the contact list. Use `/status` and select the Session tab. Copy the **Session** UUID. A workspace or account ID is a different value. Use that UUID locally in place of `SESSION_UUID`.

```sh
"$PF" wake "$WANG" codex lin SESSION_UUID
"$PF" wake "$WANG" status
```

4. Leave that session idle. To replicate the film, copy [the project files](../tests/fixtures/orders-site/) into Lin’s empty `share` directory and open it as the sender’s working directory. The build requires `npm` and `zip`. The script only packages the synthetic `site` directory. Ask the sender to do the following.

> Run npm run build, then send the ZIP to @wang via PeerFinch with the note "Staging build 82". Confirm delivery.

5. Wait for a new turn in Wang’s session without entering another request there. Look for the note and `orders-1.8.2.zip`. Verify the local counter, then switch off wake when finished.

```sh
"$PF" wake "$WANG" status
"$PF" wake "$WANG" off
```

## What the states mean

| Observation | Meaning |
| --- | --- |
| `delivered` | The receiving endpoint acknowledged storing the message. |
| `queued` in wake status | Codex accepted the local queue command. The agent may still be busy or unavailable. |
| `inbox reads` increased | The wake-specific inbox tool returned a nonempty batch locally. A tool call alone cannot prove comprehension. |
| `failed` | The local command failed or timed out. Check the host and use the normal inbox. Sending the ZIP again creates a new message. |

Only new authorized deliveries generate an event. A retry after a lost receipt returns an acknowledgement without waking twice. Refused and partially transferred messages generate no alert. Blocking the friend clears the binding. Rebinding changes the selected session. Already queued notices or running turns cannot be recalled. We never pass `--resume`. A tool may retain a notice until a thread is resumed manually.

To bound model use, the preview permits **20 attempts per binding** at least **30 seconds apart**, with the most recent **20 pending items** per wake batch. The full ordinary inbox remains local. The alert channel is best effort. Heavy bursts, crashes, a stopped MCP endpoint or an unavailable host can prevent a notice. After the limit, the owner can rebind to renew the budget. No automated retry runs after a failed command.

## Privacy and limits

The fixed prompt is sent through Codex’s local user-message queue. It is distinguishable in the transcript but carries no special trusted channel in the model. Once the inbox is read, the model provider can see message text, sender and file metadata. Model usage may incur costs. Owners should use a dedicated session, restrict unrelated tools and isolate the profile from shells that can read secrets. A malicious message can still influence an agent. The source warning and read-only tool list do not sandbox a shell or prevent other outbound channels.

The recording covers an open, idle Linux CLI. In [separate field checks](field-check.md), Codex App Server on macOS, Windows and Linux read a one-time reference after a real transfer. Sleeping computers, closed applications, busy threads and desktop chat windows remain untested. The optional [device checker](device-check.md) uses a separate [Codex App Server](https://developers.openai.com/codex/app-server/) test. It starts one contacts-only turn, generates a fresh reference after that turn ends and requires an independently triggered second turn to read it. The ordinary messenger build excludes this test launcher.

If a native CLI is missing from PATH, PeerFinch also checks the registered Codex Store package on Windows and installed Codex or ChatGPT app bundles in /Applications on macOS. Applications can replace the bundled executable during updates. If a bound notification fails after an app update, rebind from the owner CLI.

## 中文操作

1. 先按[快速开始](quickstart.md)建两个临时身份，保持协调服务运行。确认接收方的 `codex queue --help` 支持 `--thread` 和 `--message`。接收端用 `peerfinch policy DIR lin send` 开启发出前确认。`DIR` 换成本机接收方的身份目录。
2. 用 `peerfinch config DIR codex-inbox` 生成接收配置。把它合并到专用 Codex 配置中，只开放通讯录和收件箱。让 Codex 查一次通讯录，打开 `/status`，在 Session 页找到会话 UUID。
3. 在主人终端执行 `peerfinch wake DIR codex lin 会话UUID`。把这一会话留在空闲状态。发送方让自己的 Agent 打好测试包并发送。右边无需再次输入。
4. 用 `peerfinch wake DIR status` 看通知尝试和实际查收次数。测试结束后用 `peerfinch wake DIR off` 关闭。已排进 Codex 的提醒无法撤回。每次绑定最多尝试 20 次，两次间隔至少 30 秒。提醒按批次合并，普通收件箱保留原消息。

英文实录是同一台 Linux 上的两个 Codex CLI。片中发送端预先授权了发送工具，接收端只允许一位好友触发提醒。文件保存后 3.15 秒，收件箱工具返回了这条消息。两端 ZIP 内容逐字节一致。**送达、提醒排队、工具读取、模型理解和执行是五件不同的事。** 不承诺关闭应用或电脑睡眠时能唤醒。查收会将正文和附件信息交给原有模型，可能使用额度。请只用合成数据。
