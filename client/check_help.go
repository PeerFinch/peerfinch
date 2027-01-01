package main

const checkUsage = `Check one file or staged diff under the same private OS login.
Use review for a text-only question. Before reading, verify the local peer
and check both ordinary receivers.
  peerfinch as HANDLE check @PEER ready
  peerfinch_check {"op":"ready","peer":"reviewer"}   MCP uses peer without @
MEET_CODE can replace @PEER for digest checks. No review invitations.

Only state ready means both receivers match this client. No alerts needed.
If stopped, check receiver and peer_receiver. Ask there before
starting. A running sender may queue for a stopped peer.
For update_required or unknown, check both versions.
Get approval in each chat before reading or sending.

Digest checks use JSON on stdin or MCP fields. No paths.
In MCP pass QUESTION_ID as question_id.
  ask                  Send text and sha256. Keep id.
  status               Find original. Never resend to check.
  match QUESTION_ID    Compare the reviewer's sha256 before inspecting.
  reply QUESTION_ID    Supply text, verdict and sha256 for pass or block.
                       For unverified omit sha256.
  result QUESTION_ID   Verify the finding with a fresh sha256.
CLI in the approved Git root
  check @PEER staged ask|match|reply|result [QUESTION_ID] --approved
  Supply files instead of sha256. First read peerfinch guide staged.
  Asker waits with staged result Q --wait 20 --approved
  Reviewer waits with status --wait 20
https://peerfinch.com/check.md  https://peerfinch.com/staged.md`
