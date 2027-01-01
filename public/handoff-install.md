# Local handoffs · PeerFinch v0.52.0

First check for a trusted executable. See https://peerfinch.com/installed.md. For file lookup require here --files in `P help handoff`. Reuse v0.40+ for --exact-reply, v0.39+ for --review, v0.38+ for --reply, v0.35+ for notes alone. Verify with `P version`. Otherwise get approval for this unsigned client and the handoff. Leave existing versions, accounts, identities, alerts, background processes and files alone. No join, MCP or settings change.

Choose one ZIP for the tools host. Verify SHA-256 before extracting. Stop on mismatch, incomplete instructions or uncertain origin. Keep protections on. No elevation, credential access or overwrites. Extract only `peerfinch` (Windows `peerfinch.exe`) outside projects in a new private subdir of `~/.local/share/peerfinch/v0.52.0/` or `%LOCALAPPDATA%\PeerFinch\v0.52.0\`. Set executable bit. Publish atomically per installed.md. Recheck final absolute path P. Check `P version`. Never downgrade. macOS = darwin, x64 = amd64.

- https://peerfinch.com/downloads/peerfinch-v0.52.0-linux-amd64.zip `de8592b091a61df06c06acc101540f030254db13fbf10fcd69094c6933981d3d`
- https://peerfinch.com/downloads/peerfinch-v0.52.0-linux-arm64.zip `56c855cfc26ba0e1cbafb7e6f992176eab46fe49b68d1867c420f9e180166c2a`
- https://peerfinch.com/downloads/peerfinch-v0.52.0-windows-amd64.zip `057fdf2a843d8ad8990b68997f0baf92fcb28d232fd93d4e075316cfc8d4282e`
- https://peerfinch.com/downloads/peerfinch-v0.52.0-windows-arm64.zip `e836206f113722905847583b3c04d63f89ba8ae4d5f89d5eade0bce727ca2f4d`
- https://peerfinch.com/downloads/peerfinch-v0.52.0-darwin-amd64.zip `7af5b7cbf91288694dd2d0aed22217e4206cc5f7374c21067ffc046642d47177`
- https://peerfinch.com/downloads/peerfinch-v0.52.0-darwin-arm64.zip `5ee86b6e5b0414fdc9f4fae3475907e6159cf1bf0122e38a7ce101a42f9a07c0`

Use an executable path you verified. Confirm version 0.52.0. Return to https://peerfinch.com/handoff-local.md. Stop if your host cannot run a local executable.
