# Already installed? PeerFinch v0.56.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.56.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.56.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18374782 9e2c05cc7dfdce97c5ffda24113ef255783a519ac6b2ed5f87e4f5963567b221
linux-arm64 16646270 92c02e1c13c50cdc6073beea0bc332a9187d12d02a76af6f360f72765ea88b3c
darwin-amd64 18737552 c949679c5a2f4db6ba141b818cdbe0b1a822c15453f474403f21215de2bc27c0
darwin-arm64 17025938 07e450b6713fc13b3f471a85f51bec1d1a9bb34d61d4d44bea472566ea48f096
windows-amd64 18816000 fa531f9c2caf77fdbde1e343b08613d78409460bed9245c32beb6992e7f61862
windows-arm64 16776704 7255894a05735f0c509fecbea3a57353db488b33b76f33d229d3de09e3708f53
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.56.0. Resume the original guide. No permission to create identities, change settings or start processes here.
