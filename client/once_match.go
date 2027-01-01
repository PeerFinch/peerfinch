package main

import (
	"os"
	"path/filepath"
)

// Old questions identify a UUID independently of spelling, but the actual
// host bindings preserve its spelling. A normalized ID must never select a
// recipient. Keep the exact session digests beside a single-reviewer question.
// v1 readers compare the entire question with their own encoding, so adding
// even one field to that record would break a mixed-version conversation.
//
// This local hint is useful only with the original private receipt, matched
// question, live bindings and a new approval. It contains no codes or text.
// A missing, interrupted or older write disables matching, not the question.
type onceChats struct {
	Asker  string `json:"asker"`
	Reader string `json:"reader,omitempty"`
	Digest string `json:"digest"`
}

func (q onceRequest) chatsPath() string {
	return filepath.Join(q.dir, onceRecordID(q.answer)+".sessions")
}

func (c onceChats) digest(q onceRequest, r onceRecord) string {
	return hash([]byte("PeerFinch once chats v1\n" + r.digest(q.answer) + "\n" + c.Asker + "\n" + c.Reader))
}

func (q onceRequest) chatsFor(r onceRecord) (onceChats, bool) {
	var c onceChats
	ok := exchangeRecord(q.chatsPath(), 512, &c) == nil &&
		validHash.MatchString(c.Asker) && c.Digest == c.digest(q, r) &&
		(r.Reviewer == "" && c.Reader == "" || validHash.MatchString(r.Reviewer) && validHash.MatchString(c.Reader) && c.Reader != c.Asker)
	return c, ok
}

// Under the question lock, immediately after a successful record write.
// Never infer a missing participant from a later reply or a different read.
func (q onceRequest) updateChats(before, after onceRecord) {
	if !validHash.MatchString(q.session) || q.session != onceSession() || !validHash.MatchString(after.Owner) {
		return
	}
	var c onceChats
	if q.op == "ask" {
		if _, err := os.Lstat(q.chatsPath()); !os.IsNotExist(err) {
			return
		}
		c.Asker = q.session
	} else {
		var ok bool
		c, ok = q.chatsFor(before)
		if !ok {
			return
		}
		switch q.op {
		case "read":
			if before.Reviewer != "" || after.Reviewer != q.actor {
				return
			}
			c.Reader = q.session
		case "reply", "next":
			if q.session != c.Reader {
				return
			}
		case "follow":
			if q.session != c.Asker {
				return
			}
		default:
			return
		}
	}
	c.Digest = c.digest(q, after)
	_ = writeJSON(q.chatsPath(), c)
}

func onceSession() string {
	t, state := inspectChat("")
	if state != sessionSingle {
		return ""
	}
	return t.digest()
}
