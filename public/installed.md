# Already installed? PeerFinch v0.53.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.53.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.53.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18215038 169e47c92752fe1a81af24fd5499cb19ef07fe8f94fced08eed625e01afabaac
linux-arm64 16515198 01d4f9c3d5abb5eb4ef4628a984e85ed3c5120b72f41fd9d483996c6dc114e9c
darwin-amd64 18575984 6b0690921293009dd6ecb7ad11a7d04af20f3f17b11a686d4a10a8c63926949a
darwin-arm64 16892018 26c9b0b45a728bdcbc5d313d6fc68a85d3583b406ab9d1a9127e9b8263a7cf2b
windows-amd64 18652672 c572061a51b67adcd61f396c4cdb07307e62efde4a4af798eb0c37ce5a23b5ae
windows-arm64 16640512 a258b4a1435f14a72eeb8b6428b99d5dca423a6b3e397aeefe4ce58dd004427d
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.53.0. Resume the original guide. No permission to create identities, change settings or start processes here.
