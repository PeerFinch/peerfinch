# Already installed? PeerFinch v0.54.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.54.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.54.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18243710 ced45b1e657b40c85d5ea33c1dd943b6f7560a780721e171959e69e71afbe04d
linux-arm64 16515198 2a03c4436de16544a4de0202a6134bf5a5849f57b664442b6400998c8cb0691d
darwin-amd64 18604880 47919a5221c30e0c297a00099e6673c35a7df881d919e48994884d1f95bf8049
darwin-arm64 16925266 75be7873d3b3e392eb91f9ea7f4cde9bf6377f718458e40a122fa916ff8d6c82
windows-amd64 18681856 65089a5c8a6a20aeadcadbae86ca780b368fdd3ee9ba14bccb26677c7d775958
windows-arm64 16667136 096ab1f5be134bb2d67c5596e6dc6a33ee506423979c2366391c1c499f4d84f2
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.54.0. Resume the original guide. No permission to create identities, change settings or start processes here.
