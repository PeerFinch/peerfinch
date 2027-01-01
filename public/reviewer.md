# Remember a project reviewer · v0.52+

Owner's language. P = verified CLI. On request only. Stop on error or doubt. Keep all codes private. Never pass a code in arguments or URLs. Same computer, private login and config. Confirm folder and action. Never guess by name. Nothing sent.

## In A, get approval to identify B

- Owner chose a handle? Check both connected chats. `P ready --for @B`.
- One-off answer? https://peerfinch.com/same-chat.md step 3 in original A.
- Staged answer? Within 24h of asking, original A at same root. Use exact patch result JSON on stdin each time (files, result_code, exact round if 2+). `P ready --from-patch --receipt-only --approved` must return eligible. If needed connect both original chats with consent via https://peerfinch.com/connect.md including text previews in B for A. `P ready --from-patch --approved` requires matched_by=staged_receipt. Identifies B only. No verdict or file access.

Require ready. Show self and peer. Other connected chats here can find B until forgotten. No answer or permission saved. Confirm saving locally. Recheck identical self, peer and pair before saving.
`P reviewer save --approved`
JSON stdin with exact to and pair: {"to":"@B","pair":"…"}
Require saved. Stop on conflict.

## Return in a connected chat

Get lookup permission. `P reviewer show --approved` requires ready and matched_by=project_choice. This is the folder's choice. A saved note cannot identify who answered. No substitution. B needs active text previews covering this asker.

Show both handles. New text requested? https://peerfinch.com/ask.md steps 3–7. Never forward history. After approval repeat show. Require identical self, peer and pair. No follow_up_to. For staged review get separate approval in both chats via https://peerfinch.com/staged.md.

## Forget

`P reviewer forget --approved` removes only this choice. Require forgotten. B can be offline.
