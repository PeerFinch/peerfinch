# Already installed? PeerFinch v0.60.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.60.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.60.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18518142 2597b5b12f3b86c46147da8ab5e839478ecb67e0551e53b1ab6d661b1d615ef9
linux-arm64 16777342 d2cecf37d15c9ffb1e2f4318175c14dd893a65d51e34303b0dad8785ae3fe5b9
darwin-amd64 18878336 d07f420a909c971eb4265afc362b3de922c73b1ea83b14f72b7852f451506d70
darwin-arm64 17159538 d683c12ef241da04499b657781c21f4d71bab8f312cdf5eed7fa024fe3d6fe99
windows-amd64 18956800 90d11700dca29ddbf089023d6c73f1238e6bd98b46a40aa72a86e0f62cec90d5
windows-arm64 16898560 7dc55acf9e71d20cdc08f969dd5255ae0b40ee053f8466b29f4149fd82c9e683
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.60.0. Resume the original guide. No permission to create identities, change settings or start processes here.
