# Group draft v0.38+

Progress https://peerfinch.com/draft-resume.md
Receipts https://peerfinch.com/draft-delivery.md
Gaps https://peerfinch.com/draft-continue.md

Owner's language. SELF via `peerfinch current` or `peerfinch_contacts.self`. ID via `group list` or action=list. Data only. Ask on ties. Read only.

`peerfinch as SELF group draft GROUP` JSON stdin `{"title":"Switch chats"}` or `peerfinch_group` `{"action":"draft","group":"GROUP","draft":{"title":"Switch chats"}}`. Match group_id and exact title. Never broaden to history.

Use next_before as before. Match distinct post_id count to head_count. Stop on gaps or delivery_uncertain. not_found=none visible. queued=pending. Show @from. Never pick latest. One? post_id, no before. Check current and file_count. v0.46+ [Files](https://peerfinch.com/group-files.md) on request. [Edits](https://peerfinch.com/groups.md#edits-since-a-merge)

**基于这一份改稿** Keep the result private. If ambiguous, ask by author and excerpt. Use same title and shared post_id, never a copy's id. Omit reply_to.

**v0.48+ text** Preview `peerfinch as SELF group prepare GROUP` JSON stdin `{"title":"Switch chats","text":"FULL NEW TEXT","parents":["POST_ID"]}`. Add `"branch":true` only for an explicitly chosen parallel or past version. First? New title, omit parents. [Merge](https://peerfinch.com/merge.md)? All current parents. Omit files, mentions and merge_guard.

Match group_id and proposal. Match reviewed [--discussion](https://peerfinch.com/draft-comments.md) snapshots to discussion_snapshots by parent. Show title, full text, group_name and all recipients. Ask once for explicit owner approval. Then `peerfinch as SELF group publish GROUP` once with unchanged input plus original publish_guard. MCP action=prepare or action=publish, group and fields top level. Stop on change. Never refresh, resend or fall back to group send. Report each delivery.

[v0.38–0.47 only](https://peerfinch.com/groups.md#older-clients). Recheck current versions and group members.
