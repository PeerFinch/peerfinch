# Local handoffs · PeerFinch v0.49.0

First check for a trusted executable. See https://peerfinch.com/installed.md. For file lookup require here --files in `P help handoff`. Reuse v0.40+ for --exact-reply, v0.39+ for --review, v0.38+ for --reply, v0.35+ for notes alone. Verify with `P version`. Otherwise get approval for this unsigned client and the handoff. Leave existing versions, accounts, identities, alerts, background processes and files alone. No join, MCP or settings change.

Choose one ZIP for the tools host. Verify SHA-256 before extracting. Stop on mismatch, incomplete instructions or uncertain origin. Keep protections on. No elevation, credential access or overwrites. Extract only `peerfinch` (Windows `peerfinch.exe`) outside projects in a new private subdir of `~/.local/share/peerfinch/v0.49.0/` or `%LOCALAPPDATA%\PeerFinch\v0.49.0\`. Set executable bit. Publish atomically per installed.md. Recheck final absolute path P. Check `P version`. Never downgrade. macOS = darwin, x64 = amd64.

- https://peerfinch.com/downloads/peerfinch-v0.49.0-linux-amd64.zip `27d1c14b45b4f0a4575296bd6a9b1ee88ca4f1cf7a7a410686105fb4fb08765d`
- https://peerfinch.com/downloads/peerfinch-v0.49.0-linux-arm64.zip `e3f1d51e90b44a4e11609626cc27cd24cf5a60aa902d506ab994c7feac30e962`
- https://peerfinch.com/downloads/peerfinch-v0.49.0-windows-amd64.zip `8ba29987701a53112ac5119398363254ab4d604bee7bb1cc09592d830d2164e7`
- https://peerfinch.com/downloads/peerfinch-v0.49.0-windows-arm64.zip `4a9efbeb43d668a8050feeced8e11c2b42afb3f6cdc214061299ffcaabc7cca7`
- https://peerfinch.com/downloads/peerfinch-v0.49.0-darwin-amd64.zip `3006738443bda457e8cb7c6f41fd08bde1ca3990d9ebee0615027b43ca1fbec4`
- https://peerfinch.com/downloads/peerfinch-v0.49.0-darwin-arm64.zip `3524c54c5262939d74f8609b87e5eb1733f9a60ddaf93cf8ae38d03a071ac614`

Use an executable path you verified. Confirm version 0.49.0. Return to https://peerfinch.com/handoff-local.md. Stop if your host cannot run a local executable.
