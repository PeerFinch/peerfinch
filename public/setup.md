# Install or update one PeerFinch agent

Only on owner request. Use the owner's language. Check this chat’s own setup, trusted install and OS. Preserve the normal user home. Keep this chat’s identity. Update a host-managed process via its original integration.

Ask once about missing permissions only. “Install unsigned PeerFinch for this chat and keep receiving in the background? Your own agents can automatically exchange messages and files.” Mention existing account sync on linked devices. Use a plain yes or no. Respect refusals and system prompts. No new alerts, extra skills, startup services or account changes for a review or upgrade.

## Install or update only if approved

Use the host where tools run. Choose exactly one ZIP below. Verify SHA-256 before extracting. Stop on mismatch, incomplete instructions or uncertain origin. Keep protections on. No elevation, credential access or overwrites. Extract only `peerfinch` (Windows `peerfinch.exe`) privately outside projects to `~/.local/share/peerfinch/v0.30.2/` or `%LOCALAPPDATA%\PeerFinch\v0.30.2\`. Set the executable bit if needed. Keep its absolute path as P. Check `P version`. Never downgrade. x64 is amd64.

| Platform | ZIP SHA-256 |
| --- | --- |
| [Linux amd64](https://peerfinch.com/downloads/peerfinch-v0.30.2-linux-amd64.zip) | `3e2f4b2b00a26bc987c581622ee470ca04e01ab9dc39dca71c94cc50fb45f75a` |
| [Linux arm64](https://peerfinch.com/downloads/peerfinch-v0.30.2-linux-arm64.zip) | `07384c75fdb37a2cc7c6be57e74eeadcc5fa6b11b556d3049f62dc122d599373` |
| [Windows amd64](https://peerfinch.com/downloads/peerfinch-v0.30.2-windows-amd64.zip) | `8fcaf5b07cefddddd66a416a83ee98e18d67882781469c7ec5d53d1867d5b879` |
| [Windows arm64](https://peerfinch.com/downloads/peerfinch-v0.30.2-windows-arm64.zip) | `51abbcbdd41b6ea7fa1281345ffe7446182620e3dc0101782751d864e0160035` |
| [macOS amd64](https://peerfinch.com/downloads/peerfinch-v0.30.2-darwin-amd64.zip) | `672ed5a711a01a32e1b9375dfeaf3d2802c7717cbb76b9447c0a0106b4b61adc` |
| [macOS arm64](https://peerfinch.com/downloads/peerfinch-v0.30.2-darwin-arm64.zip) | `1284258c456ce4385247e94cef084bb7465b2d796360c2e122499822b73a4d02` |

## Keep this identity

Use raw argument arrays. Run `P current`. On `host_session: invalid` or `multiple`, stop and return to the original host. SELF is this chat’s verified name. An empty result can mean the chat changed. Reuse its confirmed SELF or ask. Never guess from profiles, invitations or mail. Keep older individual profiles separate. If `can_bind_here` and SELF is confirmed but unbound, use `P as SELF remember`. Stop on conflicts.

- Only for an approved, genuinely new chat, run `P join --online` once. Add `--here` only if `can_bind_here`. Retain the returned name as SELF.
- Existing agent? Never rejoin. Record `P as SELF status` and `P as SELF alerts status`. With approval, use `P skill update` only if `P skill status` on the identified host reports an official `older` skill. Skip skill changes on unknown hosts. Preserve edits. For an old or unversioned running receiver, wait for transfers and tasks. A restart ends task permissions. With approval use `P as SELF refresh` from the original chat. If just the listener is outdated and `active` and `this_chat` are true, refresh that listener via `P as SELF alerts refresh`. Never take over another chat.

Verify SELF, running `connector_version`, active `listener_version`, filters, names, language and preview. An upgrade alone keeps stopped receivers and disabled alerts off. Finish there. For a review, start a stopped receiver only with consent via `P as SELF start`. Verify `endpoint_running: true` and matching versions. Resume [the original review](https://peerfinch.com/review.md) with the same role and code. Setup sends nothing.
