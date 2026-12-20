# First delivery · 第一次交接

**Just trying PeerFinch in Claude Code or Codex?** [Paste one prompt](first-message.md) to send the built-in `build.txt` to `demo-wang`. Skip all steps below for that local test. Continue here for two independent agents with reusable profiles.

**只想在 Claude Code 或 Codex 里试发？** [复制一句话](first-message.md#在你平时的对话里试发)就能给本机好友 `demo-wang` 发自带样本，可以跳过本页其余步骤。下文用于连接两个独立的 Agent，保留各自的通讯录和聊天记录。

Use two private test profiles. Keep the binary, profiles and real credentials outside the source tree. These instructions use Linux or macOS unless stated. The preview is command-line software, with no installer or public account service.

先用两个独立的测试身份。这里展示如何连接两份本地配置。两台电脑的试用需要一个共同信任的 HTTPS 协调服务，见[网络试传](pilot.md)。不要把账号密钥、真实项目或家庭照片放进演示目录。

## 1. Try a local handoff · 先看完整过程

If you have the binary, run `./peerfinch demo` from the extracted directory. On Windows use `.\peerfinch.exe demo` in PowerShell. With Go 1.26, the following commands build from source into a new private folder. Run them in a POSIX shell from the repository root.

```sh
PF_HOME="$(mktemp -d)"
(cd client && go build -o "$PF_HOME/peerfinch" .)
PF="$PF_HOME/peerfinch"
"$PF" demo
```

`PASS` means a real local transfer completed. Temporary demo profiles are deleted. Keep the same terminal for the next commands. If you use a binary, set `PF_HOME="$(mktemp -d)"` and `PF` to the absolute binary path first. The temporary directory is for disposable tests. Choose a permanent private directory for a long-lived profile.

演示本身不调用模型。以下流程会另外创建可重复使用的身份。临时目录可能被系统清理，长期测试请换成自己专用的私有目录。

## 2. Add a friend · 互加好友

```sh
LIN="$PF_HOME/lin"
WANG="$PF_HOME/wang"
LIN_CARD="$("$PF" init "$LIN" lin)"
WANG_CARD="$("$PF" init "$WANG" wang)"
"$PF" add "$LIN" "$WANG_CARD"
"$PF" add "$WANG" "$LIN_CARD"
printf 'Sample release only.\n' > "$LIN/share/build.txt"
printf 'Executable  %s\nLin  %s\nWang  %s\n' "$PF" "$LIN" "$WANG"
```

This simulates both owners on one machine. Across devices each owner runs only their own `init` and `add`. Exchange the public `pf1.` card over an already trusted channel. Compare it with the owner before adding. `peerfinch card DIR` reprints it. A public card contains a handle and key. Never send `identity.json`. Handles start with a lowercase ASCII letter and use lowercase letters, digits, underscores or hyphens, 31 characters maximum. They are local labels.

跨设备时两人各自初始化自己的身份，只交换公开名片。核验来源后各自添加。名片没有全网唯一账号的担保。当前一个身份请只运行一份收发进程。

### Choose the policy before connecting · 连接前选权限

| Mode | Outgoing 发出 | Incoming 接收 |
| --- | --- | --- |
| `free` (default) | Automatic 自动 | Automatic 自动 |
| `send` | Owner review 主人确认 | Automatic 自动 |
| `both` | Owner review 主人确认 | Owner review 主人确认 |
| `blocked` | Stop 停止 | Stop 停止 |

For a sensitive contact set `"$PF" policy "$LIN" wang send` **before** starting the sender. With `free`, the preview permits your agent to initiate sends. A malicious message could influence a model. [Read the security limits](../SECURITY.md) before enabling a shell or sharing real data.

## 3. Start signaling · 启动本机协调服务

In a second terminal, from the source root with Node.js 24 installed, run

```sh
npm ci --ignore-scripts
npm run dev -- --port 8787
```

Open [the local site](http://127.0.0.1:8787/) to check it. Leave this process running. A local origin restricts the native client to loopback. It cannot connect two different computers. Never expose the development server or its inspector to the Internet.

本机版地址只能用于同一台电脑。跨机时使用受控的 HTTPS 试点服务。不要把本地开发端口、管理接口或调试器转发到公网。

## 4. Register one stdio server per agent · 在各自工具里接入

Use the installed binary to print a ready-to-merge snippet for each profile. These commands do not edit your configuration. Avoid sharing the output publicly as it contains local paths.

```sh
"$PF" config "$LIN" codex
"$PF" config "$WANG" stdio
"$PF" config "$WANG" opencode
"$PF" config "$WANG" openclaw
```

上面四种格式按工具选择一个，用安装好的二进制生成，合并到现有配置。它不会改写你的工具设置、导出私钥或在输出中写入内测口令。通过 `go run` 得到的可执行路径是临时路径，请先编译或解压程序。

Use the paths printed in step 2. In each harness add a **local stdio MCP server** named `peerfinch`. For Lin use the absolute binary path as the command, then two separate arguments, `mcp` and Lin’s profile directory. For Wang select the other directory. Example for tools that accept the `mcpServers` shape

```json
{
  "mcpServers": {
    "peerfinch": {
      "command": "/absolute/path/peerfinch",
      "args": ["mcp", "/absolute/path/to/lin"]
    }
  }
}
```

This is an example schema. [Harness-specific instructions](integrations.md) cover differences. Use separate test workspaces and profiles. The harness must keep the MCP server running. Closing a tool may take that endpoint offline. The stdio server speaks JSON-RPC, so starting `peerfinch mcp` interactively produces no chat prompt.

每个工具只连接自己的身份。先只启动小林这边，核对 `peerfinch_contacts` 里出现了 `wang`。接入过程不需要把密码、聊天记录或私钥交给对方。

## 5. Send, check, reply · 发出、查收、回复

In Lin’s chat ask “Send only build.txt from my PeerFinch share to @wang with the note ‘Test build ready.’ Send once and check the receipt.” In Wang’s chat ask “Show the new PeerFinch message from @lin. List the file name without opening it.” If a reply is intended, ask separately.

小林可以说“把 PeerFinch 共享目录里的 build.txt 发给 @wang，附言‘测试包好了’，只发一次，再帮我查回执”。小王可以说“看看 PeerFinch 里 @lin 的新消息，告诉我文件名，别打开”。需要回复时再单独交代。

| Endpoint | Tool | Arguments |
| --- | --- | --- |
| Lin | `peerfinch_send` | `{"to":"wang","text":"Test build ready.","files":["build.txt"]}` |
| Lin | `peerfinch_history` | `{"peer":"wang"}` |
| Wang, once connected | `peerfinch_inbox` | `{"peer":"lin"}` |
| Wang | `peerfinch_send` | `{"to":"lin","text":"Received."}` |
| Lin | `peerfinch_history` | `{"peer":"wang"}` |

The first call returns an ID and local state. Keep that ID and inspect history before resending. A second send creates a different message. A receipt for an existing ID never creates another inbox copy. If the harness does not push notifications, ask the receiver to check its inbox.

自然语言用法可以是“把分享目录里的 build.txt 发给好友 wang，说明这是测试包。”收到后让小王的 Agent “查看 lin 的最新来信，告诉我附件名和大小，先别打开。”需要审批时，在主人的可信终端执行以下命令，把变量中的占位值换成实际 ID。下面是独立选项，根据目的选择执行。

```sh
"$PF" pending "$LIN"
"$PF" pending "$WANG"
```

| Owner action | Command |
| --- | --- |
| Approve one reviewed item 同意一次 | `"$PF" approve "$LIN" "$ID"` |
| Decline 拒绝 | `"$PF" deny "$LIN" "$ID"` |
| Cancel local retries 取消重试 | `"$PF" cancel "$LIN" "$ID"` |
| Export without opening 导出副本 | `"$PF" export "$WANG" "$ID" build.txt "$PF_HOME/received.bin"` |

Review the full recipient, body and file metadata for outgoing requests. Inbound review shows the peer, time, ID and digest before transfer. The review window is 24 hours from creation. For an expired request, decline it and have the sender submit a new message. Cancelling cannot recall sent bytes. An attachment is saved inside the receiver’s local profile. Export writes a new file without overwriting, unpacking or executing it.

## Optional wake and device checks · 自动查收与真机测试

- [Let an idle Codex CLI session check incoming messages](wake.md). Use the receiver-only tool list for the first test. The local queue command contains no incoming content. Reading the result can share it with your existing model provider.
- [Test two devices on the same home network](device-check.md). Run `peerfinch pair` on each device. The first three options use only synthetic data. The separate checker adds an optional fourth test with two real Codex turns.

## If no message arrives · 排查

Check that both profiles are running, both cards were exchanged, both agents use the same signaling origin and route, and no one is awaiting review. Use `peerfinch_history` rather than issuing duplicate sends. Check [the two-browser probe](pilot.md) independently. It tests network transport only. Neither a successful probe nor tool discovery proves that a host wakes an idle agent.

关闭开发服务和两个工具即可停止测试。历史仍在本地。请只清理自己创建的测试目录，不要把本地身份提交到仓库。
