# Same question, more context · 原题补看

Owner's language. Both original identifiable chats, same private OS login and trusted Git root. Check `P version` in both first (verified absolute CLI). Require v0.46+ even with new docs. No auto-update. Older clients can't read or erase this record once requested. 24h from first ask.

Get fresh approval in each chat for the same question, staged version and 1-4 files. B's model may see up to 40 lines on each side of each change, possibly the entire file. UTF-8 up to 8 MiB each. 128 KiB total patch with context. No scans, working files, edits, tests or project commands. JSON stdin only. Keep codes in their own chat.

With approval run `P patch status --approved`. Only files and result_code (A) or review_code (B). Require known. Round 2 shown.

## A

Require unverified on this result, nearby=false and no pending_context on status. Ask first. Use round+1 once. No text.

`P patch recheck --same-question --nearby --approved`
`{"files":["cart.ts"],"result_code":"PFR-...","round":2}`

Require waiting and exact pending_context.round. Never resend. Until B matches, previous_round keeps the answer. Have the owner tell B “Check the request” or “补看前先问我”.

## B

confirm_context is metadata only. Ask here before reading or retrying. Use pending_context.round. Lost output? Only recover same_question=true with has_answer=false at status.round.

`P patch read --same-question --nearby --approved`
`{"files":["cart.ts"],"review_code":"PFP-...","round":2}`

Require match, nearby=true, same_question=true and exact round. This replaces the old finding. Use fresh answer_code in Reply at https://peerfinch.com/recheck-review.md

A checks this round via Result at https://peerfinch.com/recheck.md
Changed or error? No verdict. Check status before retry. Timeouts don't cancel. With approval A can forget the whole review or replace a pending request with a staged fix at pending_context.fix_round. Future fixes return to 3 lines per side.
