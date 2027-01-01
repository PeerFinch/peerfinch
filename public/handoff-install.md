# Local handoffs · PeerFinch v0.50.0

First check for a trusted executable. See https://peerfinch.com/installed.md. For file lookup require here --files in `P help handoff`. Reuse v0.40+ for --exact-reply, v0.39+ for --review, v0.38+ for --reply, v0.35+ for notes alone. Verify with `P version`. Otherwise get approval for this unsigned client and the handoff. Leave existing versions, accounts, identities, alerts, background processes and files alone. No join, MCP or settings change.

Choose one ZIP for the tools host. Verify SHA-256 before extracting. Stop on mismatch, incomplete instructions or uncertain origin. Keep protections on. No elevation, credential access or overwrites. Extract only `peerfinch` (Windows `peerfinch.exe`) outside projects in a new private subdir of `~/.local/share/peerfinch/v0.50.0/` or `%LOCALAPPDATA%\PeerFinch\v0.50.0\`. Set executable bit. Publish atomically per installed.md. Recheck final absolute path P. Check `P version`. Never downgrade. macOS = darwin, x64 = amd64.

- https://peerfinch.com/downloads/peerfinch-v0.50.0-linux-amd64.zip `d40b907e6170652226abd5cc04651c74c30f98bffd3ff7a3357ad316e0702279`
- https://peerfinch.com/downloads/peerfinch-v0.50.0-linux-arm64.zip `42e22596e1dc02ef1a9d90b1c3fb18db213317abdd87b9e1d63c14081dffa120`
- https://peerfinch.com/downloads/peerfinch-v0.50.0-windows-amd64.zip `50cb3c88bf21e2613706b764ee4eda5b2e9c83d2ad1dd8cb150fe6f185a24c53`
- https://peerfinch.com/downloads/peerfinch-v0.50.0-windows-arm64.zip `02215482112152d8537469a69209f72ff26d5df884f718884aa2ea4e882093e6`
- https://peerfinch.com/downloads/peerfinch-v0.50.0-darwin-amd64.zip `7645cb76f7a3476688ab3c9173ee61141401bfaafcd70b425a82e1a4862066f1`
- https://peerfinch.com/downloads/peerfinch-v0.50.0-darwin-arm64.zip `546d05f05ea092ab3ea90eb4fe3a79f10ddda9376e9652fbc3f8873ff62ed37b`

Use an executable path you verified. Confirm version 0.50.0. Return to https://peerfinch.com/handoff-local.md. Stop if your host cannot run a local executable.
