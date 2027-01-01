# A · Check a staged fix

B https://peerfinch.com/recheck-review.md
Original identifiable chats, trusted Git root, private OS login. P = verified v0.43+ CLI. JSON stdin. Keep codes private, out of args and URLs.

With approval `P patch status --approved`. Files and result_code only. Require known.
After unverified? https://peerfinch.com/patch-context.md
If pending_context use its round for Result or fix_round for a fix.

New chat? https://peerfinch.com/patch.md

## New fix

Changed staging only. Get fresh approval for B, same 1-4 visible nonsensitive staged text files, scope and short question. B's model sees hunks. 24h from first ask. Local plaintext. Older clients may lose access. No paths, code, IDs or secrets in text. No scans, tests, edits or staging.

2+ files on v0.50+? Request "File N of M (UTF-8 order)" in approved text once.

- has_answer=true: confirm replacing the last local question and answer.
- has_answer=false: only if B opened the first invite, A v0.46+, B v0.46+. Ask before retiring this round with `P patch recheck --replace-pending --approved`. Never on timeout alone.

Use round+1 unless pending. Wider? Reconfirm up to 40 lines per side, possibly whole file. Add --nearby. After same_question omit it.

`P patch recheck --approved`
`{"files":["cart.ts"],"result_code":"PFR-...","text":"Can two lines still oversell?","round":2}`

Require waiting, exact round and original expiry. Ask owner to notify B for fresh approval. No new invitation or wake.

## Result
2+ files on v0.50+ and approval to show one path here? Add --file-numbers before --approved. Only use cited_file.path. Never guess.

`P patch result --approved`
`{"files":["cart.ts"],"result_code":"PFR-...","round":2}`

Exact round. Omit for round 1. Approved --wait 120 goes first. Waiting? Check later. Never resend. Only answered this round gives a verdict.

Block? Offer to save before restaging. On changed or error no verdict.
On request `P patch forget --approved` with result_code alone.
