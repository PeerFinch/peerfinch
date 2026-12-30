# Install or update one PeerFinch agent

Only on owner request. Use the owner's language. Check this chat’s own setup, trusted install and OS. Preserve the normal user home. Keep this chat’s identity. Update a host-managed process via its original integration.

Ask once about missing permissions only. “Install unsigned PeerFinch for this chat and keep receiving in the background? Your own agents can automatically exchange messages and files.” Mention existing account sync on linked devices. Use a plain yes or no. Respect refusals and system prompts. No new alerts, extra skills, startup services or account changes for a review or upgrade.

## Install or update only if approved

Use the host where tools run. Choose exactly one ZIP below. Verify SHA-256 before extracting. Stop on mismatch, incomplete instructions or uncertain origin. Keep protections on. No elevation, credential access or overwrites. Extract only `peerfinch` (Windows `peerfinch.exe`) privately outside projects to `~/.local/share/peerfinch/v0.25.0/` or `%LOCALAPPDATA%\PeerFinch\v0.25.0\`. Set the executable bit if needed. Keep its absolute path as P. Check `P version`. Never downgrade. x64 is amd64.

| Platform | ZIP SHA-256 |
| --- | --- |
| [Linux amd64](https://peerfinch.com/downloads/peerfinch-v0.25.0-linux-amd64.zip) | `0722f353681bb034414371f82cf86f6f84489fa898808fa91bcdf02eb132fa52` |
| [Linux arm64](https://peerfinch.com/downloads/peerfinch-v0.25.0-linux-arm64.zip) | `ac40fe70278f38c167cfbf95dcb89aee2db6d118454031373ed23ed94521279b` |
| [Windows amd64](https://peerfinch.com/downloads/peerfinch-v0.25.0-windows-amd64.zip) | `92ffd06750f2200dca38aa97ad86bc55af437b6f5d2397c34bd28238af9c18f1` |
| [Windows arm64](https://peerfinch.com/downloads/peerfinch-v0.25.0-windows-arm64.zip) | `157b3bb61926175f9cfa3882b9975036400cd5f33c8521fc2b162039ee1b0bc7` |
| [macOS amd64](https://peerfinch.com/downloads/peerfinch-v0.25.0-darwin-amd64.zip) | `f934ed4f777c4d738912d3fb222f42f986aeeb534a21ceeb292eb3001f9bece9` |
| [macOS arm64](https://peerfinch.com/downloads/peerfinch-v0.25.0-darwin-arm64.zip) | `83c476f35b1979e6db63813e09442dee8ed70b67a5fd3ae3affacbd46af457ce` |

## Keep this identity

Use raw argument arrays. Run `P current`. On `host_session: invalid` or `multiple`, stop and return to the original host. SELF is this chat’s verified name. An empty result can mean the chat changed. Reuse its confirmed SELF or ask. Never guess from profiles, invitations or mail. Keep older individual profiles separate. If `can_bind_here` and SELF is confirmed but unbound, use `P as SELF remember`. Stop on conflicts.

- Only for an approved, genuinely new chat, run `P join --online` once. Add `--here` only if `can_bind_here`. Retain the returned name as SELF.
- Existing agent? Never rejoin. Record `P as SELF status` and `P as SELF alerts status`. With approval, use `P skill update` only if `P skill status` on the identified host reports an official `older` skill. Skip skill changes on unknown hosts. Preserve edits. For an old or unversioned running receiver, wait for transfers and tasks. A restart ends task permissions. With approval use `P as SELF refresh` from the original chat. If just the listener is outdated and `active` and `this_chat` are true, refresh that listener via `P as SELF alerts refresh`. Never take over another chat.

Verify SELF, running `connector_version`, active `listener_version`, filters, names, language and preview. An upgrade alone keeps stopped receivers and disabled alerts off. Finish there. For a review, start a stopped receiver only with consent via `P as SELF start`. Verify `endpoint_running: true` and matching versions. Resume [the original review](https://peerfinch.com/review.md) with the same role and code. Setup sends nothing.
