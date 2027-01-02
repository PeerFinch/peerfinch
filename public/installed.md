# Already installed? PeerFinch v0.58.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.58.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.58.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18452606 50a258ef440a627be7228f9c5f9ba483dfecbce7bb1206e936fdbcfff59f3523
linux-arm64 16711806 f54129e5ac75f59f8ca52db44ee5f39a8adb80a0a4c773a6347c3959df1cb00f
darwin-amd64 18816656 e61d976c84f6d74cedc8eca1ea25fc92f2af6ceba774e9157b17fc35fcdbc2eb
darwin-arm64 17093266 ff29d66ce5baed684d66d9c6527004d8db7d2c53c253c12f3a9ca1fb3871cf3a
windows-amd64 18892800 8460e96eb72f4f65100af5dd2aa874136be3910fa284791cb4e6e2c875289c69
windows-arm64 16843264 ecede3b456d574d7c3987036612c1d1c9dd8c9ca814891524381897ca5b93b87
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.58.0. Resume the original guide. No permission to create identities, change settings or start processes here.
