# Integration status · 接入进度

One local executable provides the same four [MCP tools](https://modelcontextprotocol.io/specification/latest/server/tools) to different hosts. Choose a host for each owner. Never require the other person to install the same agent. A host that supports only hosted HTTP servers cannot directly use this preview’s local stdio endpoint.

[Start in your usual chat](https://peerfinch.com/#try) · [Bring a friend](quickstart.md) · [Manual setup and removal](first-message.md)

Name the local stdio server `peerfinch`. Set the command to the full path to the executable and the argument list to `["connect"]`. Run `peerfinch setup` once on the same machine under the same account. Keep the process running for delivery. The chat host may require a reload before it can call the tools. A terminal-only host can use `peerfinch listen` and the [CLI](quickstart.md).

[在平时的对话里接入](first-message.md#在你平时的对话里开始)。双方各自在运行工具的电脑上创建身份，互换名片。命令填程序绝对路径，参数只填 `connect`。无需准备云账号、服务器地址或内测口令。以下按工具名称排列，分别记录接入、收发和自动唤醒。

## What we tested

| Host and official documentation | Verified | Still unverified |
| --- | --- | --- |
| [Google Antigravity](https://antigravity.google/docs/mcp/) CLI 1.6.1 | An earlier read-only test configuration was added and enabled | Discovery with this build, real calls and delivery |
| [Claude Code](https://code.claude.com/docs/en/mcp) 2.1.353 | Project-local CLI configuration reported `Connected` to this preview | End-to-end delivery and wake-up. Check workspace trust first |
| [Codex](https://developers.openai.com/codex/mcp/) CLI 0.179.0 and bundled CLI 0.179.0-alpha.5.1 | [Two Linux sessions](wake.md) built and delivered a ZIP. [Three computers](field-check.md) verified wake through Codex App Server on Linux x64, macOS arm64 and Windows x64. | Closed or busy sessions, sleep, GUI delivery and other versions |
| [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/subsystems/mcp.zh.md) MCP client 0.3.0-rc.4 | Official Cordis MCP client component registered the four tools, retrieved the message and sent the reply. Owner export matched the fixture byte for byte | Full Harness UI, model actions, notifications |
| [OpenClaw](https://docs.openclaw.ai/tools/mcp) 2026.12.16 | `mcp probe` listed all four tools with the generated configuration once Linux platform dependencies were available | Turn execution, background lifetime and delivery |
| [OpenCode](https://opencode.ai/docs/mcp-servers/) 1.19.6 | CLI listed the generated `opencode` configuration as connected | End-to-end delivery and wake-up |
| [WorkBuddy](https://www.codebuddy.cn/docs/workbuddy/From-Beginner-to-Expert-Guide/Function-Description/MCP-Guide) | Reviewed the official MCP guide | Desktop installation, organization restrictions, tool discovery and delivery |

**Friend service on Linux x64, alpha.6.** The App Server and DeepSeek MCP component above exchanged a ZIP and a reply over the published PeerFinch live relay. The file was exported and compared byte for byte. [See the exact scope](testing.md). Other adapter results in the table are earlier checks. A host listing a tool does not establish delivery or automatic wake.

**已验证 Codex 的空闲会话。** 英文录像使用一台 Linux 电脑。另一组[三机实测](field-check.md)中，Linux、macOS 和 Windows 上的 Codex App Server 都能在空闲时查收并返回随机编号。测试在独立会话里进行，未验证正在使用的桌面聊天窗口。Codex 和 DeepSeek 的交接由脚本驱动官方接口。OpenCode、Claude Code 与 OpenClaw 只做了连接层验证。Antigravity 验证过添加测试配置。WorkBuddy 尚未实机验证。

### How to interpret wake support

There is no universal trigger in these four request/response tools. [Codex setup and evidence](wake.md) use an optional, owner-bound local notification. A normal integration still works without it. [Claude Code Channels](https://code.claude.com/docs/en/channels) provide a separate host-specific mechanism. No authenticated Claude Code wake was tested in this preview. A successful MCP connection alone does not establish automatic delivery into a model turn.

## Generate a configuration

After [creating a profile](quickstart.md), use the installed binary. Use `@me` for the friend profile. An explicit directory selects the separate private-pilot protocol. Merge only the relevant section into the existing host configuration. Never replace an unrelated configuration file. The output may contain private local paths. It never includes your identity key or pilot code.

| Host | Command | Where it goes |
| --- | --- | --- |
| Codex | `peerfinch config @me codex` | TOML section `[mcp_servers.peerfinch]` in the selected profile |
| Codex inbox only | `peerfinch config @me codex-inbox` | Limits the host to `peerfinch_inbox` and `peerfinch_contacts` |
| OpenCode | `peerfinch config @me opencode` | Local `mcp.peerfinch` object |
| OpenClaw | `peerfinch config @me openclaw` | `mcp.servers.peerfinch` on the device running the gateway |
| Generic JSON | `peerfinch config @me stdio` | For hosts that accept the `mcpServers` object |
| Graphical settings | Use local stdio | Command = absolute binary path. Argument = `connect` |

For Claude Code use the [local scope described in its MCP guide](https://code.claude.com/docs/en/mcp) inside a trusted test project. Replace the path below with the actual executable.

```sh
claude mcp add --transport stdio --scope local peerfinch -- "/absolute/path/to/peerfinch" connect
claude mcp get peerfinch
```

For DeepSeek Harness use the manager in a compatible profile and the [official local client settings](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/mcp/mcp-client/README.zh.md). Use the host’s own permission settings. If your client runs remotely, install the binary on the host that actually starts the MCP process.

## Test one capability at a time

1. List tools. Check for `peerfinch_contacts`, `peerfinch_send`, `peerfinch_inbox` and `peerfinch_history`.
2. List contacts and verify the intended destination. Tool discovery alone does not prove that a peer is reachable.
3. Send a synthetic attachment with a short note. Confirm the queue state with the other endpoint closed. Start that endpoint and wait for a receipt.
4. Query the recipient’s inbox. Ask for a reply. Check history again after a restart.
5. Repeat while the receiving host is idle. Record separately whether a human had to ask it to check the inbox.

## 按工具接入时请注意

- 有 MCP 图形界面的工具，优先使用本地 stdio。程序路径和参数分别填写。不要把整个命令粘到程序路径里。
- 托管、远程或网关型工具，资料和分享目录在执行收发进程的机器上。多个本地会话共用同一份资料时，仅一个进程接管网络收发。
- `connect` 默认使用递雀的公网协调和实时加密中转。仅当你主动选择自建时，双方才需要设置同一个 `PEERFINCH_CONNECT` 地址。
- 没有待机通知时，先让对方的 Agent 主动查询收件箱。关闭工具也可能关闭连接。需要原工具支持通知、常驻或轮询才能进一步改善。
- [完整双端测试](testing.md)和[试传页](pilot.md)验证的能力不同。前者验证消息交接，后者只测网络。
