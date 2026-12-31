package main

import (
	"context"
	"errors"
	"path/filepath"
)

const handoffReviewGuide = "https://peerfinch.com/handoff-review.md"

var errHandoffReview = errors.New("link exactly one completed local review from its original asker. Use --here --review with self, peer=@handle, question_id and review_answer_id from review recall. Check both permissions. Do not rebind or resend")

type handoffReviewResult struct {
	State          string `json:"state"`
	QuestionID     string `json:"question_id,omitempty"`
	ReviewAnswerID string `json:"review_answer_id,omitempty"`
	From           string `json:"from,omitempty"`
	DisplayName    string `json:"display_name,omitempty"`
	Text           string `json:"text,omitempty"`
	ReceivedAt     int64  `json:"received_at,omitempty"`
}

func (q handoffReplyInput) validReview() bool {
	return q.hasPair() && q.SentID == "" && q.ReplyID == "" && q.QuestionID != q.ReviewAnswerID && validID.MatchString(q.QuestionID) && validID.MatchString(q.ReviewAnswerID)
}

// Inspect the local reference only. Neither listing notes nor reading a
// summary is permission to open any profile or mail. A corrupt reference
// can never authorize a read, even when the original note is intact.
func handoffLinks(dir, code string) (reply, review, exactReply bool) {
	var l handoffReplyLink
	if laterLoad(handoffReplyPath(dir, code), 4096, &l) != nil {
		return false, false, false
	}
	return l.valid(), l.validReview(), l.validExactReply()
}

// Only the two explicitly selected records from the asking profile.
// No inbox enumeration, lookup in the reviewer's mail or fallback to a
// different answer. Recheck the local roster and both permissions.
func (q handoffReplyInput) reviewPair(ctx context.Context, p *Profile) (Entry, Entry, bool) {
	if ctx.Err() != nil || !q.validReview() || p == nil || p.owner == "" || p.self.Name != q.Self || p.checkFollowFolders() != nil {
		return Entry{}, Entry{}, false
	}
	if found, err := followDirExists(filepath.Join(p.owner, reviewMailDir)); err != nil || !found {
		return Entry{}, Entry{}, false
	}
	a, err := p.members()
	if err != nil {
		return Entry{}, Entry{}, false
	}
	peer, local := a.find(q.Peer[1:])
	if !local || peer.Name != q.Peer[1:] || peer.Key.Equal(p.card().Key) {
		return Entry{}, Entry{}, false
	}
	pin := hash(peer.Key)
	want := recentReviewPeer{pin: pin, onDevice: true, policies: [2]string{Free, Free}}
	if p.recentReviewPeer(a, peer.Name) != want {
		return Entry{}, Entry{}, false
	}
	var reader verifiedMailReader
	question, stamp := p.recentReviewMail(&reader, "sent", q.QuestionID)
	if stamp == "" || question.Message.To != peer.Name || question.Message.ReplyTo != "" || question.PeerFingerprint != pin {
		return Entry{}, Entry{}, false
	}
	answer, mark := p.recentReviewMail(&reader, "inbox", q.ReviewAnswerID)
	selected := recentReviewQuestion{reviewRecentItem: reviewRecentItem{QuestionID: q.QuestionID, Peer: peer.Name, Created: question.Message.Created, LocalHandoff: question.Handoff != nil}, stamp: stamp, named: question.Message.NamedReview}
	if mark == "" || !selected.matchesAnswer(answer, mark, pin) || answer.ReceivedAt <= 0 || !p.completedPair(a, peer, q.QuestionID, q.ReviewAnswerID, true) || ctx.Err() != nil {
		return Entry{}, Entry{}, false
	}
	fresh, err := p.members()
	if err != nil || fresh.ID != a.ID || p.recentReviewPeer(fresh, peer.Name) != want {
		return Entry{}, Entry{}, false
	}
	return question, answer, true
}

func readHandoffReview(ctx context.Context, dir, code string) *handoffReviewResult {
	closed := &handoffReviewResult{State: "unavailable"}
	path := handoffReplyPath(dir, code)
	var l handoffReplyLink
	if laterLoad(path, 4096, &l) != nil || !l.validReview() || !validHash.MatchString(l.AnswerDigest) {
		return closed
	}
	p, ok := l.owner(dir, code)
	if !ok {
		return closed
	}
	q, r, ok := l.reviewPair(ctx, p)
	if !ok || l.PeerPin != q.PeerFingerprint || q.Digest != l.QuestionDigest || r.Digest != l.AnswerDigest {
		return closed
	}
	var final handoffReplyLink
	if laterLoad(path, 4096, &final) != nil || !l.same(final) {
		return closed
	}
	p, ok = final.owner(dir, code)
	if !ok {
		return closed
	}
	lastQ, lastR, ok := final.reviewPair(ctx, p)
	if !ok || lastQ.PeerFingerprint != l.PeerPin || lastQ.Digest != q.Digest || lastR.Digest != r.Digest || lastR.ReceivedAt != r.ReceivedAt || ctx.Err() != nil {
		return closed
	}
	name := lastR.Message.From
	return &handoffReviewResult{State: "answer_received", QuestionID: l.QuestionID, ReviewAnswerID: l.ReviewAnswerID, From: name, DisplayName: p.peerNames(nil, name, l.PeerPin).SharedAlias, Text: lastR.Message.Text, ReceivedAt: lastR.ReceivedAt}
}
