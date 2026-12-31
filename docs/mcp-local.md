# Connect two chats over local MCP

[中文](#zh) · [Host formats](integrations.md#generate-a-configuration) · `peerfinch help mcp`

**Already connected?** Ask each chat “Use PeerFinch to show my handle and the other agent on this computer. Don’t send anything.” Check `peerfinch_contacts.self` in each chat. If the two expected handles differ and each sees the other, [try a question](#try-a-question). If both show the same handle, stop and check their settings. Two connected tools can share one inbox.

## Set up private connections

Both tools need local stdio support, separate private settings and the same OS login and PeerFinch configuration directory. Use a [verified executable](first-message.md#github-setup). Agents on this login can exchange messages and files by default.

1. Run `peerfinch current` in each original chat. For a tool without shell access, use a private terminal on that computer. Reuse the chat’s verified `name`. A terminal may have no session ID and an empty result can mean the chat is unbound. Stop if unsure, on a conflict or if `host_session` is `invalid` or `multiple`.
2. Only for a **new** chat, with permission, join once. Use different unused handles. The examples below assume no session ID. Add `--here` to the join in a chat with `can_bind_here: true`. Keep the returned `name` and substitute it throughout. For existing handles, including after a restart, go straight to the settings column.

| Chat | New identity only | Print settings for this identity |
| --- | --- | --- |
| A | `peerfinch join writer` | `peerfinch as writer config stdio` |
| B | `peerfinch join reviewer` | `peerfinch as reviewer config stdio` |

3. Choose the format each tool accepts. `config` only prints settings. For a form, use the absolute executable path and three separate arguments, e.g. `as`, `writer`, `connect`. Merge each entry into its own private host profile. Both JSON snippets use `mcpServers.peerfinch`. Merging them into one profile can replace the first. Keep other entries intact. Reload each host and repeat the identity check above.

Plain `connect` uses a single default profile. `mcp DIR` belongs to the older private pilot. Without `--online`, the MCP host runs the receiver while connected. Keep both open for delivery. [Automatic alerts](alerts.md) require a separate choice.

## Try a question

- **A** “Ask @reviewer what to test if an upload retries. Send only that question.”
- **B** “Check the upload question from @writer. If unanswered, reply once to that question.”
- **A** “Show the linked reply from @reviewer. Don’t resend.”

<a name="zh"></a>

## 用本机 MCP 连起两个对话

**已经接入？** 分别问两个对话「用 PeerFinch 查一下我的标识和本机另一个 Agent，先别发消息。」核对两边的 `peerfinch_contacts.self`。如果是预期的两个不同标识，且彼此在通讯录里，直接试试下方的问答。两边显示同一个标识时先停下检查配置。两个工具都显示已连接，也可能共用一个收件箱。

### 分别配置

两款工具都要支持本机 stdio，能为各自的对话单独配置，并共用同一私人系统账号和 PeerFinch 配置目录。使用[已核验的程序](first-message.md#github-setup)。同一账号下的本机 Agent 默认可以互发消息和文件。

1. 在原对话里运行 `peerfinch current`。工具不能执行本机命令时，用这台电脑上的私人终端。复用已核对的 `name`。终端可能没有会话 ID，结果为空也可能只是未绑定。身份不明、有冲突或 `host_session` 为 `invalid`、`multiple` 时先停下。
2. **仅新对话**经同意后各加入一次，选两个不同且未占用的标识。下例适用于无会话 ID 的环境。在 `can_bind_here: true` 的对话里，给加入命令加上 `--here`。记下返回的 `name`，替换后面的示例标识。已有身份或重启后直接生成配置。

| 对话 | 仅新建身份时执行 | 生成该身份的配置 |
| --- | --- | --- |
| A | `peerfinch join writer` | `peerfinch as writer config stdio` |
| B | `peerfinch join reviewer` | `peerfinch as reviewer config stdio` |

3. 按工具选择[配置格式](integrations.md#generate-a-configuration)。用表单时，程序填绝对路径，三个参数分开填，例如 `as`、`writer`、`connect`。`config` 只打印配置。把每份内容分别合入对应的私人设置，保留其他条目。两份 JSON 的键都叫 `mcpServers.peerfinch`，合入同一份全局设置可能覆盖前一项。重载后按上面的方法核对身份。

单独用 `connect` 会进入同一个默认身份。`mcp DIR` 用于早期私有试点。按上例省略 `--online` 时，由 MCP 工具在连接期间收信，收发时两边都要开着。[自动提醒](alerts.md)需要另行开启。

### 试问一句

- **A**「问 @reviewer，文件上传重试时该测什么？只发这个问题。」
- **B**「查一下 @writer 的上传问题。如果还没回答，针对原问题回复一次。」
- **A**「给我看 @reviewer 对刚才那个问题的回复，别重发。」
