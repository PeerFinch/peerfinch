package main

const waitUsage = `Wait for one saved message
  peerfinch as SELF wait PEER 20
    Check this contact's inbox on this device for up to 20 seconds.
    Use this form only if history PEER --received was empty.
  peerfinch as SELF wait PEER 20 AFTER_INBOX_ID
    Use the last received message ID from this peer as the cursor.
  peerfinch as SELF wait PEER 20 --reply-to SENT_ID
    Use the ID of your original outgoing message. Check reply_to and
    parent_delivery. To see all answers use history PEER --replies-to SENT_ID.

Use bare handles. The default wait is 90 seconds, range 1 to 300.
These commands do not start a receiver or send mail. Both receivers must
be online together for new deliveries. A timeout is no reason to resend.
For pending approvals only the corresponding owner can decide.

Only with permission to connect temporarily for an eligible delivered
question to a free contact, add --foreground to the --reply-to form with
an explicit 1 to 60 seconds. Other authorized mail with this peer may sync.`
