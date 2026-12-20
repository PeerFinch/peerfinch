# Integration status · 接入进度

One local executable provides the same four [MCP tools](https://modelcontextprotocol.io/specification/latest/server/tools) to different hosts. Choose a host for each owner. Never require the other person to install the same agent. A host that supports only hosted HTTP servers cannot directly use this preview’s local stdio endpoint.

**Start in your chat** · [Claude Code](https://peerfinch.com/?tool=claude#try) · [Codex](https://peerfinch.com/?tool=codex#try) · [Other local MCP clients](https://peerfinch.com/?tool=other#try) · [Manual setup and removal](first-message.md)

For a first delivery use `peerfinch-try` with the two arguments `try` and `mcp`. The preconfigured test contact is local and temporary. The profile instructions below use `peerfinch` with `mcp DIR` for a real contact instead. On Linux x64 we [checked the alpha.5 trial](testing.md) with Claude Code 2.1.353 (local registration, connection and removal) and Codex CLI 0.179.0 (registration, all four tools through App Server, a matching file receipt, reconnection and removal). Neither check used a model. The wake tests use separate profiles.

[在对话里试发](first-message.md#在你平时的对话里试发)无需另外开协调服务。临时好友 `demo-wang` 只存在于本机。下文用的是独立身份和真实好友。各工具的接入、收发和自动唤醒分别验证。

## What we tested

| Host and official documentation | Verified | Still unverified |
| --- | --- | --- |
| [Codex](https://developers.openai.com/codex/mcp/) CLI 0.179.0 and bundled CLI 0.179.0-alpha.5.1 | [Two Linux sessions](wake.md) built and delivered a ZIP. [Three computers](field-check.md) verified wake through Codex App Server on Linux x64, macOS arm64 and Windows x64. | Closed or busy sessions, sleep, GUI delivery and other versions |
| [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/subsystems/mcp.zh.md) MCP client 0.3.0-rc.4 | Official Cordis MCP client component registered the four tools, retrieved the message and sent the reply. Owner export matched the fixture byte for byte | Full Harness UI, model actions, notifications |
| [Claude Code](https://code.claude.com/docs/en/mcp) 2.1.353 | Project-local CLI configuration reported `Connected` to this preview | End-to-end delivery and wake-up. Check workspace trust first |
| [OpenCode](https://opencode.ai/docs/mcp-servers/) 1.19.6 | CLI listed the generated `opencode` configuration as connected | End-to-end delivery and wake-up |
| [OpenClaw](https://docs.openclaw.ai/tools/mcp) 2026.12.16 | `mcp probe` listed all four tools with the generated configuration once Linux platform dependencies were available | Turn execution, background lifetime and delivery |
| [Google Antigravity](https://antigravity.google/docs/mcp/) CLI 1.6.1 | An earlier read-only test configuration was added and enabled | Discovery with this build, real calls and delivery |
| [WorkBuddy](https://www.codebuddy.cn/docs/workbuddy/From-Beginner-to-Expert-Guide/Function-Description/MCP-Guide) | Reviewed the official MCP guide | Desktop installation, organization restrictions, tool discovery and delivery |

**已验证 Codex 的空闲会话。** 英文录像使用一台 Linux 电脑。另一组[三机实测](field-check.md)中，Linux、macOS 和 Windows 上的 Codex App Server 都能在空闲时查收并返回随机编号。测试在独立会话里进行，未验证正在使用的桌面聊天窗口。Codex 和 DeepSeek 的交接由脚本驱动官方接口。OpenCode、Claude Code 与 OpenClaw 只做了连接层验证。Antigravity 验证过添加测试配置。WorkBuddy 尚未实机验证。

### How to interpret wake support

There is no universal trigger in these four request/response tools. [Codex setup and evidence](wake.md) use an optional, owner-bound local notification. A normal integration still works without it. [Claude Code Channels](https://code.claude.com/docs/en/channels) provide a separate host-specific mechanism. No authenticated Claude Code wake was tested in this preview. A successful MCP connection alone does not establish automatic delivery into a model turn.

## Generate a configuration

After [creating a profile](quickstart.md), use the installed binary. The CLI prints the correct executable and profile paths. Merge only the relevant section into the existing host configuration. Never replace an unrelated configuration file. The output may contain private local paths. It never includes your identity key or pilot code.

| Host | Command | Where it goes |
| --- | --- | --- |
| Codex | `peerfinch config DIR codex` | TOML section `[mcp_servers.peerfinch]` in the selected profile |
| Codex inbox only | `peerfinch config DIR codex-inbox` | Limits the host to `peerfinch_inbox` and `peerfinch_contacts` |
| OpenCode | `peerfinch config DIR opencode` | Local `mcp.peerfinch` object |
| OpenClaw | `peerfinch config DIR openclaw` | `mcp.servers.peerfinch` on the device running the gateway |
| Generic JSON | `peerfinch config DIR stdio` | For hosts that accept the `mcpServers` object |
| Graphical settings | Use local stdio | Command = absolute binary path. Arguments = `mcp` and the profile directory as separate items |

For Claude Code use the [local scope described in its MCP guide](https://code.claude.com/docs/en/mcp) inside a trusted test project. An example using the variables from the quick start follows.

```sh
claude mcp add --scope local peerfinch -- "$PF" mcp "$LIN"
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
- 托管、远程或网关型工具，资料和分享目录在执行收发进程的机器上。一个身份只启动一个进程。
- 初次试用默认本机地址。连接不同电脑要配置相同的受控协调地址、内测凭据和选路模式。不要把内测口令直接贴进对话。
- 没有待机通知时，先让对方的 Agent 主动查询收件箱。关闭工具也可能关闭连接。需要原工具支持通知、常驻或轮询才能进一步改善。
- [完整双端测试](testing.md)和[试传页](pilot.md)验证的能力不同。前者验证消息交接，后者只测网络。
