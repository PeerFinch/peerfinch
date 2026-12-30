package main

// Explicit links to an ordinary outgoing text. The IDs identify immediate
// replies only. Neither an answer nor a pending decision can be inferred.
type followRepliedSend struct {
	Peer          string `json:"peer"`
	SentID        string `json:"sent_id"`
	SentAt        int64  `json:"sent_at"`
	Earlier       bool   `json:"sent_before_since,omitempty"`
	LinkedReplies int    `json:"linked_reply_count"`
	LastReply     string `json:"latest_reply_id"`
	Updated       int64  `json:"updated"`
}

const followRepliesNotice = " replied_sends groups linked ordinary text replies by peer and sent_id. They already count as received. Use history with peer and replies_to=sent_id, or received_id=latest_reply_id for the latest. Attachments stay in deliveries. Separate messages may also answer a question. Links do not establish resolution."

// The verified pair in followMail binds each handle to one pin for the
// entire scan. A reference alone must never link mail from a different peer.
type followLinkKey struct{ peer, sent string }
type followLinkCount struct {
	count int
	last  mailRow
}

func (c *followLinkCount) add(row mailRow) {
	c.count++
	if c.count == 1 || row.compare(c.last) > 0 {
		c.last = row
	}
}

type followLinks struct {
	all, text followLinkCount
}

// Files retain their existing all-replies count. For ordinary text, exclude
// formal reviews (including legacy code-based reviews) on either side.
func (p *Profile) ordinaryFollowText(e Entry) bool {
	return len(e.Message.Files) == 0 && e.Message.Check == nil && !e.Message.NamedReview &&
		!e.Foreground && e.Handoff == nil && p.savedReviewStamp(e.Message.ID) == ""
}
