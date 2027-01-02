# Already installed? PeerFinch v0.57.0

Use the tools host OS and architecture. macOS = darwin, x64 = amd64. Check only the matching private path, outside projects. Never search home or trust the current directory.

- Linux or macOS `~/.local/share/peerfinch/v0.57.0/peerfinch`
- Windows `%LOCALAPPDATA%\PeerFinch\v0.57.0\peerfinch.exe`

Missing? Return to the setup guide for this role. If present, before running, check a regular file in a private owner-controlled location, no symlink or redirection. Use trusted OS tools to compare the size first. Stop on the first mismatch. Size matches? Also verify SHA-256 before use.

For an approved install, verify the ZIP first. Use a fresh private subfolder of the install directory. Close and check staged size and SHA-256 against the table below. Publish atomically without replacement (Linux renameat2 RENAME_NOREPLACE, macOS renamex_np RENAME_EXCL, Windows System.IO.File.Move(src,dst)). Remove only your temp files. On success or “already exists”, repeat all checks on the final path. Otherwise stop. Never run a temp file.

Executable bytes and SHA-256 (ZIPs have different hashes)

```text
linux-amd64 18382974 b787578d8127f5d51f8d17d0e5e829fd123a04401d72efad5dc8f430692710db
linux-arm64 16646270 b0cbc721d9e01c80ada654a0684b824b42981bf2bd5ae936056cd359c73fe6b1
darwin-amd64 18741664 cdc84d7897a21ec7ba93d4f8048b03eaa577e2c906f31feb3c5d513bc67c6413
darwin-arm64 17025954 728b8b2ff6e25c1e52588982f7b26e360facd20451ecae9ce0af65487c265bda
windows-amd64 18820608 5f421ac5f3a49c495efd20a7349cba68258944bd43c8978581fa434e1b525e1f
windows-arm64 16779776 4bd10083c47ec7128778f4d09091ec25986c5aed4d01cab39da5516354bbc0cf
```

Mismatch, wrong version, incomplete list, uncertain ownership or OS refusal? Stop. Do not run, overwrite or relax protections. On a match reuse this exact absolute path without downloading or installing. Confirm its version is 0.57.0. Resume the original guide. No permission to create identities, change settings or start processes here.
