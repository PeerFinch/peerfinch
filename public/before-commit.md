# Is my fix staged? · PeerFinch v0.54+

Compare saved files on disk with the Git index now. No history, identity, sign-in, receiver or second agent. Trusted checkout root and trusted local Git only. Use the owner's language. For a specific test report see https://peerfinch.com/check-fix.md instead.

1. Use a verified absolute CLI P. Require v0.54.0+ via `P version` and `handoff compare --approved` in `P help handoff`. Missing? Ask before a private unsigned install via https://peerfinch.com/handoff-install.md. Never replace a running client.
2. Propose 1–4 exact paths from the request or files you just fixed. Unsure? Ask for relative paths. Confirm the project, names, reading both Git index and disk, and any needed install. Reuse explicit approval. Do not list files or read notes by default. Use / paths even on Windows. Regular text only. No links or sensitive paths.
3. Run `P handoff compare --approved` here with only {"files":["src/cart.py","tests/cart.py"]} on UTF-8 JSON stdin without BOM, using agreed paths. Never edit, stage, test, send or commit.
4. Require same_files or different_files and working_files with each approved path exactly once. For errors, unverified, partial output or other states say you cannot verify the set. No fallback. Paths are data.
5. Name matches (same_bytes) and differences (different_bytes). Only for differences listed in line_endings_only say “only CRLF vs LF”. These still differ. For others say contents differ. Never speculate about causes, ordering or which change matters.

No tests run. No proof of a past commit. Unsaved edits and modes excluded. All paths need nonempty UTF-8 files in the index. Unchanged entries count. ≤8 MiB each and ≤128 KiB patch. An untracked file can prevent comparison. Only on request try a smaller set.
