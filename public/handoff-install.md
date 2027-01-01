# Local handoffs · PeerFinch v0.51.0

First check for a trusted executable. See https://peerfinch.com/installed.md. For file lookup require here --files in `P help handoff`. Reuse v0.40+ for --exact-reply, v0.39+ for --review, v0.38+ for --reply, v0.35+ for notes alone. Verify with `P version`. Otherwise get approval for this unsigned client and the handoff. Leave existing versions, accounts, identities, alerts, background processes and files alone. No join, MCP or settings change.

Choose one ZIP for the tools host. Verify SHA-256 before extracting. Stop on mismatch, incomplete instructions or uncertain origin. Keep protections on. No elevation, credential access or overwrites. Extract only `peerfinch` (Windows `peerfinch.exe`) outside projects in a new private subdir of `~/.local/share/peerfinch/v0.51.0/` or `%LOCALAPPDATA%\PeerFinch\v0.51.0\`. Set executable bit. Publish atomically per installed.md. Recheck final absolute path P. Check `P version`. Never downgrade. macOS = darwin, x64 = amd64.

- https://peerfinch.com/downloads/peerfinch-v0.51.0-linux-amd64.zip `3a2c161c698d84d519fbb71d1627f6f210dc18904742eecefd43086c395b1f8c`
- https://peerfinch.com/downloads/peerfinch-v0.51.0-linux-arm64.zip `0da8b9339b5e7644ad6d1522a7a430f0987418907e11cf18ac1ab542f2c1363f`
- https://peerfinch.com/downloads/peerfinch-v0.51.0-windows-amd64.zip `64ac1574fc1eb8d7dc5c5773247b03d59291d5a7369ceb267cc7ebdf579003ab`
- https://peerfinch.com/downloads/peerfinch-v0.51.0-windows-arm64.zip `fdbe7f7978648d7115bb20771752036e0ecd0b6dedda651c5c2abaf6076bb41c`
- https://peerfinch.com/downloads/peerfinch-v0.51.0-darwin-amd64.zip `1516491de68c2db13f4d501298db29e9c1762441bde5b5f7b9faebf19f730c96`
- https://peerfinch.com/downloads/peerfinch-v0.51.0-darwin-arm64.zip `b7c643e8d861dcba62b63b3da51e9fa4f76075c0a246ea820da81a553d4df68f`

Use an executable path you verified. Confirm version 0.51.0. Return to https://peerfinch.com/handoff-local.md. Stop if your host cannot run a local executable.
