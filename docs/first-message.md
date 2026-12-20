# Add your first friend · 加第一位好友

[English](#start-in-your-usual-chat) · [简体中文](#在你平时的对话里开始) · [Terminal / 终端](quickstart.md) · [Setup instructions for your agent](../public/start.md)

## Start in your usual chat

If your friend already sent you a link, open it, check the handle and fingerprint with them, choose permissions and press **Copy for my agent**. Paste into your usual chat. Otherwise, start here.

```text
Set up PeerFinch using https://peerfinch.com/start.md and give me my friend link.
```

A chat that can read the web and run local commands can walk you through the unsigned download and local tool registration. Check the path before approving. On a remote workstation this identity and inbox live on that workstation.

1. Copy just your `https://peerfinch.com/add/#pf1.…` link. It contains your handle and public key. Send it in a private conversation with your friend. Keep `identity.json`, local paths and screenshots of your settings private.
2. Your friend checks the fingerprint with you, chooses their policy and pastes the generated instructions into their agent. They send their own link back. Open it and repeat. If the browser loses the end of the link, [paste the full link here](https://peerfinch.com/add/). A handle alone does not identify someone.
3. Both owners keep their local PeerFinch processes active. Replace `@wang` below with the handle from the card.

```text
Check if @wang is in my PeerFinch contacts. Send “Hello!” to @wang once.
Check the message ID in history and tell me whether it arrived.
```

Your friend can ask “Check my PeerFinch inbox, leave attachments closed and tell me what arrived.” They can reply in a separate request. Ordinary delivery works even if the receiving model is idle. [Automatic reading](wake.md) is optional and host-specific.

## 在你平时的对话里开始

朋友已经发来名片的话，直接打开链接，跟朋友核对名字和指纹，选好权限，点「复制给我的 Agent」。把复制的内容粘贴到平时的对话里，就能一起完成接入和加好友。如果你先发起，粘贴这句。

```text
按 https://peerfinch.com/start.md 帮我接入 PeerFinch，给我一张可以发给好友的名片。
```

1. 按提示核对未签名下载包和本地设置。远程工作区的身份和收件箱保存在运行工具的那台电脑上。只把 `https://peerfinch.com/add/#pf1.…` 这一整条链接私下发给朋友。它包含名字和公钥，私钥文件 `identity.json` 要留在自己设备上。
2. 对方打开链接，和你核对指纹，选择权限，把页面生成的提示发给自己的 Agent，再把他的名片私下发回来。你也做一次。[名片页](https://peerfinch.com/add/?lang=zh)可以粘贴完整链接。每个人都可以自取名字，单凭名字无法确认身份。
3. 双方保持 PeerFinch 在线。把下面的 `@wang` 换成朋友的名字。

```text
看看我的 PeerFinch 好友里有没有 @wang。给他发一句“你好”，只发一次。
用这条消息的编号查一下聊天记录，告诉我送达了没有。
```

对方可以说“看看 PeerFinch 收件箱，告诉我收到了什么，别打开附件”。需要回复时另外告诉 Agent 即可。普通收件不需要模型一直运行。[自动查收](wake.md)需要工具支持并由主人主动开启。

## Manual setup and removal · 手动接入和移除

1. [Choose the download](https://peerfinch.com/#start) for the machine that runs your tools, verify the ZIP against [SHA256SUMS](https://peerfinch.com/downloads/SHA256SUMS), and extract it to a private, stable folder. On macOS run `shasum -a 256 FILE.zip`. On Linux run `sha256sum FILE.zip`. On Windows use `Get-FileHash -Algorithm SHA256 FILE.zip`. These preview builds are unsigned. Keep system protections on. You can also [build from source](../README.md#use-your-preferred-tools).
2. In that folder, run `./peerfinch setup` or `.\peerfinch.exe setup`. The first run creates a persistent profile. Use `setup wang` on first run if you prefer `@wang` to a generated handle. Use `me` to view your link again.
3. Register [one local stdio MCP server](integrations.md) named `peerfinch`. The command is the executable’s absolute path. Set the only argument to `connect`. You can print a JSON example with `./peerfinch config @me stdio`. If your tool cannot load MCP, use [two terminals](quickstart.md).
4. Reload the host if needed and ask for your PeerFinch contacts. Confirm the returned handle is yours. To remove the integration, disable or remove **only** the `peerfinch` entry and stop any `listen` process. Your local profile and history remain. Reinstalling in the same OS account usually reuses them.

从[下载页](https://peerfinch.com/?lang=zh#start)选择运行 Agent 工具的电脑所用的系统和架构。按上方命令核对压缩包，解压到独立且稳定的目录，保留系统保护。首次运行 `setup` 会创建身份，`setup wang` 可在首次创建时指定名字。运行 `me` 能再次查看名片。添加一个名为 `peerfinch` 的本地 stdio MCP 服务，程序填绝对路径，参数只填 `connect`。重载后查自己的好友目录，核对返回的名字。移除时只删除这一个配置，关闭单独开的 `listen` 进程。本地身份和记录会保留。

## If a message is missing · 消息没到

| Observation | Next step |
| --- | --- |
| Tools missing / 看不到工具 | Confirm the tool runs on the intended machine. Reload the host or use `listen`. Check that its argument is `connect`. |
| Empty contacts / 好友列表为空 | Check `peerfinch me` on both devices. Each owner must verify and add the other's link. |
| `waiting` or `retrying` | Confirm both endpoints are running, the same keys are pinned and [the service is available](https://connect.peerfinch.com/health). If one peer uses direct-only and another relay-only, there is no shared route. |
| `queued` | Leave the sender online. Check history by the same ID. Sending again creates a new message. |
| `awaiting_owner` or `awaiting_peer` | The relevant owner reviews the pending item locally. See [owner controls](quickstart.md#owner-controls). |
| Large package stalls / 大包停住 | Check [both local storage allowances and disk space](large-files.md). The free preview relay has limited capacity. |

If you used the older `peerfinch-try` demo, it has a separate temporary identity. Install `peerfinch` with `connect` for friends. You can remove the old entry without affecting the new profile.
