package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// A handoff is an explicit, private *local* exchange. No listener, outbox,
// invitation book, account upload or notification can deliver it. Each chat
// writes only its own mail. Plaintext in transit is confined to the same
// private OS account as the two plaintext histories.
const laterDir = ".review-later-v1"

var (
	errLaterInput   = errors.New("use this bound chat's review leave, pickup or respond with owner approval. See peerfinch help")
	errLaterScope   = errors.New("return to both original local chats with their unchanged default contact permissions. Do not reset a policy or send another copy")
	errLaterMissing = errors.New("this local handoff is not available. Check the original chat, question and pickup deadline")
	errLaterData    = errors.New("the saved local handoff could not be verified. Do not repeat the send")
	errLaterReuse   = errors.New("a different follow-up already exists for that question. Check the existing handoff first")
)

type laterLetter struct {
	Owner          string    `json:"owner"`
	From           chatOwner `json:"from"`
	To             chatOwner `json:"to"`
	Previous       string    `json:"previous_question_id"`
	PreviousAnswer string    `json:"previous_answer_id"`
	Question       string    `json:"question_id"`
	Answer         string    `json:"answer_id,omitempty"`
	Created        int64     `json:"created"`
	Asked          int64     `json:"asked"`
	Digest         string    `json:"digest"`
}
type laterHeader struct {
	laterLetter
	Signature []byte `json:"signature"`
}

func (l laterLetter) id() string {
	if l.Answer != "" {
		return l.Answer
	}
	return l.Question
}
func (l laterLetter) data(role string) []byte {
	raw, _ := json.Marshal(l)
	return append([]byte("PeerFinch local review v1\n"+role+"\n"), raw...)
}
func (l laterLetter) valid() bool {
	if !validID.MatchString(l.Owner) || !handle.MatchString(l.From.Name) || !handle.MatchString(l.To.Name) ||
		l.From.Name == l.To.Name || !validHash.MatchString(l.From.Pin) || !validHash.MatchString(l.To.Pin) || l.From.Pin == l.To.Pin ||
		l.Asked <= 0 || l.Created < l.Asked || l.Created-l.Asked >= reviewRetention || !validHash.MatchString(l.Digest) ||
		l.Answer == "" && l.Created != l.Asked {
		return false
	}
	seen := map[string]bool{}
	ids := []string{l.Question, l.Previous, l.PreviousAnswer}
	if l.Answer != "" {
		ids = append(ids, l.Answer)
	}
	for _, id := range ids {
		if !validID.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func localActor(c Card) chatOwner { return chatOwner{Name: c.Name, Pin: hash(c.Key)} }

func (l laterHeader) verified(c Card) bool {
	return l.valid() && len(c.Key) == ed25519.PublicKeySize && localActor(c) == l.From &&
		ed25519.Verify(c.Key, l.data("leave"), l.Signature)
}
func (l laterLetter) message(text string) Message {
	m := Message{ID: l.id(), From: l.From.Name, To: l.To.Name, Text: text, Created: l.Created, NamedReview: true}
	if l.Answer != "" {
		m.ReplyTo = l.Question
	}
	return m
}
func (l laterLetter) matches(m Message) bool {
	if !validReviewText(m.Text, "") {
		return false
	}
	expected, _ := json.Marshal(l.message(m.Text))
	actual, _ := json.Marshal(m)
	return bytes.Equal(actual, expected) && hash(expected) == l.Digest
}
func (l laterLetter) markerKey() string {
	key := namedReviewKey(l.Question)
	if l.Answer != "" {
		key = reviewStamp(l.Question, key)
	}
	return key
}

// The index contains signed addresses and IDs, never anyone's words.
// One 24h window per direction. Only the destination reads a selected body.
// An inbox write must precede a receipt. Keep the tiny receipt, not a third
// copy of the text, after pickup.
type laterIndex struct {
	Owner   string        `json:"owner"`
	Pending []laterHeader `json:"pending"`
}

func (p *Profile) laterPath(name string) string {
	return filepath.Join(p.owner, laterDir, name)
}
func laterLoad(path string, maxSize int64, value any) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return os.ErrNotExist
	}
	if err != nil || !info.Mode().IsRegular() || !privateAccountDir(info) || info.Size() > maxSize {
		return errLaterData
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, value) != nil {
		return errLaterData
	}
	raw, err := json.Marshal(value)
	if err != nil || !bytes.Equal(raw, data) {
		return errLaterData
	}
	return nil
}
func (p *Profile) laterIndex(a ownerAccount) (laterIndex, error) {
	empty := laterIndex{Owner: a.ID}
	ok, err := followDirExists(p.laterPath(""))
	if err != nil {
		return empty, errLaterData
	}
	if !ok {
		return empty, nil
	}
	var book laterIndex
	err = laterLoad(p.laterPath("pending.json"), reviewLimit*1536, &book)
	if os.IsNotExist(err) {
		return empty, nil
	}
	if err != nil || book.Owner != a.ID || len(book.Pending) > reviewLimit {
		return empty, errLaterData
	}
	seen := map[string]bool{}
	for _, h := range book.Pending {
		if h.Owner != a.ID || !h.valid() || seen[h.Question] || seen[h.id()] {
			return empty, errLaterData
		}
		seen[h.Question], seen[h.id()] = true, true
	}
	return book, nil
}

func (p *Profile) laterAck(h laterHeader, peer Card) (bool, error) {
	if !h.valid() || localActor(peer) != h.To || len(peer.Key) != ed25519.PublicKeySize {
		return false, errLaterData
	}
	var sig []byte
	err := laterLoad(p.laterPath(h.id()+".ack"), 256, &sig)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil || !ed25519.Verify(peer.Key, h.data("saved"), sig) {
		return false, errLaterData
	}
	return true, nil
}

// Progress queries have no side effects. In particular, a pending index
// item or a local cancellation cannot stand in for the peer's signature.
func (p *Profile) laterState(e Entry) string {
	h := e.Handoff
	if h == nil || p.owner == "" || (e.State != "awaiting_receipt" && e.State != "delivered") || e.Foreground || e.Historical || !e.Replies ||
		e.Route != "local" || e.PeerFingerprint != h.To.Pin || e.Digest != h.Digest ||
		!h.verified(p.card()) || !h.matches(e.Message) {
		return "interrupted"
	}
	a, err := p.members()
	peer, local := a.find(h.To.Name)
	ok, de := followDirExists(p.laterPath(""))
	if err != nil || a.ID != h.Owner || !local || !ok || de != nil {
		return "interrupted"
	}
	saved, err := p.laterAck(*h, peer)
	if err != nil {
		return "interrupted"
	}
	if saved {
		return "delivered"
	}
	if e.State == "delivered" {
		return "interrupted"
	}
	if p.isCancelled(h.id()) {
		return "cancelled"
	}
	if !p.defaultPair(a, peer) {
		return "interrupted"
	}
	now := time.Now().UnixMilli()
	if now-h.Created >= reviewRetention {
		return "expired"
	}
	published, err := p.laterPresence(*h)
	if err != nil {
		return "interrupted"
	}
	// Only a published reply earns its own 24-hour pickup window.
	if !published && now-h.Asked >= reviewRetention {
		return "expired"
	}
	book, err := p.laterIndex(a)
	if err == nil && published && slices.ContainsFunc(book.Pending, func(active laterHeader) bool {
		return active.laterLetter == h.laterLetter && bytes.Equal(active.Signature, h.Signature)
	}) {
		return "awaiting_receipt"
	}
	return "interrupted"
}

// Publication may be interrupted after the index update. A recipient
// cannot select a missing body. Checking presence never reads its text.
func (p *Profile) laterPublished(h laterHeader) bool {
	published, _ := p.laterPresence(h)
	return published
}
func (p *Profile) laterPresence(h laterHeader) (bool, error) {
	if !h.valid() {
		return false, errLaterData
	}
	for _, suffix := range []string{".ack", ".body"} {
		info, err := os.Lstat(p.laterPath(h.id() + suffix))
		if err == nil {
			if !info.Mode().IsRegular() || !privateAccountDir(info) || info.Size() > maxReviewInput {
				return false, errLaterData
			}
			return true, nil
		}
		if !os.IsNotExist(err) {
			return false, errLaterData
		}
	}
	return false, nil
}
