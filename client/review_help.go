package main

const reviewUsage = `Ask a second chat for one regression test
A summarizes this change and existing tests without secrets. B proposes
the most useful missing case with its trigger, steps and expected result.
Text only. For staged Git changes see peerfinch help patch.

Same private OS login. Run peerfinch current in both chats. Stop on conflicts
or invalid/multiple sessions. SELF is this chat's verified handle. Omit @.
For ask, request and answer use {"text":"approved words"} on stdin.
A needs owner approval of the exact recipient and text. A code grants nothing.
Already have a question? Skip to the last section. Never resend.

First review · two stable chats with both receivers stopped
Get permission to connect briefly. V = ` + version + ` in both chats.
Add --create-if-missing to invite or accept only with permission for a
new identity in that chat. Replace A and B with their self handles.
  A  peerfinch review invite --require-version V
     Pass only A's invitation with its handle and CODE privately to B.
  B  peerfinch review accept CODE --from A --require-version V --foreground 240
  A  peerfinch as A review status CODE --foreground 240
     Require state=accepted and foreground_status in {accepted, peer_foreground}.
     Show peer B and the draft for approval.
  A  peerfinch as A review ask CODE --to B --foreground 240
https://peerfinch.com/review.md

Known local reviewer · new question
  A  peerfinch as A review recent
Match question_id and peer even if renamed. Both stopped? Invite the
same handles. Mixed or unknown? Pause. Both running and verified?
Ask once. Keep receipt.id as Q.
  A  peerfinch as A review request --to B
https://peerfinch.com/request.md

Read a follow-up in A via peerfinch review recall.
Use the prior Q on stdin as {"previous_question_id":"Q"}.

Existing question · keep the original route, peer and question.id (Q)
B replies once only with permission, question_received and no answer.
By invitation, overlap reads in the two chats if delivery stalls.
     peerfinch as SELF review read CODE --foreground 90
  B  peerfinch as B review answer CODE --reply-to Q --foreground 30
Omit --foreground if the invitation used ordinary receivers.
By named request, use the other chat's handle as PEER.
     peerfinch as SELF review read --peer PEER --question Q --wait 20
  B  peerfinch as B review answer --peer A --question Q --approved

question_delivered confirms arrival only. A shows the reply only on
answer_received with answer.reply_to matching question.id.
The proposed test has not run. Ask separately before edits or tests.`
