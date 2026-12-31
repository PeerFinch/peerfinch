package main

const checkUsage = `Check one file or staged diff under the same private OS login.
Use review for a text-only question. Before reading, verify the local peer
and check both ordinary receivers.
  peerfinch as HANDLE check @PEER ready
  peerfinch_check {"op":"ready","peer":"reviewer"}   MCP uses peer without @
The original MEET_CODE can replace @PEER (MCP field code).
A short review invitation cannot be used here.

Only state ready means both receivers match this client. No alerts needed.
If stopped, check receiver and peer_receiver. Ask in the affected chat before
starting its receiver. A running sender can still queue for a stopped peer.
For update_required or unknown, check both versions first.
This check starts nothing. Get approval in each chat before reading or sending.

Replace ready with the operation. Use JSON on stdin or MCP fields. No paths.
In MCP pass QUESTION_ID as question_id.
  ask                  Supply text and sha256. Keep the returned id.
  status               Find the original question. Never resend to check.
  match QUESTION_ID    Compare the reviewer's sha256 before inspecting.
  reply QUESTION_ID    Supply text, verdict and sha256 for pass or block.
                       For unverified omit sha256.
  result QUESTION_ID   Verify the finding with a fresh sha256.
https://peerfinch.com/check.md  https://peerfinch.com/staged.md`
