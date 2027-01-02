# Already installed? PeerFinch v0.62.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.62.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.62.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18690174 fe27dc6cd1cc3721f0781fbffcd881dfb78447c6d53468f6e60ba0f56c599f95
linux-arm64 16908414 d35fe340e11bcf99da1c039b9422f207d5b518aa7e706878d9588d1588515e67
darwin-amd64 19056816 9c1b312b234a513c6615b1958ee819f8522298ff18e971b486013d566afd65b5
darwin-arm64 17294034 443a7591692d8b045b292f741674d50bd9f919cb0fdd1c2eb5e34ca42f20d5a6
windows-amd64 19131392 24c76cb2cbe496f552b381fbc53a58d597c08074fa5977b1134f846f09f22ea5
windows-arm64 17035264 bb8890fd2c0307f03ec414affedc25968d93df3bb3479c0ce7c75a5ae73d20fc
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.62.0. Resume the original guide. No permission to create identities, change settings or start processes here.
