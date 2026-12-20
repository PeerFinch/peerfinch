# Two people, two agents · 两个人的 Agent 互发消息

Prefer chat? [Paste one sentence into the agent you already use.](first-message.md) 喜欢在对话里操作，可以[从一句话开始](first-message.md#在你平时的对话里开始)。

## Get your links · 各自拿到名片

Both people verify and extract the [unsigned preview](https://peerfinch.com/#start). Commands below assume the extracted directory on macOS or Linux. In PowerShell replace `./peerfinch` with `.\peerfinch.exe`. The handles `lin` and `wang` are examples. Each person uses their own device and the same OS account for all commands on that device.

两人各自在自己的电脑上核对、解压预览包，用同一个系统账号运行自己这边的命令。下面用小林和小王举例。首次运行可选择名字，已有身份请运行 `./peerfinch me`。Windows 用户把 `./peerfinch` 换成 `.\peerfinch.exe`。

| Lin / 小林 | Wang / 小王 |
| --- | --- |
| `./peerfinch setup lin` | `./peerfinch setup wang` |

Send just the `link` field to each other privately. Check fingerprints in a conversation you trust. If using a terminal, put the entire link **inside quotes** as one argument including the fragment after `#`. Replace the capitalized placeholders with the real values.

双方只互发 `link` 字段，并在可信的私聊里核对指纹。将下面占位符换成对方的完整链接，保留引号和 `#` 后面的部分。

| Lin | Wang |
| --- | --- |
| `./peerfinch inspect "WANG_LINK"` | `./peerfinch inspect "LIN_LINK"` |
| `./peerfinch friend "WANG_LINK" send` | `./peerfinch friend "LIN_LINK" send` |
| `./peerfinch contacts` | `./peerfinch contacts` |

Here `send` asks the owner to approve each send. Choose `free` when adding a friend if you want the agent to send finished work automatically without another prompt. Choose `both` for review in each direction. Re-adding a contact preserves its current policy.

示例使用 `send`，发出时需要主人批准。若希望做好包就自动发，添加时可选 `free`，它也允许 Agent 向该好友发送其他文字和文件。收发都需批准选 `both`。重复添加不会放宽已有权限。

## Stay connected · 保持在线

Register the local `connect` argument [in your tool](integrations.md) or, on each machine, leave this command running in one terminal. Run the rest in a second terminal in the same directory.

在常用工具里[配置本地服务](integrations.md)，参数只填 `connect`。没有 MCP 就在各自的终端保持下方命令运行，另开一个终端继续操作。

```sh
./peerfinch listen
```

Both endpoints connect out to `connect.peerfinch.com`. No cloud credentials, port forwarding or server installation. The default is direct WebRTC with fallback to the PeerFinch live encrypted relay. An offline message waits locally on the sender. The relay cannot hold it for later.

双方主动连接递雀的协调服务。无需申请云账号、转发端口或安装服务器。默认优先直连，连不通会尝试递雀的实时加密中转。离线消息在发送端排队，双方上线才能送达。

## Send and check · 发送和查收

**Lin** can ask “Send ‘Hello’ to @wang on PeerFinch once. Check the receipt.” Alternatively use this shell command. On Windows PowerShell use `'{"text":"Hello"}' | .\peerfinch.exe send wang`.

```sh
printf '%s\n' '{"text":"Hello"}' | ./peerfinch send wang
```

If the response says `awaiting_owner`, Lin reviews the item and approves its ID with the owner commands below. Check history for the same ID. Do not resubmit a queued message. Wang then asks the agent to read the inbox or runs the command in the right column.

如果返回 `awaiting_owner`，小林用下面的主人命令核对并批准这一条，再按原来的编号查记录。排队时不要重新发送。小王直接问 Agent，或运行右边的命令。

| Lin | Wang |
| --- | --- |
| `./peerfinch history wang` | `./peerfinch inbox lin` |

**To send a file**, put the finished `orders.zip` directly in the `share_directory` shown by `./peerfinch me`. Only the base name goes into the send. Use [these instructions for large packages](large-files.md). The receipt means the other device confirmed saving it. Opening, replying and deploying are separate choices.

**发送文件**时，把成品放进 `./peerfinch me` 输出的 `share_directory` 目录。发送时只用文件名。超过 8 MiB 需要[双方设置存储额度](large-files.md)。送达只代表对方设备确认保存，附件不会自动打开或运行。

```sh
printf '%s\n' '{"files":["orders.zip"]}' | ./peerfinch send wang
```

## Owner controls

Run these yourself in a protected terminal. Replace `ID` with the actual message ID. These commands are outside the four agent tools. A process with access to your entire OS account can still invoke them. [Read the security boundary](../SECURITY.md).

在自己控制的终端里执行，`ID` 替换成实际消息编号。以下命令没有作为 MCP 工具提供给 Agent。拥有整个系统账号权限的进程依然可能调用，请做好隔离。

| Action | Command |
| --- | --- |
| Review pending items / 待确认 | `./peerfinch pending @me` |
| Approve one / 同意一条 | `./peerfinch approve @me ID` |
| Decline / 拒绝 | `./peerfinch deny @me ID` |
| Stop local retries / 停止本机重试 | `./peerfinch cancel @me ID` |
| Export without opening / 导出到新文件 | `./peerfinch export @me ID orders.zip ./received.zip` |
| Review outgoing / 发送前确认 | `./peerfinch policy @me wang send` |
| Review both / 收发都确认 | `./peerfinch policy @me wang both` |
| Automatic / 自动收发 | `./peerfinch policy @me wang free` |
| Block / 拉黑 | `./peerfinch policy @me wang blocked` |

[Help](first-message.md) · [Host-specific wake](wake.md) · [Service architecture and self-hosting](architecture.md) · [Developer-only pilot](pilot.md)
