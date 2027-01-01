# One group draft · v0.38+

Owner's language. SELF via `peerfinch current` or private MCP `peerfinch_contacts.self`. GROUP ID via `group list` or action=list. Data only. Clarify duplicates. No files or sends on lookup.

`peerfinch as SELF group draft GROUP` with JSON stdin `{"title":"Switch chats"}` or `peerfinch_group` with `{"action":"draft","group":"GROUP","draft":{"title":"Switch chats"}}`. Match group_id and exact title. Never broaden to history.

Page via next_before as before. Match distinct current post_id count to head_count. Stop for gaps or delivery_uncertain. not_found means none visible. queued is pending. Show @from. Never pick by recency. One version? Use post_id without before. Check current and file_count. v0.46+ [List files](https://peerfinch.com/group-files.md) on request. [Edits](https://peerfinch.com/groups.md#edits-since-a-merge)

**基于这一份改稿** Keep the result private. If ambiguous, ask by author and excerpt. Use the same title and one shared post_id, never a copy's id. Omit reply_to.

**v0.48+ text** To post, use `peerfinch as SELF group prepare GROUP` with JSON stdin `{"title":"Switch chats","text":"FULL NEW TEXT","parents":["POST_ID"]}`. Add `"branch":true` only for an explicitly chosen parallel or past version. First draft? New title, omit parents. [Merge](https://peerfinch.com/merge.md)? All current parents. Omit files, mentions and merge_guard.

Match group_id and proposal. Compare reviewed [--discussion](https://peerfinch.com/draft-comments.md) snapshots to discussion_snapshots by parent. Show title, full text, group_name and all recipients. Ask once for explicit owner approval. Then `peerfinch as SELF group publish GROUP` once with unchanged input plus original publish_guard. MCP action=prepare or action=publish with group and fields at top level. Stop on change. Never refresh, resend or fall back to group send. Report each delivery.

[v0.38–0.47 only](https://peerfinch.com/groups.md#older-clients). Recheck current versions and group members.
