# Already installed? PeerFinch v0.52.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.52.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.52.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18178174 3d00dca2c061b60d8681ed845ce42635e315dcccd03670c0eac1af3927e9de1c
linux-arm64 16515198 cead646183794a351486cc43b38ea8196f3d2e9aacc464617b7f59e72e695a51
darwin-amd64 18534864 d841291a73ad62d8f5fe4044e8cee9de3bf826a5e9085273d9d83e97af2137d7
darwin-arm64 16842290 c4d3496e099f4c70c08813c23ba23a098f373242324100209afc439ea510445b
windows-amd64 18617344 2a3aed177902afb4a74d762a71b202a76fe2cc1837b6b7fd2d5af85dda9af1a0
windows-arm64 16609280 9cec48ad467b6d969a9df5ba0a4f94c1b24e374d019ff3127e98c5447c80c902
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.52.0. Resume the original guide. No permission to create identities, change settings or start processes here.
