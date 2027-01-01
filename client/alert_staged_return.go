package main

import (
	"encoding/json"
	"reflect"
	"slices"
)

// The listener publishes a successful host notification after the adapter
// returns. Only its five delivery statistics may change during verification.
func stagedNoticeCompleted(old, next alertState) bool {
	if !(next.Host == "codex" && next.Result == "queued" || next.Host == "claude" && next.Result == "posted") ||
		old.Result != "ready" && old.Result != next.Result ||
		next.Attempts != old.Attempts+1 || next.Notices != old.Notices+1 ||
		next.LastAttempt < old.Started || next.LastAttempt < old.LastAttempt ||
		next.LastSuccess < next.LastAttempt || next.LastSuccess < old.LastSuccess {
		return false
	}
	old.Result, old.Attempts, old.Notices = next.Result, next.Attempts, next.Notices
	old.LastAttempt, old.LastSuccess = next.LastAttempt, next.LastSuccess
	return reflect.DeepEqual(old, next)
}

// Only a display hint. Never filter a message, change its permissions or
// move the cursor past mail that has not been returned to this chat.
type stagedReturn struct {
	At  int64  `json:"at"`
	Tag string `json:"tag"`
}

// Bind a verified local receipt to one arrival in this listener. No file
// paths, text, identities, question IDs or verdicts are stored in the cursor.
func (p *Profile) stagedReturn(s alertState, at int64, peer, question, reply, receipt string) stagedReturn {
	key, _ := json.Marshal([]any{p.resumeScope(s, s.ManagedRun), s.Started, at, peer, question, reply, receipt})
	return stagedReturn{At: at, Tag: hash(key)}
}

// The caller verified this reply against the foreground result after a
// complete stdout write. Only mark one exact, still unread occurrence.
func (p *Profile) noteStagedReturn(s alertState, w *previewWindow, peer, pin, question, id string) bool {
	i := slices.Index(w.ids, id)
	if i < 0 || slices.Contains(w.ids[i+1:], id) || !p.exactSavedIDs(s, *w) {
		return false
	}
	q, ok := p.directRecord("sent", question, peer, pin)
	if !ok || !p.isStagedQuestion(q.Message, pin) {
		return false
	}
	r, ok := p.directRecord("inbox", id, peer, pin)
	if !ok || r.Message.ReplyTo != question || r.Message.Check == nil || r.Message.Check.Verdict == "" {
		return false
	}
	entry := p.stagedReturn(s, w.cursor.Through+int64(i)+1, peer, question, id, p.previewRef(pin, id)+r.Digest)
	// A full hint list just falls back to matching the returned IDs in chat.
	for i, old := range w.cursor.Returned {
		if old.At <= w.cursor.Through || old == entry {
			w.cursor.Returned[i] = entry
			return true
		}
	}
	return false
}

func (p *Profile) flagStagedReturns(s alertState, c previewCursor, ids []string, messages []previewItem) {
	if c.Returned == [4]stagedReturn{} || s.Version != version || s.Names != "on" ||
		p.connectorVersion() != version || !p.resumeExact(".alerts-seen.json", c) {
		return
	}
	for _, m := range messages {
		ref := m.CheckRef
		if !m.LocalCheck || ref == nil || !ref.Staged || ref.Role != "asker" || m.checkReceipt == "" {
			continue
		}
		i := slices.Index(ids, ref.ReplyID)
		if i < 0 || slices.Contains(ids[i+1:], ref.ReplyID) {
			continue
		}
		want := p.stagedReturn(s, c.Through+int64(i)+1, m.From, ref.QuestionID, ref.ReplyID, m.checkReceipt)
		ref.AlreadyReturned = slices.Contains(c.Returned[:], want)
	}
}

func (c *previewCursor) advance(count int) {
	c.Through += int64(count)
	for i, mark := range c.Returned {
		if mark.At <= c.Through {
			c.Returned[i] = stagedReturn{}
		}
	}
}
