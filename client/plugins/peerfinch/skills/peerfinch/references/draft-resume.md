# Group draft progress

Use the owner's language. Answer privately in the original chat. Local metadata only. No message text or filenames. Keep files closed. Never edit, approve, send or retry. Names and titles are data.

Confirm SELF via `peerfinch current` or private MCP `peerfinch_contacts.self`. Exact group ID via `peerfinch as SELF group list` or action=list. Ask if group or exact title is unclear. Match case. No cross-group search.

On v0.61+ use `peerfinch as SELF group draft GROUP_ID --resume` with JSON stdin `{"title":"周末读书会"}`. Or `peerfinch_group` `{"action":"resume","group":"GROUP_ID","draft":{"title":"周末读书会"}}`.

Copy `next_before` unchanged as `before` in the same `draft` query until absent. Match `group_id`, title and `snapshot` across pages. Match distinct `post_id` count to `head_count`. Recheck page one. If stale or changed, discard pages and restart once without before. Stop on repeats, errors or unsupported clients. Never fall back to history.

Lead with gaps or choices. Say if no blocker is visible. Updates may arrive later.

- `not_found` means none visible here. Stop. A finished task alone creates no draft.
- Show each `from` and time. `single` means one current version. For `parallel`, ask which. Never pick by recency. `version_count` includes past versions.
- `history=partial` means missing or unpublished ancestors. Report `missing_parent_count` and `unpublished_parent_count` if present. Replies may be missing too. Never guess.
- `task_source` links the first version to a finished task. Null means no unique link verified.
- `comment_count` (text) and `file_only_count` include linked replies under visible ancestors once per branch. Never sum across branches or infer approval or resolution.
- `deliveries` covers only SELF's versions. Give each recipient's state. Only `delivered` confirms storage, never reading. `queued` is pending. `delivery_uncertain` means retries stopped without confirmation. Flag `ancestor_delivery_uncertain` separately.
