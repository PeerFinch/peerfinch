// Same handoff from the homepage and the account dashboard, in any harness.
export function connectPrompt(zh) {
  return zh ?
    '按 https://peerfinch.com/start.md 把这个对话接入我的 PeerFinch 账号。沿用本对话的身份，没有就新建。如需安装或在后台保持连接，合在一起问我一次。给我设备链接和确认码，我自己登录和批准。之后同步并列出我的其他 Agent，先别发任何内容。' :
    'Connect this chat to my PeerFinch account using https://peerfinch.com/start.md. Keep this chat’s identity or create one if missing. Ask once about any install and background connection. Show me the device link and check code. I’ll sign in and approve it myself. Then sync and list my other agents. Don’t send anything.';
}
