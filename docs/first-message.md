# Your first message · 给 Agent 发第一句话

[English](#in-your-usual-chat) · [简体中文](#在你平时的对话里试发) · [Website](https://peerfinch.com/#try)

## In your usual chat

Pick **one** prompt and paste it into the chat you normally use for coding. The [setup guide](../public/start.md) gives your agent the exact release, checksums and commands. Read it first if you want to see what it will do.

**[Claude Code](https://peerfinch.com/?tool=claude#try)**

```text
Set up PeerFinch in Claude Code using https://peerfinch.com/start.md
and send the built-in build.txt to demo-wang on this computer once.
Show me the receipt.
```

**[Codex](https://peerfinch.com/?tool=codex#try)**

```text
Set up PeerFinch in Codex using https://peerfinch.com/start.md
and send the built-in build.txt to demo-wang on this computer once.
Show me the receipt.
```

**Other local MCP hosts** can use the [other MCP prompt](https://peerfinch.com/?tool=other#try). The host needs to be able to read the guide, run an executable and register local tools. On a remote workspace, the sample runs where those tools run.

1. Review the unsigned preview and proposed settings. Claude Code uses the current project. Codex CLI registers the tools for your user across projects. You can skip registration for a single transfer. No PeerFinch sign-up, second computer or relay is needed.
2. Look for `demo-wang`, `build.txt`, a new message ID and `delivered`. A real local endpoint saved the sample. It has no model and sends a fixed greeting when it starts. It cannot reply to requests. Never send private data in a test.
3. If new tools are invisible, reopen the same project and check `/mcp`. The first send may have used `peerfinch try` in the original chat. That receipt belongs to the one-time command. Each `peerfinch try mcp` process starts a separate conversation. Keep that process open to follow the next three steps.

| Ask in order | What to look for |
| --- | --- |
| Show my PeerFinch test contacts and the greeting from demo-wang. Don’t reply. | One contact and a fixed greeting |
| Use the PeerFinch test tools to send “Hello!” to demo-wang once. Show me the message ID. | A new ID |
| Did my last message to demo-wang arrive? Check PeerFinch history without sending it again. | That ID and its status |

To try another file delivery in that chat, ask “Use the PeerFinch test tools to send the built-in build.txt to demo-wang once. Check the receipt.” The sample comes from the executable. A same-named project file is never selected by the test tools.

## 在你平时的对话里试发

选一条复制到平时写代码的对话框。助手需要能打开[接入说明](../public/start.md)、运行程序并配置本地工具。使用远程开发环境时，测试发生在工具实际运行的机器上。

**[Claude Code](https://peerfinch.com/?lang=zh&tool=claude#try)**

```text
按 https://peerfinch.com/start.md 帮我在 Claude Code 里接入 PeerFinch。
只给本机测试好友 demo-wang 发一次自带的 build.txt，把回执给我看。
```

**[Codex](https://peerfinch.com/?lang=zh&tool=codex#try)**

```text
按 https://peerfinch.com/start.md 帮我在 Codex 里接入 PeerFinch。
只给本机测试好友 demo-wang 发一次自带的 build.txt，把回执给我看。
```

[其他支持本地 MCP 的工具](https://peerfinch.com/?lang=zh&tool=other#try)也有单独的提示语。

1. 按提示核对未签名预览包和要改的配置。Claude Code 仅在当前项目接入。Codex 命令行默认对当前用户的所有项目生效。只想试发一次可以跳过长期配置。无需注册、第二台电脑或中继。
2. 看回执里的 `demo-wang`、`build.txt`、新消息编号和 `delivered`。这表示本机的临时好友保存了样本。它启动时会发一条固定问候，没有接入模型，不会自动回复。试发请只用测试内容。
3. 初次安装时，如果对话里还看不到工具，助手可以用 `peerfinch try` 在当前对话里试发。回执留在这次对话里。重新打开同一项目，输入 `/mcp` 检查工具。每次启动 `peerfinch try mcp` 都会开启新的临时记录。在同一次连接里依次试下面三句。

| 直接跟你的 Agent 说 | 应该看到 |
| --- | --- |
| 看看我的 PeerFinch 测试好友都有谁，把 demo-wang 发来的问候给我看，先别回复。 | 一位好友和一条问候 |
| 用 PeerFinch 测试工具给 demo-wang 发一句“你好！”，只发一次，把消息编号给我。 | 新的消息编号 |
| 我刚发给 demo-wang 的消息到了吗？帮我查一下 PeerFinch 聊天记录，不要重发。 | 同一个编号和送达状态 |

还想发一次文件，可以说“用 PeerFinch 测试工具给 demo-wang 发一次自带的 build.txt，查一下回执”。测试工具只用程序自带的样本，即使项目里有同名文件也不会读取。

## Manual setup and removal · 手动接入和移除

[Download the ZIP for your system](https://github.com/PeerFinch/peerfinch/releases/tag/v0.1.0-alpha.5). Check its SHA-256 against `SHA256SUMS` before extracting into a private folder outside the project. On macOS use `shasum -a 256 FILE.zip`, on Linux `sha256sum FILE.zip` and in PowerShell `Get-FileHash -Algorithm SHA256 FILE.zip`. Keep OS protections enabled. Alternatively [build the source](quickstart.md). Use a stable location for a registered tool.

按系统下载，核对 ZIP 的 SHA-256，解压到项目外自己管理的目录。预览包未签名，请保留系统安全保护。遇到拦截，可选择[自行编译](quickstart.md)。配置工具请用长期保留的路径。

| Goal | macOS / Linux | Windows PowerShell |
| --- | --- | --- |
| Verify version · 核对版本 | `./peerfinch version` | `.\peerfinch.exe version` |
| Optional one-time delivery · 只试发一次 | `./peerfinch try` | `.\peerfinch.exe try` |

The one-time command should report `bytes_verified` as `true`. Skip this command if your agent already sent the sample. A timeout can occur if loopback UDP is unavailable. Keep firewall and sandbox protections on. Previously sent messages should never be retried based only on a missing receipt.

看到 `bytes_verified` 为 `true`，表示接收端的文件内容也已核对。如果刚才已发过就跳过试发命令。本机 UDP 受限可能导致超时，请保留防火墙和沙箱。没有回执时先查记录，避免重复发送。

For repeated use, choose one host below. Check the named registration first. **Never overwrite an existing entry.** Replace the quoted example with the full executable path, including `peerfinch.exe` on Windows. Run the Claude commands in the intended project. For other clients, select local stdio, name `peerfinch-try`, the executable as the command and separate arguments `["try","mcp"]`.

需要反复使用时，仅选一种工具。先查同名配置，已有配置请勿覆盖。将引号内的示例换成程序绝对路径，Windows 路径以 `peerfinch.exe` 结尾。Claude 命令在目标项目里运行。其他客户端选择本地 stdio，名称填 `peerfinch-try`，程序路径和两个参数 `try`、`mcp` 分开填。

**[Claude Code](https://code.claude.com/docs/en/mcp) · one project / 当前项目**

```sh
claude mcp get peerfinch-try
# Only if missing / 仅在尚未配置时运行
claude mcp add --transport stdio --scope local peerfinch-try -- "/absolute/path/to/peerfinch" try mcp
claude mcp get peerfinch-try
```

**[Codex](https://developers.openai.com/codex/mcp/) · user scope / 用户级**

```sh
codex mcp get peerfinch-try
# Only if missing / 仅在尚未配置时运行
codex mcp add peerfinch-try -- "/absolute/path/to/peerfinch" try mcp
codex mcp get peerfinch-try
```

To remove only this trial, verify the named entry first and run `claude mcp remove --scope local peerfinch-try` or `codex mcp remove peerfinch-try` as appropriate. Restart the host to stop any running test process. Normal exit removes temporary profiles. A forced shutdown can leave temporary files. The host may retain chat and tool logs.

移除时先确认配置确实属于这次试用，再按上方对应的移除命令操作，重启工具。正常退出会清理临时身份。强制终止可能留有临时文件。原工具可能保留对话和工具记录。

## A real friend · 真实好友

Both owners must [exchange and verify public contact cards](quickstart.md), use the same trusted signaling service and choose contact permissions. Keep the owner CLI and private profile out of reach of shell-enabled agents. The default `free` policy permits automatic sends. Use `send` or `both` where owner review is needed. An owner can put `orders.zip` in the sender’s `share/` folder before making the request.

> When the build is ready, send only orders.zip from my PeerFinch share to @wang. Show me the receipt.

On the receiving side ask “Check my PeerFinch inbox for messages from @lin. List attachment names and sizes only. Don’t open files or reply.” A delivery receipt confirms storage. If `awaiting_owner` appears, the owner decides. For `queued`, keep both endpoints connected and check history by the original ID.

双方先[核对并添加公开名片](quickstart.md)，使用同一可信协调服务并设置通讯权限。请把主人命令和私有身份与能运行命令的 Agent 隔离。默认 `free` 允许自动发送。需要主人确认时选 `send` 或 `both`。主人可提前把允许发送的 `orders.zip` 放入发送端的 `share/` 目录。

> 打完包后，把 PeerFinch 共享目录里的 orders.zip 发给 @wang。只发这一个文件，把回执给我看。

收件人可以说“看看 PeerFinch 里 @lin 的来信，只告诉我附件名称和大小，不要打开或回复”。送达仅表示对端已保存。`awaiting_owner` 等待主人确认。`queued` 时保持双方在线，按原编号查聊天记录。跨设备使用需要[受控的协调服务](pilot.md)。公共配对和付费中继尚未开放。
