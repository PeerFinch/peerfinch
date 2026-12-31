package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"
)

func laterBodyDigest(m Message) string {
	raw, _ := json.Marshal(m)
	return hash(raw)
}

func sameHeader(x, y laterHeader) bool {
	return x.laterLetter == y.laterLetter && bytes.Equal(x.Signature, y.Signature)
}

// Only prune a body identified by a genuine, expired header. A valid
// acknowledgement also makes the temporary body redundant. Never remove
// sent, inbox or receipt files here.
func (p *Profile) pruneLater(a ownerAccount, book *laterIndex) {
	now := time.Now().UnixMilli()
	book.Pending = slices.DeleteFunc(book.Pending, func(h laterHeader) bool {
		from, local := a.find(h.From.Name)
		if !local || !h.verified(from) {
			return false
		}
		to, local := a.find(h.To.Name)
		if !local || localActor(to) != h.To {
			return false
		}
		ack, err := p.laterAck(h, to)
		if err != nil {
			return false
		}
		expired := now-h.Created >= reviewRetention
		if ack || expired {
			_ = os.Remove(p.laterPath(h.id() + ".body"))
		}
		return expired || ack && h.Answer != ""
	})
}

// Reserve a single continuation per original question before publication.
// Retrying after an interruption may only complete the identical letter.
// A different text, recipient or parent cannot take its place.
func (p *Profile) reserveLater(l laterLetter, text, replaces string, origin *followOrigin) (laterHeader, bool, error) {
	var h laterHeader
	first := "after-" + l.Previous
	if l.Answer != "" {
		first = "reply-" + l.Question
	} else if replaces != "" {
		first = "instead-of-" + replaces
	}
	path := filepath.Join(p.path, ".review-"+first+".json")
	err := laterLoad(path, 2048, &h)
	if err == nil {
		if !h.verified(p.card()) {
			return laterHeader{}, false, errLaterData
		}
		l.Created = h.Created
		if l.Answer == "" {
			l.Asked, l.Question = h.Asked, h.Question
		} else {
			l.Answer = h.Answer
		}
		l.Digest = laterBodyDigest(l.message(text))
		if l != h.laterLetter {
			return laterHeader{}, false, errLaterReuse
		}
		if origin != nil {
			nonce, err := p.laterNonce(h.Question)
			if err != nil || nonce == "" || origin.laterID(l, nonce) != h.Question {
				return laterHeader{}, false, errLaterData
			}
		}
		return h, true, nil
	}
	if !os.IsNotExist(err) {
		return h, false, err
	}
	var nonce string
	if origin != nil {
		nonce = randomID()
		l.Question = origin.laterID(l, nonce)
	}
	l.Digest = laterBodyDigest(l.message(text))
	if !l.valid() {
		return h, false, errLaterMissing
	}
	h = laterHeader{l, ed25519.Sign(p.self.Key, l.data("leave"))}
	// Persist the nonce before the reservation. A crash cannot publish
	// any mail without both. Replays never replace missing metadata.
	if origin != nil {
		name := p.laterPath(l.Question + ".origin")
		if _, err := os.Lstat(name); !os.IsNotExist(err) || writeJSON(name, nonce) != nil {
			return laterHeader{}, false, errLaterData
		}
		if err := writeJSON(path, h); err != nil {
			_ = os.Remove(name)
			return laterHeader{}, false, err
		}
		return h, false, nil
	}
	return h, false, writeJSON(path, h)
}

func (p *Profile) saveLaterEntry(h laterHeader, m Message, own bool) (Entry, bool, error) {
	id := h.id()
	var empty Entry
	if !h.matches(m) || validate(m) != nil {
		return empty, false, errLaterData
	}
	folder, pin, state := "inbox", h.From.Pin, "received"
	if own {
		folder, pin, state = "sent", h.To.Pin, "awaiting_receipt"
	}
	e := Entry{Handoff: &h, Message: m, Digest: h.Digest, PeerFingerprint: pin, Route: "local", Replies: true, State: state}
	key := h.markerKey()
	if stamp := p.savedReviewStamp(id); stamp == "" {
		if _, err := os.Lstat(p.file(folder, id)); !os.IsNotExist(err) {
			return empty, false, errLaterData
		}
		if err := p.markReviewMail(id, key); err != nil {
			return empty, false, err
		}
	} else if stamp != reviewStamp(id, key) {
		return empty, false, errLaterData
	}
	path := p.file(folder, id)
	var existing Entry
	err := laterLoad(path, maxReviewInput+4096, &existing)
	if err == nil {
		e.ReceivedAt = existing.ReceivedAt
		x, _ := json.Marshal(e)
		y, _ := json.Marshal(existing)
		if !bytes.Equal(x, y) || !own && existing.ReceivedAt < h.Created {
			return empty, false, errLaterData
		}
		return existing, true, nil
	}
	if !os.IsNotExist(err) {
		return empty, false, err
	}
	if !own {
		e.ReceivedAt = time.Now().UnixMilli()
	}
	return e, false, writeJSON(path, e)
}

func (p *Profile) leaveLetter(ctx context.Context, a ownerAccount, peer Card, book laterIndex, l laterLetter, text string, v laterResult, origin *followOrigin) (laterResult, error) {
	var none laterResult
	if err := os.Mkdir(p.laterPath(""), 0700); err != nil && !os.IsExist(err) {
		return none, err
	}
	if ok, err := followDirExists(p.laterPath("")); err != nil || !ok {
		return none, errLaterData
	}
	p.pruneLater(a, &book)
	h, reused, err := p.reserveLater(l, text, v.Replaces, origin)
	if err != nil {
		return none, err
	}
	v.laterRow = p.laterRow(a, peer, h)
	v.Reused = reused
	ack, err := p.laterAck(h, peer)
	if err != nil {
		return none, err
	}
	if ack {
		e, ok := p.directRecord("sent", h.id(), peer.Name, h.To.Pin)
		if !ok || e.Handoff == nil || !sameHeader(h, *e.Handoff) || p.laterState(e) != "delivered" {
			return none, errLaterData
		}
		if err = p.confirmLaterSent(e); err != nil {
			return none, err
		}
		v.Phase = "question_delivered"
		if h.Answer != "" {
			v.Phase = "answer_delivered"
		}
		return v, nil
	}
	now := time.Now().UnixMilli()
	if now < h.Created || now-h.Created >= reviewRetention || p.isCancelled(h.id()) {
		return none, errLaterMissing
	}
	index := slices.IndexFunc(book.Pending, func(item laterHeader) bool { return item.Question == h.Question })
	// A reply left near the question deadline keeps its own full pickup
	// window. A retry only verifies the original publication. It cannot
	// publish a new reply after the question's deadline.
	if reused && index >= 0 && sameHeader(h, book.Pending[index]) && p.laterPublished(h) {
		saved, ok := p.directRecord("sent", h.id(), peer.Name, h.To.Pin)
		var body Message
		if !ok || saved.Handoff == nil || !sameHeader(h, *saved.Handoff) || p.laterState(saved) != "awaiting_receipt" ||
			laterLoad(p.laterPath(h.id()+".body"), maxReviewInput, &body) != nil || !h.matches(body) {
			return none, errLaterData
		}
		v.Phase = "question_left"
		if h.Answer != "" {
			v.Phase = "answer_left"
		}
		return v, nil
	}
	if now-h.Asked >= reviewRetention {
		return none, errLaterMissing
	}
	// Replacing a received question by its corresponding reply keeps the
	// index bounded. A receiver must first have recorded its own receipt.
	if index >= 0 {
		prior := book.Pending[index]
		if !sameHeader(h, prior) {
			if h.Answer == "" || prior.Answer != "" || !prior.verified(peer) || prior.To != h.From || prior.Previous != h.Previous || prior.PreviousAnswer != h.PreviousAnswer || prior.Created != h.Asked {
				return none, errLaterData
			}
			got, err := p.laterAck(prior, p.card())
			if err != nil || !got {
				return none, errLaterData
			}
		}
		book.Pending[index] = h
	} else {
		if h.Answer != "" {
			return none, errLaterMissing
		}
		if len(book.Pending) >= reviewLimit {
			return none, errReviewFull
		}
		book.Pending = append(book.Pending, h)
	}
	m := h.message(text)
	if _, _, err = p.saveLaterEntry(h, m, true); err != nil {
		return none, err
	}
	if err = ctx.Err(); err != nil {
		return none, err
	}
	if p.isCancelled(h.id()) || time.Now().UnixMilli()-h.Asked >= reviewRetention {
		return none, errLaterMissing
	}
	if err = writeJSON(p.laterPath("pending.json"), book); err != nil {
		return none, err
	}
	bodyPath := p.laterPath(h.id() + ".body")
	var body Message
	if err := laterLoad(bodyPath, maxReviewInput, &body); os.IsNotExist(err) {
		if err = writeJSON(bodyPath, m); err != nil {
			return none, err
		}
	} else if err != nil || !h.matches(body) {
		return none, errLaterData
	}
	v.Phase = "question_left"
	if h.Answer != "" {
		v.Phase = "answer_left"
	}
	return v, nil
}

func (p *Profile) pickLetter(ctx context.Context, a ownerAccount, peer Card, book laterIndex, h laterHeader, v laterResult) (laterResult, error) {
	var none laterResult
	if !h.verified(peer) || h.To != localActor(p.card()) || h.Owner != a.ID || p.laterStopped(h) {
		return none, errLaterMissing
	}
	if h.Answer != "" {
		sent, ok := p.directRecord("sent", h.Question, peer.Name, h.From.Pin)
		q := sent.Handoff
		if !ok || !sameLaterPair(q, &h) || p.laterState(sent) != "delivered" || p.savedReviewStamp(h.Question) != reviewStamp(h.Question, q.markerKey()) {
			return none, errLaterData
		}
		if err := p.confirmLaterSent(sent); err != nil {
			return none, err
		}
	}
	v.laterRow = p.laterRow(a, peer, h)
	var entry Entry
	ack, err := p.laterAck(h, p.card())
	if err != nil {
		return none, err
	}
	if ack {
		got, ok := p.directRecord("inbox", h.id(), peer.Name, h.From.Pin)
		if !ok || got.Handoff == nil || !sameHeader(*got.Handoff, h) || !h.matches(got.Message) || got.Route != "local" || !got.Replies ||
			p.savedReviewStamp(h.id()) != reviewStamp(h.id(), h.markerKey()) {
			return none, errLaterData
		}
		entry, v.Reused = got, true
	} else {
		var m Message
		if err := laterLoad(p.laterPath(h.id()+".body"), maxReviewInput, &m); err != nil || !h.matches(m) {
			return none, errLaterData
		}
		if err = ctx.Err(); err != nil {
			return none, err
		}
		if time.Now().UnixMilli()-h.Created >= reviewRetention || p.laterStopped(h) {
			return none, errLaterMissing
		}
		entry, v.Reused, err = p.saveLaterEntry(h, m, false)
		if err != nil {
			return none, err
		}
		// Do not issue a receipt until the matching inbox record is durable.
		if err = writeJSON(p.laterPath(h.id()+".ack"), ed25519.Sign(p.self.Key, h.data("saved"))); err != nil {
			return none, err
		}
	}
	p.pruneLater(a, &book)
	if err = writeJSON(p.laterPath("pending.json"), book); err != nil {
		return none, err
	}
	m := entry.Message
	mail := &reviewMail{ID: m.ID, Created: m.Created, State: "received", Text: m.Text, ReplyTo: m.ReplyTo}
	if h.Answer != "" {
		v.Phase, v.AnswerMail = "answer_received", mail
	} else {
		v.Phase, v.QuestionMail = "question_received", mail
	}
	return v, nil
}

// An explicit retry after a successful pickup can show only this exact
// previously collected answer, never a second item from the list.
func (p *Profile) pickedAnswer(ctx context.Context, a ownerAccount, q string, v laterResult) (laterResult, error) {
	var none laterResult
	// Resolve the direction and the current permissions before asking the
	// review reader for an answer. A changed policy is not a damaged inbox.
	question, stamp := p.recentReviewMail(&verifiedMailReader{}, "sent", q)
	if stamp == "" || question.Handoff == nil || question.Handoff.Question != q || question.Message.ReplyTo != "" {
		return p.ownLaterReply(a, q, v)
	}
	peer, local := a.find(question.Message.To)
	if !local || !p.defaultPair(a, peer) {
		return none, errLaterScope
	}
	page, err := p.savedReviewPage(ctx, reviewReadInput{Op: "recall", QuestionID: q})
	if err != nil {
		return none, err
	}
	if len(page.Reviews) != 1 || !page.Reviews[0].LocalHandoff || page.Reviews[0].Peer != peer.Name {
		return none, errLaterData
	}
	row := page.Reviews[0]
	unlock, err := p.lockLaterPeer(&Profile{path: memberPath(p.owner, peer.Name)})
	if err != nil {
		return none, err
	}
	defer unlock()
	if !p.defaultPair(a, peer) || p.followIdentity() != nil {
		return none, errLaterScope
	}
	sent, ok := p.directRecord("sent", q, peer.Name, hash(peer.Key))
	if page.answer == nil {
		if !ok || sent.Handoff == nil || sent.Handoff.Question != q {
			return none, errLaterData
		}
		v.laterRow = p.laterRow(a, peer, *sent.Handoff)
		v.Notice = laterNotice
		switch row.State {
		case "awaiting_receipt":
			v.Phase = "question_left"
		case "delivered":
			v.Phase = "waiting_for_answer"
			if time.Now().UnixMilli() >= v.Expires {
				v.Phase = "window_closed"
				v.Notice += " The reply window has ended. There is no answer available for pickup here."
			}
		case "expired":
			v.Phase = "question_expired"
		case "cancelled":
			v.Phase = "question_cancelled"
		default:
			return none, errLaterData
		}
		return v, nil
	}
	entry, ok := p.directRecord("inbox", page.answer.ID, peer.Name, hash(peer.Key))
	if !ok || entry.Handoff == nil {
		return v, nil
	}
	h := *entry.Handoff
	if !sameLaterPair(sent.Handoff, &h) || p.laterState(sent) != "delivered" || !h.verified(peer) || h.Question != q || h.Answer != entry.Message.ID ||
		h.Owner != a.ID || h.To != localActor(p.card()) || !h.matches(entry.Message) || entry.ReceivedAt < h.Created || entry.ReceivedAt-h.Created >= reviewRetention {
		return none, errLaterData
	}
	got, err := p.laterAck(h, p.card())
	if err != nil {
		return none, err
	}
	if !got {
		if _, err := p.laterPrior(ctx, a, peer, h, true); err != nil {
			return none, err
		}
		// A crash can separate the local inbox write and its receipt.
		// This authorized retry acknowledges already saved bytes only.
		// It cannot read any unpublished or expired body from the shelf.
		if err = ctx.Err(); err != nil {
			return none, err
		}
		if err = writeJSON(p.laterPath(h.id()+".ack"), ed25519.Sign(p.self.Key, h.data("saved"))); err != nil {
			return none, err
		}
	}
	if err = p.confirmLaterSent(sent); err != nil {
		return none, err
	}
	v.laterRow = p.laterRow(a, peer, h)
	v.Notice = laterNotice
	v.Reused, v.Phase, v.AnswerMail = true, "answer_received", page.answer
	return v, nil
}

// A mutating command may consolidate this chat's own signed receipt for
// older readers. Read-only queries never edit either profile.
func (p *Profile) confirmLaterSent(e Entry) error {
	if e.Handoff == nil || p.laterState(e) != "delivered" {
		return errLaterData
	}
	if e.State == "delivered" {
		return nil
	}
	e.State = "delivered"
	return writeJSON(p.file("sent", e.Message.ID), e)
}

// Checking a question after this chat responded should identify the
// original reply and its actual receipt instead of prompting a new answer.
func (p *Profile) ownLaterReply(a ownerAccount, q string, v laterResult) (laterResult, error) {
	var none laterResult
	var h laterHeader
	err := laterLoad(filepath.Join(p.path, ".review-reply-"+q+".json"), 2048, &h)
	if os.IsNotExist(err) {
		return v, nil
	}
	if err != nil || h.Owner != a.ID || h.Question != q || h.Answer == "" || !h.verified(p.card()) {
		return none, errLaterData
	}
	peer, local := a.find(h.To.Name)
	if !local || localActor(peer) != h.To || !p.defaultPair(a, peer) {
		return none, errLaterScope
	}
	e, ok := p.directRecord("sent", h.Answer, peer.Name, h.To.Pin)
	if !ok || e.Handoff == nil || !sameHeader(h, *e.Handoff) {
		return none, errLaterData
	}
	v.laterRow = p.laterRow(a, peer, h)
	v.Notice, v.Reused = laterNotice, true
	switch p.laterState(e) {
	case "awaiting_receipt":
		v.Phase = "answer_left"
	case "cancelled":
		v.Phase = "answer_cancelled"
	case "expired":
		v.Phase = "answer_expired"
		if time.Now().UnixMilli() < v.Expires {
			v.Expires = h.Asked + reviewRetention
		}
	case "delivered":
		if err = p.confirmLaterSent(e); err != nil {
			return none, err
		}
		v.Phase = "answer_delivered"
	default:
		return none, errLaterData
	}
	return v, nil
}

// The same lock guards pickup, publication and withdrawal. A withdrawal
// prevents a future pickup. It cannot erase a copy already saved by the
// other chat (for example if its receipt write was interrupted).
func (p *Profile) cancelLater(id string) error {
	if p.owner == "" {
		return errLaterScope
	}
	lock, err := ownerLock(context.Background(), p.owner)
	if err != nil {
		return err
	}
	defer lock.Close()
	e, stamp := p.recentReviewMail(&verifiedMailReader{}, "sent", id)
	h := e.Handoff
	if stamp == "" || h == nil || h.id() != id || !h.verified(p.card()) || !h.matches(e.Message) ||
		stamp != reviewStamp(id, h.markerKey()) || e.State != "awaiting_receipt" {
		return errLaterMissing
	}
	a, err := p.members()
	to, local := a.find(h.To.Name)
	ok, de := followDirExists(p.laterPath(""))
	if err != nil || a.ID != h.Owner || !local || !ok || de != nil {
		return errLaterData
	}
	saved, err := p.laterAck(*h, to)
	if err != nil {
		return err
	}
	if saved {
		return errLaterMissing
	}
	if err = writeJSON(p.file("cancelled", id), true); err != nil {
		return err
	}
	// The marker is authoritative. Keep the sent history and the signed
	// reservation for idempotent retries, remove only the staged copy.
	_ = os.Remove(p.laterPath(id + ".body"))
	return nil
}
