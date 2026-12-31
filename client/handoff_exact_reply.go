package main

import (
	"context"
	"errors"
	"os"
)

const handoffExactReplyGuide = "https://peerfinch.com/handoff-exact-reply.md"

var errHandoffExactReply = errors.New("link one received text reply from a pinned friend in the original asking chat. Use --here --exact-reply with self, peer=@handle, sent_id and reply_id. Check the saved exchange and approvals. Do not resend or change permissions")

func (q handoffReplyInput) validExactReply() bool {
	return q.hasPair() && q.QuestionID == "" && q.ReviewAnswerID == "" && q.SentID != q.ReplyID &&
		validID.MatchString(q.SentID) && validID.MatchString(q.ReplyID)
}

// Only a private contact pin can authorize this link. A directory lease,
// an account member or a reused name cannot replace that pin.
func (p *Profile) exactReplyContact(peer string) (pin, policy string) {
	a, err := p.members()
	if err != nil {
		return "", ""
	}
	var c Contact
	if exchangeRecord(p.file("contacts", peer), 1024, &c) != nil || c.Name != peer ||
		!policyOK(c.Policy) || c.Policy == Blocked || exchangeReserved(p.owner, a, c.Card, true) != nil {
		return "", ""
	}
	current, err := p.getFor(a, peer)
	if err != nil || current.Policy != c.Policy || !current.Key.Equal(c.Key) {
		return "", ""
	}
	return hash(c.Key), c.Policy
}

// Check existing decisions only. The 24-hour approval window applies to
// transfers. Reading this completed pair requires separate handoff approval.
func (p *Profile) exactReplyApproved(e Entry, peer, direction string, required bool) bool {
	id := e.Message.ID
	for _, folder := range []string{"pending", "outbox", "cancelled"} {
		if _, err := os.Lstat(p.file(folder, id)); !os.IsNotExist(err) {
			return false
		}
	}
	var d Decision
	err := exchangeRecord(p.file("decisions", id), 1024, &d)
	if os.IsNotExist(err) {
		return !required
	}
	return err == nil && d.ID == id && d.Peer == peer && d.Digest == e.Digest &&
		d.Direction == direction && d.Choice == "approve" && d.FirstSeen > 0
}

func (p *Profile) exactReplyText(folder, id, peer, pin string) (Entry, bool) {
	// Reject attachments before the full message verifier decodes any bytes.
	var scan handoffReplyScan
	h, err := scan.candidate(p.file(folder, id), nil)
	if err != nil || !p.directPair(h, folder, id, peer, pin) {
		return Entry{}, false
	}
	e, ok := p.followRecord(folder, id, peer, pin)
	if !ok || !p.ordinaryFollowText(e) || e.Message.Created <= 0 || e.PackID != "" || e.RelayReceipt {
		return Entry{}, false
	}
	switch e.Route {
	case "", "local", "direct", "relay":
		return e, true
	}
	return Entry{}, false
}

// The approved IDs are the only mail paths read, even if a newer answer
// exists. At save time the client supplies the policy and pin itself.
func (l handoffReplyLink) exactReplyPair(ctx context.Context, p *Profile) (Entry, Entry, string, bool) {
	if ctx.Err() != nil || !l.validExactReply() || p == nil || p.owner == "" ||
		p.self.Name != l.Self || p.checkFollowFolders() != nil {
		return Entry{}, Entry{}, "", false
	}
	peer := l.Peer[1:]
	pin, policy := p.exactReplyContact(peer)
	if pin == "" || l.PeerPin != "" && (pin != l.PeerPin || policy != l.Policy) ||
		!p.outsideReviews(ctx, map[string]bool{l.SentID: true, l.ReplyID: true}) {
		return Entry{}, Entry{}, "", false
	}
	q, ok := p.exactReplyText("sent", l.SentID, peer, pin)
	if !ok || q.ReceivedAt != 0 || !p.exactReplyApproved(q, peer, "out", policy != Free) {
		return Entry{}, Entry{}, "", false
	}
	r, ok := p.exactReplyText("inbox", l.ReplyID, peer, pin)
	if !ok || r.Message.ReplyTo != l.SentID || r.ReceivedAt <= 0 || !p.exactReplyApproved(r, peer, "in", policy == Both) {
		return Entry{}, Entry{}, "", false
	}
	if key, mode := p.exactReplyContact(peer); key != pin || mode != policy || ctx.Err() != nil {
		return Entry{}, Entry{}, "", false
	}
	return q, r, policy, true
}

func (l handoffReplyLink) verifyExactReply(ctx context.Context, dir, code string) (Entry, bool) {
	p, ok := l.owner(dir, code)
	if !ok {
		return Entry{}, false
	}
	q, r, _, ok := l.exactReplyPair(ctx, p)
	if !ok || q.Digest != l.QuestionDigest || r.Digest != l.AnswerDigest || r.ReceivedAt != l.ReceivedAt {
		return Entry{}, false
	}
	return r, true
}

func readHandoffExactReply(ctx context.Context, dir, code string) *handoffReplyResult {
	closed := &handoffReplyResult{State: "unavailable"}
	path := handoffReplyPath(dir, code)
	var l handoffReplyLink
	if laterLoad(path, 4096, &l) != nil || !l.validExactReply() || !validHash.MatchString(l.AnswerDigest) {
		return closed
	}
	if _, ok := l.verifyExactReply(ctx, dir, code); !ok {
		return closed
	}
	// As with a formal review, recheck the complete selection after reading.
	var final handoffReplyLink
	if laterLoad(path, 4096, &final) != nil || !l.same(final) {
		return closed
	}
	r, ok := final.verifyExactReply(ctx, dir, code)
	if !ok || ctx.Err() != nil {
		return closed
	}
	return &handoffReplyResult{State: "received", SentID: l.SentID, ID: l.ReplyID, From: r.Message.From, Text: r.Message.Text, ReceivedAt: r.ReceivedAt}
}
