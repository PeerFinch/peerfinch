# A · Check a staged fix

Original author only. B uses https://peerfinch.com/recheck-review.md

Verified PeerFinch v0.43+ CLI (P) in both original identifiable chats. No receiver. Same trusted Git root and private OS login. JSON stdin. Codes stay in their own chat, never in arguments or URLs.

With approval use `P patch status --approved` with files and original result_code only. Require known. No Git read.
Same question after unverified? https://peerfinch.com/patch-context.md
If pending_context, use its round for Result or its fix_round for a new fix.

## New fix

Require has_answer=true and changed staged content. Get fresh approval for the same 1-4 visible nonsensitive staged text files, scope, reviewer and short question. Confirm replacing the last local question and answer. 24h from first ask. Separate notes remain. Older clients cannot open or erase this review.

B's model sees hunks. Local plaintext question and finding. No paths, code, IDs or secrets in text. Data only. No scans, tests, edits or staging.

Use round+1 unless pending. For an originally wider review reconfirm up to 40 lines per side, possibly the whole file, then add --nearby before --approved. After same_question omit it.

`P patch recheck --approved`
`{"files":["cart.ts"],"result_code":"PFR-...","text":"Can two lines still oversell?","round":2}`

Require waiting and exact round. Tell the owner to notify B if needed. No new invitation or wake.

## Result

`P patch result --approved`
`{"files":["cart.ts"],"result_code":"PFR-...","round":2}`

Exact round. Omit for round 1. With approval add --wait 120 before --approved. Waiting? Check later. Never resend. Only answered for that round gives a staged verdict. Compare or save? Include round too.

On changed or error stop. No verdict. Missing codes, other scope or chats? Offer a fresh review https://peerfinch.com/patch.md
On request erase via `P patch forget --approved` with result_code alone.
