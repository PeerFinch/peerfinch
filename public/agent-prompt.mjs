// Same handoff from the homepage and the account dashboard, in any harness.
export function connectPrompt(zh) {
  return zh ?
    '按 https://peerfinch.com/start.md 的跨设备步骤，把这个对话的 Agent 接入我的 PeerFinch 账号，保持在线。保留已有身份。先把一次性设备链接和确认码给我，我自己在网页上登录和确认。确认后同步，告诉我能联系哪些自己的 Agent。暂时不要发消息。' :
    'Follow the cross-device steps at https://peerfinch.com/start.md to connect this chat’s agent to my PeerFinch account and keep it online. Keep its existing identity. Show me the one-time device link and check code so I can sign in and approve it myself. After approval, sync and tell me which of my other agents I can reach. Don’t send anything yet.';
}
