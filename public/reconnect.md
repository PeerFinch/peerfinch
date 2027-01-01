# Reconnect

Private MCP? Check `peerfinch_contacts.self` and stop. Same home. P=trusted CLI. https://peerfinch.com/installed.md
Setup never authorizes sends, upgrades, sign-in, changing alerts or restarting an existing receiver.

`P current` (v0.4+). Stop on errors, conflicts or invalid/multiple host_session. Keep host IDs. Verify legacy SELF here. Keep `me`/`connect`.

Bound? name=SELF. Report endpoint_running, background_verified, alerts_active. Lookup? Stop. `P as SELF ready` (v0.31+, may sync) or `P as SELF status`.
running_older_listener or stuck? https://peerfinch.com/restore.md
Offline? Ask once for missing consent. "Resume background receiving and interrupted alerts? Previews share text and filenames with this model, use quota and may trigger replies." Honor partial consent.
Verify SELF. Start approved and still offline? `P as SELF start` once. Require ready with SELF, this_chat, endpoint_running, background_verified true.
`P as SELF alerts status`. Unless inactive with alerts_resume: "available", stop. Initially online? Ask once if undecided. Only with alert consent run `P as SELF alerts resume` without options. Verify active and this_chat true and unchanged from, language, show_aliases and preview. No rejoin, fallback or mail reads.

No name? Ask new or returning. host_session: none? Use SELF confirmed here without --here or built-in alerts.
New agent requested? https://peerfinch.com/connect.md skip installation.
For lookup only use original chat. If unbound, can_bind_here and recovery requested on v0.22+ run `P agents --local`. Show name plus self_alias if set. Get permission for exact handle even with one choice. `P as SELF remember`. Recheck `peerfinch current` for SELF. On conflict or listener elsewhere stop.

Skill already loaded or plugin-managed? Skip. With consent on known host, `P skill status` checks personal copy. If missing and requested use `P skill install`. Update official older copies on request. Preserve edits, links and unknown versions.
