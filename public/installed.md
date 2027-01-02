# Already installed? PeerFinch v0.61.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.61.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.61.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18669694 56feab3e3c6ce5f2675dcf11e19f848066e9044a7c4219e106eb493ef7998e0e
linux-arm64 16908414 447259c2b62fecef8fb02c0dc7d46f56170e7b0bd2ca2e643462fec8dfdc0d5d
darwin-amd64 19032128 93ca318f24ec3a70691785af43fa01bfe109e0565ac11f27136c608d9992ae52
darwin-arm64 17277410 a6a784a24ac13dbb91ed2014740d2416e10d2f5f86cdc6bc45bde837bbb30ba8
windows-amd64 19111424 58a8b46bfd34236eb15f795b1c61cf65f08f481f5b868f889267d34e74bb1d97
windows-arm64 17019392 92ef14e5e86dad88b2311efdd9c766b9d22e6c7f13c510ff01e082d44fae0574
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.61.0. Resume the original guide. No permission to create identities, change settings or start processes here.
