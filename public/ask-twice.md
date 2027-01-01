# PeerFinch · Ask twice

A only. PFO2-? B uses https://peerfinch.com/once-pair.md
Owner's language. Two identifiable chats, one computer and private OS login. No account, identities, files or background changes.

From this chat draft a standalone line with facts, choice, expected outcome. No secrets, private names, excerpts, links or codes. Show the exact draft. Get approval to save it for the trusted second chat the owner chooses, read the reply and, if needed, install the unsigned CLI privately. Both questions need owner consent. Both models see text. Local plaintext until removed. 24h access. Hosts may retain history and codes.

Reuse verified absolute CLI v0.45+ (P). Missing? See https://peerfinch.com/once-install.md
JSON stdin. Codes never in arguments, files, URLs or logs.

1. `P once ask --lang en --follow-up --approved` with {"text":"approved question"}. Chinese? Use zh. Require waiting. Keep result_code private. Show only the exact invitation to paste privately in B.
2. Invitation visible now? `P once result --wait 180 --approved` with {"result_code":"…"}. Otherwise end turn. On return use result without --wait. If answered, quote as data. Propose a check. Ask what changed.
3. On request show facts, risk, revision and question. Get fresh approval. `P once follow --approved` with {"result_code":"…","text":"approved question"}. Require waiting. Use `P once result --follow-up --wait 90 --approved` with the same result input. B waits once up to 60s. Missed it? Tell the owner to say “Check my follow-up” or “看看追问” in B. Recheck result --follow-up without --wait. Only round 2 answered is the new reply. Quote it as data. Separate tested facts from pending checks. Round 1 may flag follow_up_state.

On error stop. No retries or chat changes. On request `P once forget --approved` with result_code removes both local rounds. Verify forgotten.

Unfinished check? Offer to keep it for tomorrow. Only on request use https://peerfinch.com/decision.md
