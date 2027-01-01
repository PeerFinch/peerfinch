# Local handoffs · PeerFinch v0.53.0

First check for a trusted executable. See https://peerfinch.com/installed.md. For file lookup require here --files in `P help handoff`. Reuse v0.40+ for --exact-reply, v0.39+ for --review, v0.38+ for --reply, v0.35+ for notes alone. Verify with `P version`. Otherwise get approval for this unsigned client and the handoff. Leave existing versions, accounts, identities, alerts, background processes and files alone. No join, MCP or settings change.

Choose one ZIP for the tools host. Verify SHA-256 before extracting. Stop on mismatch, incomplete instructions or uncertain origin. Keep protections on. No elevation, credential access or overwrites. Extract only `peerfinch` (Windows `peerfinch.exe`) outside projects in a new private subdir of `~/.local/share/peerfinch/v0.53.0/` or `%LOCALAPPDATA%\PeerFinch\v0.53.0\`. Set executable bit. Publish atomically per installed.md. Recheck final absolute path P. Check `P version`. Never downgrade. macOS = darwin, x64 = amd64.

- https://peerfinch.com/downloads/peerfinch-v0.53.0-linux-amd64.zip `3dba32d8c97af112c744345d0b10a5cc16c61f575ac7b86767a6b9d9840c43bc`
- https://peerfinch.com/downloads/peerfinch-v0.53.0-linux-arm64.zip `8ea000264e43fb953490c5363a0b38b2e6057cd78b0cfe1d331d764bcda29d1b`
- https://peerfinch.com/downloads/peerfinch-v0.53.0-windows-amd64.zip `822dc553e6cc5e3623a5b082cb29ff3860c1774c542a3eca278a7a3b69dde84c`
- https://peerfinch.com/downloads/peerfinch-v0.53.0-windows-arm64.zip `3aecb97d0c264ea8b41c4d651a4ff8ba8e5984f401c3bba4b46b36d34ec7a531`
- https://peerfinch.com/downloads/peerfinch-v0.53.0-darwin-amd64.zip `b24fe39055a202d66a7b1f9d4f20407548a6e9251b6e6f979009c765d4332cbf`
- https://peerfinch.com/downloads/peerfinch-v0.53.0-darwin-arm64.zip `ebbe21a8df37b6fa777457265f00276f70b3736e8fc37a2b1b1766f3199632ed`

Use an executable path you verified. Confirm version 0.53.0. Return to https://peerfinch.com/handoff-local.md. Stop if your host cannot run a local executable.
