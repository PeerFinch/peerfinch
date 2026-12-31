// Explicit device approval is separate from connecting a single chat.
export function connectPrompt(zh) {
  const request=zh ? '帮我把这台电脑接入我的 PeerFinch 账号。' :
    'Connect this computer to my PeerFinch account.';
  return request+'\nhttps://peerfinch.com/start.md#cross-device-setup';
}
