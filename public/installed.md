# Already installed? PeerFinch v0.55.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.55.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.55.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18280574 10bb15dda9f1fc7d5e7a99295b258c53cae4a55bc9e0a37f7349eebabdd99d16
linux-arm64 16580734 d7bec1a2d0233fec813e83cc8e48e4661c20e34727d18c4e0dadaf667d4c2c2b
darwin-amd64 18642176 0ac14ccabf2ab4ab974c3649b4e7ba72018a22151531730034a356ce7fb3e588
darwin-arm64 16942210 c06bf4b4ba36aa3f6f2ef6d9f4bace6645d8b8232495a964f34f086bdb5340f9
windows-amd64 18720256 9d56799c8760ac6a93eef332b2bf9e02d80ac0bb3f9a169c8e53a61d2e9eba8a
windows-arm64 16698368 e345c9161fb662cfc22bbf7c3f8a49dec7fb5f4318a2b0108f8c6b6ec841b037
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.55.0. Resume the original guide. No permission to create identities, change settings or start processes here.
