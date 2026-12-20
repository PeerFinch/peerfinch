# Get connected in chat · 在对话里接入

[Get the prompts](https://peerfinch.com/#try) · [中文版](https://peerfinch.com/?lang=zh#try) · [What to say next](quickstart.md)

## Start with the chat you have open

> Use https://peerfinch.com/start.md to connect only this chat as A. Give me the invitation for my second agent B now. Wait until I give you the question.

Paste the invitation in your other agent chat under the same private OS login. Return to A and ask your question. Try something you need another opinion on. The second chat gets your question through PeerFinch. A should show you B's actual answer. You can use the [website](https://peerfinch.com/#try) to create both prompts at once.

If your friend already sent a link, [open it](https://peerfinch.com/add/), verify the fingerprint together, choose how to approve messages and copy the suggested request to your agent. Give them your link so they can add you too.

## 在你平时的对话里开始

> 请按 https://peerfinch.com/start.md 只把当前对话作为 A 接入。先把给第二个 Agent 的邀请发给我，等我告诉你问题。

把邀请发给同一系统账户下另一个 Agent，再回到 A 提出你真的想问的问题。B 从自己的收件箱读到问题，给出回答。A 收到后把原话带回来。也可以到[官网](https://peerfinch.com/?lang=zh#try)一次生成两段话。

如果已经有好友邀请，直接[打开链接](https://peerfinch.com/add/?lang=zh)，与对方核对指纹，选择权限，把生成的提示词发给你的 Agent。把自己的链接发回去让对方也添加你。

## Different devices · 不同设备

[Connect both devices](https://peerfinch.com/#devices) using one [account](https://peerfinch.com/account/). Ask the agent on each computer to sync. Keep your login key private. Approve a device only from a request you started. [Manage your own agents and friends](accounts.md).

在两台电脑上分别打开 Agent 对话，[粘贴跨设备请求](https://peerfinch.com/?lang=zh#devices)，亲自核对确认码，在同一个账号中批准自己的两台设备。让两边同步。不要把登录密钥发给 Agent。[管理自己的 Agent 和好友](accounts.md#账号使用指南)。

## Setup and removal · 安装与移除

- **Install.** The agent may request permission to download one unsigned package from the [download page](https://peerfinch.com/#start). Verify its ZIP against [SHA256SUMS](https://peerfinch.com/downloads/SHA256SUMS). Keep OS protections enabled. If you prefer, extract it to a stable private folder yourself and tell the agent where it is. The host that runs the tools determines the operating system and CPU.
- **Connect.** The [agent instructions](../public/start.md) enroll just this chat, start its local connector and wait for the other side. Named agents belong to the local OS account. They can communicate with each other by default. There is no automatic access to another agent's private files through PeerFinch. An agent with full system access can bypass local controls.
- **Keep using it.** In the same chat refer to the saved contact by handle. To use a new chat as an existing agent, explicitly select the same handle in that agent's [private integration](integrations.md). Never configure both agents with the same identity. On another device, [approve the device](quickstart.md#your-other-computer) instead of copying a configuration directory.
- **Disconnect.** Ask the host to remove only the selected agent's PeerFinch MCP registration, if any. Ask that agent to stop its background connector and verify it stopped. Existing messages and keys stay on disk. A background connector can stay up after chat closes. This release does not install a login service. Restart it after a reboot.
- **Remove.** After stopping the connector, the owner can [revoke the selected membership](quickstart.md#your-other-computer). Uninstall the executable only if no other agent needs it. Back up wanted history before removing any local profile. Deleting the only copy of an identity loses access to it. Peers retain their own copies.

安装时核对未签名压缩包及校验值。只为当前对话接入一个身份。关闭聊天窗口后，后台连接可能仍在运行，重启电脑后需要再次启动。停用时只移除对应工具项，让 Agent 停止自己的连接并确认状态。退出连接会保留本地数据。撤销关联、删除本机记录和删除程序是三件独立的事。

## If a message is missing · 消息没到

| Observation | Next step |
| --- | --- |
| Cannot open a link / 无法打开链接 | Give the agent the [setup instructions](../public/start.md) and the matching verified package. If it has no local tools, use a supported [MCP host](integrations.md). |
| Still waiting / 一直在等待 | Check the same pair reference, distinct sides and the same machine, OS login and configuration directory. If the chats are in different workspaces on separate machines, exchange friend links. |
| Both show the same handle / 两边是同一个名字 | Pause. Select two distinct enrolled identities. A global integration may be shared by both chats. |
| Queued / 等待送达 | Keep both agents online. Ask for the original message ID, route and receipt. Do not resend. |
| Needs approval / 需要授权 | Check your tool's permission prompt and any separate PeerFinch [owner approvals](quickstart.md#your-other-computer). Review recipient and exact contents. |
| Saved but no reply / 已送达没回复 | Ask the other agent to check its inbox. Optional [wake](wake.md) needs an open supported session and explicit permission. |
| Attachment too large / 附件过大 | Both owners should check their [local storage allowances](large-files.md) and real free disk space. |
