package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

var errLaterReply = errors.New("use a single delivered local text answer to this chat's original wait_for_reply question, with the same two local identities and unchanged default permissions. Check both original chats. Do not resend")

// A direct question is never itself a review. Each participant proves its
// own two records. Only the asker has the local wait_for_reply marker.
func (p *Profile) afterReplyOrigin(ctx context.Context, peer Card, answer, review string, asker bool) (*followOrigin, error) {
	chat, state := inspectChat("")
	if state != sessionSingle {
		return nil, errFollowIdentity
	}
	pin := hash(peer.Key)
	folder := "sent"
	if asker {
		folder = "inbox"
	}
	r, ok := p.smallDirectRecord(folder, answer, peer.Name, pin)
	question := r.Message.ReplyTo
	if !ok || !validID.MatchString(question) || question == answer {
		return nil, errLaterReply
	}
	var q Entry
	if asker {
		var err error
		q, err = p.savedWaitQuestion(ctx, peer.Name, pin, question)
		if err != nil {
			return nil, errLaterReply
		}
	} else {
		q, ok = p.smallDirectRecord("inbox", question, peer.Name, pin)
		if !ok {
			return nil, errLaterReply
		}
	}
	sent, received := q, r
	if !asker {
		sent, received = r, q
	}
	if q.Message.ReplyTo != "" || sent.State != "delivered" || sent.ReceivedAt != 0 ||
		received.State != "received" || received.ReceivedAt <= 0 ||
		!p.outsideReviews(ctx, map[string]bool{question: true, answer: true}) {
		return nil, errLaterReply
	}
	for _, e := range []Entry{q, r} {
		if e.Route != "local" || !e.Replies || e.PackID != "" || e.RelayReceipt ||
			e.Message.Created <= 0 || !validReviewText(e.Message.Text, "") || !p.ordinaryFollowText(e) {
			return nil, errLaterReply
		}
		for _, dir := range []string{"outbox", "pending", "decisions", "cancelled"} {
			if _, err := os.Lstat(p.file(dir, e.Message.ID)); !os.IsNotExist(err) {
				return nil, errLaterReply
			}
		}
	}
	if !p.onlyLaterReply(ctx, folder, question, answer, review) || p.followIdentity() != nil {
		return nil, errLaterReply
	}
	if now, kind := inspectChat(""); kind != sessionSingle || now.digest() != chat.digest() {
		return nil, errFollowIdentity
	}
	return &followOrigin{answer, question, r.Digest, q.Digest}, nil
}

// Include every linked answer, even files or a queued second answer on B.
// Project unrelated headers only. An incomplete scan cannot prove uniqueness.
func (p *Profile) onlyLaterReply(ctx context.Context, folder, question, answer, review string) bool {
	dir := filepath.Join(p.path, folder)
	before, err := os.Lstat(dir)
	if err != nil || !before.IsDir() {
		return false
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	found := false
	var buf mailBuffer
	for _, file := range files {
		if ctx.Err() != nil {
			return false
		}
		id, jsonFile := strings.CutSuffix(file.Name(), ".json")
		if !jsonFile || !validID.MatchString(id) {
			continue
		}
		if !file.Type().IsRegular() {
			return false
		}
		e, _, ok := buf.summary(p, folder, id)
		if !ok {
			return false
		}
		// An answer already sent by another route cannot be replaced
		// with a second answer to this local review.
		if folder == "sent" && review != "" && e.Message.ReplyTo == review &&
			(e.Handoff == nil || e.Handoff.Question != review || e.Handoff.Answer != id || !e.Handoff.verified(p.card())) {
			return false
		}
		if e.Message.ReplyTo == question {
			if id != answer {
				return false
			}
			found = true
		}
	}
	after, err := os.Lstat(dir)
	return found && err == nil && os.SameFile(before, after) && before.ModTime().Equal(after.ModTime()) && ctx.Err() == nil
}

// Preserve the signed v1 envelope and the complete random nonce. The new
// question ID binds both ordinary messages without publishing their words
// or digests. The answer carries the same question ID in the reverse direction.
func (origin *followOrigin) laterID(l laterLetter, nonce string) string {
	from, to := l.From, l.To
	if l.Answer != "" {
		from, to = to, from
	}
	raw, _ := json.Marshal([]any{"PeerFinch local review after reply v1", nonce, l.Owner, from, to,
		l.Asked, origin.question, origin.questionDigest, origin.answer, origin.answerDigest})
	return hash(raw)[:32]
}

// The nonce contains no mail. Like the signed reservation, it stays for
// retries and verification after cancellation, expiry or a lost receipt.
func (p *Profile) laterNonce(id string) (string, error) {
	if !validID.MatchString(id) {
		return "", errLaterData
	}
	var nonce string
	err := laterLoad(p.laterPath(id+".origin"), 34, &nonce)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil || !validID.MatchString(nonce) {
		return "", errLaterData
	}
	return nonce, nil
}

// Never reinterpret a failed formal review as ordinary mail. Only a signed
// header whose ID matches both of this participant's records can use the
// new path. Missing evidence on either path fails before opening a body.
func (p *Profile) laterPrior(ctx context.Context, a ownerAccount, peer Card, h laterHeader, asker bool) (*followOrigin, error) {
	nonce, err := p.laterNonce(h.Question)
	if err != nil {
		return nil, err
	}
	if nonce == "" {
		if !p.completedPair(a, peer, h.Previous, h.PreviousAnswer, asker) {
			return nil, errLaterScope
		}
		return nil, nil
	}
	origin, err := p.afterReplyOrigin(ctx, peer, h.PreviousAnswer, h.Question, asker)
	if err != nil || origin.question != h.Previous || origin.laterID(h.laterLetter, nonce) != h.Question {
		return nil, errLaterReply
	}
	return origin, nil
}
