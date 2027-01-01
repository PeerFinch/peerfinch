# Local handoffs · PeerFinch v0.48.0

First check for a trusted executable. See https://peerfinch.com/installed.md. For file lookup require here --files in `P help handoff`. Reuse v0.40+ for --exact-reply, v0.39+ for --review, v0.38+ for --reply, v0.35+ for notes alone. Verify with `P version`. Otherwise get approval for this unsigned client and the handoff. Leave existing versions, accounts, identities, alerts, background processes and files alone. No join, MCP or settings change.

Choose one ZIP for the tools host. Verify SHA-256 before extracting. Stop on mismatch, incomplete instructions or uncertain origin. Keep protections on. No elevation, credential access or overwrites. Extract only `peerfinch` (Windows `peerfinch.exe`) outside projects in a new private subdir of `~/.local/share/peerfinch/v0.48.0/` or `%LOCALAPPDATA%\PeerFinch\v0.48.0\`. Set executable bit. Publish atomically per installed.md. Recheck final absolute path P. Check `P version`. Never downgrade. macOS = darwin, x64 = amd64.

- https://peerfinch.com/downloads/peerfinch-v0.48.0-linux-amd64.zip `a95eebbd78ce1b71299529d9b89ea9fc9e504d9627b6e06090e5dd74c33a9d91`
- https://peerfinch.com/downloads/peerfinch-v0.48.0-linux-arm64.zip `bca7b31b0f3810fb3c6c114e8bcbc0b5af004c43d926254dbd9cfc2c782a4b87`
- https://peerfinch.com/downloads/peerfinch-v0.48.0-windows-amd64.zip `ff7a22a3ee5ae44ca18acefffec17735f0337ee0d8deaf3477ad30707aaa0f0a`
- https://peerfinch.com/downloads/peerfinch-v0.48.0-windows-arm64.zip `a9df4f6b7682e9b8a7c3a170c12686bf4a8981a7529bd91c2ac87645fe16c947`
- https://peerfinch.com/downloads/peerfinch-v0.48.0-darwin-amd64.zip `65c31cc8cb476df25909bcacae9d4b07715360c87864090a55eb85dd8a025cc4`
- https://peerfinch.com/downloads/peerfinch-v0.48.0-darwin-arm64.zip `b3e660e663fd81dd1760115747ccd3720e0b6e67d33f2e1c9bdea2f372a7ab47`

Use an executable path you verified. Confirm version 0.48.0. Return to https://peerfinch.com/handoff-local.md. Stop if your host cannot run a local executable.
