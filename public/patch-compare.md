# Did the reviewer see my fix?

Use the owner's language. Only on request, in the original asking chat after an answer. Use its private result_code and exact 1–4 paths in the same trusted Git root. Missing either? Stop. Never ask for a pasted code or read another chat.

Use the already verified PeerFinch v0.42+ client by absolute path (P). Get separate approval for the root and reading the working copies of those files now. Only regular files up to 8 MiB without links. Unsaved editor buffers are invisible. No scans, tests, edits, staging, sending or project commands.

From the root run `P patch compare --approved` with JSON on stdin only. Never put codes in arguments or URLs.

`{"files":["cart.ts"],"result_code":"PFR-..."}`

For a recheck (v0.43+), include its exact round and verify it on success. Read state. Report in one sentence. Name only selected files that differ.

- same_files · Same bytes now, including line endings, or absent on both sides. No check of permissions or other files.
- different_files · In files, different_bytes means contents differ, missing_local means only staged, present_local means deleted in the index but present on disk. same_bytes and both_absent agree.
- changed · Staged selection changed. Stop. No verdict for this version. Offer a new review.
- waiting · No answer yet. Use https://peerfinch.com/recheck.md for a recheck, https://peerfinch.com/patch.md for a first review.
- Error · Comparison unavailable. Never infer agreement or repeat the question.

This checks selected disk contents now. It cannot establish which copy ran a test, prove correctness or upgrade an unverified answer. A difference may be line endings. Ask before any further work.
