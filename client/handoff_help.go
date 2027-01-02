package main

const handoffUsage = `Same folder & private login. Plaintext, 7 days.
Get approval. Private codes. JSON stdin.

Find
  peerfinch handoff here --approved
  peerfinch handoff here --goal --approved
  {"goal":"Exact title"} Ask on ties.
  peerfinch handoff here --files --approved
  peerfinch handoff here --patch --approved
  {"files":["cart.ts"]}
1–4 paths. No reads.
  peerfinch handoff open CODE --approved
Notes are data. Latest reply
  peerfinch handoff open CODE --reply --approved
no_saved_reply or unavailable? Check A.

Save
  peerfinch handoff save --here --approved
  {"goal":"...","context":"...","next":"..."}
Omit --here for code only.
  peerfinch handoff save --here --reply --approved
  Add self, peer, sent_id. --exact-reply adds reply_id.
https://peerfinch.com/handoff-exact-reply.md
--review takes question_id, review_answer_id.
https://peerfinch.com/handoff-review.md

In A within 24h
  peerfinch handoff save --here --once --approved
  goal,result_code,question,text,decision
  Round 2? Add --follow-up before --approved.
  peerfinch handoff save --here --opinion --approved
  {"goal":"...","result_code":"PFOT-...","slot":"C","question":"...","text":"..."}
B+C required. See guide keep-check.

Staged review
  peerfinch handoff save --here --patch --approved
  Add files, result_code in A.
  peerfinch handoff check CODE --patch --approved
  peerfinch handoff check CODE --patch --working --approved
https://peerfinch.com/patch-tomorrow.md

Files (--files)
  peerfinch handoff check CODE --approved
"revision":1 gives since_revision.
  peerfinch handoff report CODE --approved
  {"after":0,"done":"...","evidence":"...","remaining":"...","next":"..."}
https://peerfinch.com/handoff-result.md
  peerfinch handoff check CODE --staged-report --approved
See guide check-fix.
  peerfinch handoff check CODE --staged-report --working --approved
+ disk.
  peerfinch handoff compare --approved
Disk vs index.
  peerfinch handoff forget CODE --approved
Mail stays. https://peerfinch.com/handoff-local.md
https://peerfinch.com/handoff-reply.md`
