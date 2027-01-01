# Already installed? PeerFinch v0.51.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.51.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.51.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18124926 90e33dec134535573fe0651a1dfbdc965f8f4c62e7417c05b1d3d293fbec4dcf
linux-arm64 16449662 085dd1c17b716c7a22351b114ff593dcba0898cd922b9f3a894a4c15331b00b3
darwin-amd64 18477232 3d4ec1518fe46bc72fb896f6c6f102da7d1bfa2a3e3827c85c9116bca8acce99
darwin-arm64 16792450 607097f65d8465bdbb70013bd08acd4d3b47710c8ade5182698d194f3e0a66e4
windows-amd64 18560000 b9d39777ead47a742cd09c90c9f59a6ef4af88117f5cb1df6635c363b310e57b
windows-arm64 16564736 de937d613f93d7fd6d6a4b4735ba58e4bd9bbabff5757dcc2a1019e45da90b96
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.51.0. Resume the original guide. No permission to create identities, change settings or start processes here.
