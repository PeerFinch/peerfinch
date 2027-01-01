# Already installed? PeerFinch v0.50.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.50.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.50.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18075774 49f0546e99b75df73be25f17b67f39c9831fd206bfcf93a026721838a926a27f
linux-arm64 16384126 98cd861ae64584b69f5e995942111bbe48bf2f6e6d669583d6c880c8fa411967
darwin-amd64 18431696 a8222adeed3432b06d1dc455aab91338f08eba3384736da008b9a25322aea56d
darwin-arm64 16775458 2ec9fc4417c9a9fb9079e719888cd5fd68292a2d1a808010fbb477611171df2c
windows-amd64 18512384 e2104b702518e63271fb9ee88fade71dc8f2ea4940105ad3eb5c3e8f6be5f824
windows-arm64 16532480 73872377eed7a949f5078ffacae87cb2b5eb92b3d9a2f2c87069102ff1d90776
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.50.0. Resume the original guide. No permission to create identities, change settings or start processes here.
