# Already installed? PeerFinch v0.49.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.49.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.49.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18030718 6c8797029e814c2395137c96d3f91aaed702d8e8a2095d569bf4d33d1cb21081
linux-arm64 16384126 5a3ff2bfc03a14cb184d02da1824ca09a6c9c679428036984f6f952c2aac93aa
darwin-amd64 18386096 aa5617e9b0b3831acc84f6e16f9d549e0c21b1d65fedfd52fc4b8b9d6046552a
darwin-arm64 16741906 cfe66484f23b83677d2c6250893d5f9cf6edc93f4ba7a83946c5d8d3fc5cab4f
windows-amd64 18467840 41970c770cde84fda690ad3b904c55b7998a872e41e220a3dd961c6ee8060d25
windows-arm64 16496128 4f6981785f718683bfa48e2c814fd1695bd7748d4be72b655548cd274dc1d9dc
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.49.0. Resume the original guide. No permission to create identities, change settings or start processes here.
