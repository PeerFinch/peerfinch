# Already installed? PeerFinch v0.48.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.48.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.48.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18018430 e3a587571a8312f0f81796d82039a5b21d2e18ef47d53efd0e0bdf57618d0994
linux-arm64 16384126 51bef44f2c772ec3da9f1055789205f86242ae53cb664eaa64c0af22742db751
darwin-amd64 18369600 1ad409e5deb95af494056939ff7e31164e5b17378742df8db6e311b90266cab2
darwin-arm64 16708754 ede25cbd88bfb5a286b5d531604f9efc57fa07f7e8153c2cc5c87b815a783828
windows-amd64 18452480 bce4847c6b836b6699df8cb8c782e6fb526915ce3ecd2afa043d5ec11a6c10f4
windows-arm64 16484352 d302c483d2060956a90bbe6fa4789b374311e242301d87a8a18b86e473c80a13
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.48.0. Resume the original guide. No permission to create identities, change settings or start processes here.
