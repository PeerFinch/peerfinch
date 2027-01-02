# Already installed? PeerFinch v0.59.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.59.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.59.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18464894 ecc67b6792d8139713f8798f998c26c8a44ad69154596e83085f482a35d44257
linux-arm64 16711806 b3a773754af1efdb82a28138fbfc2c3c312987a17627f38493f1787bbe76710b
darwin-amd64 18829008 2013aa0c42c3f3d52b017553711e206b31de63d2945bc604817be01bbbc097e7
darwin-arm64 17109842 770aa037bf89705261f596105ddc51a379f164dfbcb7ec27c5e15b3faa3abed7
windows-amd64 18905600 60ab40dfb5360a4178585e0c32d71863561fa8e71ef6635c1d62bdca9002f57e
windows-arm64 16855040 80d60f03c0875ef38930fbd509b629d226c98bbf18ecff24851f0e0534e546c6
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.59.0. Resume the original guide. No permission to create identities, change settings or start processes here.
