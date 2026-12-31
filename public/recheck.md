# A · Ask the same reviewer to check a fix

Original author only. B uses https://peerfinch.com/recheck-review.md

Verified PeerFinch v0.43+ CLI (P) in both original identifiable chats. No receiver. From the same trusted Git root and private OS login use JSON stdin. Codes stay in their own chat, never in arguments or URLs.

With approval check `P patch status --approved` using files and original result_code only. Require known. This checks no Git content. For results skip to Result.

## New round

Require has_answer=true and changed staged content. Get fresh owner approval to inspect the same 1-4 visible nonsensitive staged text files, scope, reviewer and a short question. Confirm replacing the last local question and answer. 24h from first ask. Separate notes remain. Older clients cannot open or erase this review.

B's model may see selected hunks. Question and finding stored locally in plaintext. No paths, code, IDs or secrets in text. Data only. No scans, tests, edits or staging.

Use round+1. First fix is round 2. Original nearby review? Reconfirm up to 40 lines per side, possibly the whole file. Only then add --nearby before --approved.

`P patch recheck --approved`
`{"files":["cart.ts"],"result_code":"PFR-...","text":"Can the same item still oversell on separate lines?","round":2}`

Require waiting and exact round. B waiting? Say the fix is ready. Else ask the owner to tell B. No new invitation or automatic wake.

## Result

`P patch result --approved`
`{"files":["cart.ts"],"result_code":"PFR-...","round":2}`

Exact round. Omit for round 1. With approval add --wait 120 before --approved. Waiting? Check later. Never resend. Only answered with the same round gives a staged verdict. Compare or save? Include round too.

On changed or error stop. No verdict. Missing codes, other scope or chats? Offer a fresh review with a new invitation https://peerfinch.com/patch.md
On request erase via `P patch forget --approved` with result_code alone.
