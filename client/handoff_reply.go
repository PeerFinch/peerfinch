package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const handoffReplyGuide = "https://peerfinch.com/handoff-reply.md"

var errHandoffReply = errors.New("link one delivered ordinary text with --here --reply in a chat bound to its sender. Use self, peer=@handle and sent_id. Check the exact message and current permission. Never rejoin or resend")

type handoffReplyInput struct {
	Self           string `json:"self"`
	Peer           string `json:"peer"`
	SentID         string `json:"sent_id"`
	ReplyID        string `json:"reply_id,omitempty"`
	QuestionID     string `json:"question_id,omitempty"`
	ReviewAnswerID string `json:"review_answer_id,omitempty"`
}

func (q handoffReplyInput) hasPair() bool {
	peer, ok := strings.CutPrefix(q.Peer, "@")
	return ok && handle.MatchString(q.Self) && handle.MatchString(peer) && peer != q.Self
}

func (q handoffReplyInput) valid() bool {
	return q.hasPair() && validID.MatchString(q.SentID) && q.ReplyID == "" && q.QuestionID == "" && q.ReviewAnswerID == ""
}

// A separate local reference keeps the v0.35 note and its folder index
// readable by older clients. There is no message text, attachment data,
// retrievable chat ID, token, or permission to send in this reference.
type handoffReplyLink struct {
	handoffReplyInput
	Chat           string `json:"chat"`
	PeerPin        string `json:"peer_pin"`
	QuestionDigest string `json:"question_digest"`
	AnswerDigest   string `json:"answer_digest,omitempty"`
	Policy         string `json:"policy,omitempty"`
	ReceivedAt     int64  `json:"received_at,omitempty"`
	Signature      []byte `json:"signature"`
}

type handoffReplyResult struct {
	From        string `json:"from,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	State       string `json:"state"`
	SentID      string `json:"sent_id,omitempty"`
	ID          string `json:"id,omitempty"`
	Text        string `json:"text,omitempty"`
	ReceivedAt  int64  `json:"received_at,omitempty"`
}

func handoffReplyPath(dir, code string) string {
	return filepath.Join(dir, "reply-"+hash([]byte("PeerFinch local handoff reply path v1\n"+code))+".json")
}

func hasHandoffReply(dir, code string) bool {
	_, err := os.Lstat(handoffReplyPath(dir, code))
	return !os.IsNotExist(err)
}

func removeHandoffReply(dir, code string) error {
	path := handoffReplyPath(dir, code)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errHandoffStore
	}
	return os.Remove(path)
}

func (l handoffReplyLink) statement(code string, r handoffRecord) []byte {
	// Appending a report preserves the exact original note and selection.
	r.Reports = nil
	l.Signature = nil
	raw, _ := json.Marshal(l)
	kind := "reply"
	if l.ReviewAnswerID != "" {
		kind = "review"
	} else if l.ReplyID != "" {
		kind = "exact-reply"
	}
	return append([]byte("PeerFinch local handoff "+kind+" v1\n"+r.digest(code)+"\n"), raw...)
}

// Only an explicit handle and a delivered ordinary message from this
// named profile can be selected. Never use a rank, title or cached alias.
func (q handoffReplyInput) question(ctx context.Context, p *Profile) (Entry, bool) {
	if ctx.Err() != nil || p == nil || p.owner == "" || p.self.Name != q.Self || !q.valid() || p.checkFollowFolders() != nil {
		return Entry{}, false
	}
	peer := q.Peer[1:]
	c, err := p.get(peer)
	if err != nil || c.Policy != Free || c.Key.Equal(p.card().Key) {
		return Entry{}, false
	}
	e, ok := p.smallDirectRecord("sent", q.SentID, peer, hash(c.Key))
	if !ok || !p.followPlain(e, true) || !p.ordinaryFollowText(e) || e.Message.Created <= 0 || e.PackID != "" || e.RelayReceipt ||
		!p.outsideReviews(ctx, map[string]bool{q.SentID: true}) {
		return Entry{}, false
	}
	return e, true
}

func saveHandoffReply(ctx context.Context, dir, code string, rec handoffRecord, q handoffReplyInput) error {
	invalid := errHandoffReply
	if q.validReview() {
		invalid = errHandoffReview
	} else if q.validExactReply() {
		invalid = errHandoffExactReply
	}
	t, s := inspectChat("")
	if s != sessionSingle || !rec.Here {
		return invalid
	}
	p, err := t.identity()
	if err != nil || p == nil || p.self.Name != q.Self || p.followIdentity() != nil {
		return invalid
	}
	link := handoffReplyLink{handoffReplyInput: q, Chat: t.digest()}
	if q.validReview() {
		question, answer, ok := q.reviewPair(ctx, p)
		if !ok {
			return invalid
		}
		link.QuestionDigest, link.AnswerDigest, link.PeerPin = question.Digest, answer.Digest, question.PeerFingerprint
	} else if q.validExactReply() {
		question, answer, policy, ok := link.exactReplyPair(ctx, p)
		if !ok {
			return invalid
		}
		link.QuestionDigest, link.AnswerDigest, link.PeerPin = question.Digest, answer.Digest, question.PeerFingerprint
		link.Policy, link.ReceivedAt = policy, answer.ReceivedAt
	} else {
		e, ok := q.question(ctx, p)
		if !ok {
			return invalid
		}
		link.QuestionDigest, link.PeerPin = e.Digest, e.PeerFingerprint
	}
	if p.followIdentity() != nil || ctx.Err() != nil {
		return invalid
	}
	link.Signature = ed25519.Sign(p.self.Key, link.statement(code, rec))
	if err := writeJSON(handoffReplyPath(dir, code), link); err != nil {
		return errHandoffStore
	}
	return nil
}

// The new host must identify exactly one chat. Reusing an existing,
// unrelated binding is refused. An unbound reader stays unbound. No
// changes to its profile, alerts, receiving or directory are needed.
func (l handoffReplyLink) owner(dir, code string) (*Profile, bool) {
	t, s := inspectChat("")
	if s != sessionSingle || !validHash.MatchString(l.PeerPin) || !validHash.MatchString(l.QuestionDigest) {
		return nil, false
	}
	current, err := t.identity()
	if err != nil || current != nil && current.self.Name != l.Self {
		return nil, false
	}
	now := time.Now().UnixMilli()
	r, err := readHandoff(dir, code, now)
	if err != nil || !r.Here || now >= r.Expires {
		return nil, false
	}
	_, workspace, err := handoffFolder()
	if err != nil || r.Workspace != workspace {
		return nil, false
	}
	p, _, err := loadChatBinding(l.Chat)
	if err != nil || p == nil || p.self.Name != l.Self || current != nil && !p.card().Key.Equal(current.card().Key) ||
		!ed25519.Verify(p.card().Key, l.statement(code, r), l.Signature) {
		return nil, false
	}
	return p, true
}

func (l handoffReplyLink) verify(ctx context.Context, dir, code string) (*Profile, bool) {
	if !l.valid() || l.AnswerDigest != "" {
		return nil, false
	}
	p, ok := l.owner(dir, code)
	if !ok {
		return nil, false
	}
	e, ok := l.question(ctx, p)
	return p, ok && e.PeerFingerprint == l.PeerPin && e.Digest == l.QuestionDigest
}

// Ignore unrelated mail without decoding the whole mailbox or large
// attachments. A legacy JSON record may escape the ASCII parent ID.
// A match is only a hint. The saved record is always verified separately.
type handoffReplyScan []byte

// A zero entry is a definite skip. A failed read or invalid JSON can
// conceal a newer reply, so never present the previous one as current.
func (b *handoffReplyScan) candidate(path string, parent []byte) (Entry, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return Entry{}, errSentFolder
	}
	if st.Size() > maxDirectRecord {
		return Entry{}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return Entry{}, errSentFolder
	}
	if int64(cap(*b)) < st.Size() {
		*b = make([]byte, max(4096, st.Size()))
	}
	raw := (*b)[:st.Size()]
	plain, err := readHandoffText(f, raw)
	f.Close()
	if err != nil {
		return Entry{}, errSentFolder
	}
	if !plain {
		return Entry{}, nil
	}
	if len(parent) > 0 && !bytes.Contains(raw, parent) && !bytes.Contains(raw, []byte("\\u00")) {
		if !json.Valid(raw) {
			return Entry{}, errSentFolder
		}
		return Entry{}, nil
	}
	// Project noncanonical attachment objects too. Whitespace, order or
	// an unfamiliar file encoding must not expose a caption as a reply.
	var h struct {
		Entry
		Mail struct {
			Message
			Files []struct{} `json:"files"`
		} `json:"message"`
	}
	if json.Unmarshal(raw, &h) != nil {
		return Entry{}, errSentFolder
	}
	if len(h.Mail.Files) != 0 {
		return Entry{}, nil
	}
	h.Entry.Message = h.Mail.Message
	return h.Entry, nil
}

// Stop at the first canonical attachment object, even across blocks.
// An empty files array in a legacy record still allows an ordinary reply.
func readHandoffText(r io.Reader, raw []byte) (bool, error) {
	const files = ",\"files\":[{"
	for off := 0; off < len(raw); {
		end := min(off+4096, len(raw))
		if _, err := io.ReadFull(r, raw[off:end]); err != nil {
			return false, err
		}
		if bytes.Contains(raw[max(0, off-len(files)+1):end], []byte(files)) {
			return false, nil
		}
		off = end
	}
	return true, nil
}

// Select by the receiver's saved ordering, never a timestamp supplied by
// the peer. Projected headers are candidates only. Exclude files and
// their captions, tasks, formal reviews, forwarded mail and other threads.
func (l handoffReplyLink) latest(ctx context.Context, p *Profile) (Entry, bool) {
	ids, err := p.sentMailIDs("inbox")
	if err != nil {
		return Entry{}, false
	}
	peer := l.Peer[1:]
	var buf handoffReplyScan
	parent := []byte(l.SentID)
	var best Entry
	for _, id := range ids {
		if ctx.Err() != nil {
			return Entry{}, false
		}
		if !validID.MatchString(id) {
			continue
		}
		h, err := buf.candidate(p.file("inbox", id), parent)
		if err != nil {
			return Entry{}, false
		}
		if h.Message.ReplyTo != l.SentID || !p.directPair(h, "inbox", id, peer, l.PeerPin) {
			continue
		}
		e, ok := p.smallDirectRecord("inbox", id, peer, l.PeerPin)
		if !ok || e.Message.ReplyTo != l.SentID || e.ReceivedAt <= 0 || e.Message.Created <= 0 {
			return Entry{}, false
		}
		if e.PackID != "" || e.RelayReceipt || !p.followPlain(e, true) || !p.ordinaryFollowText(e) {
			continue
		}
		if e.mailRow("inbox").compare(best.mailRow("inbox")) > 0 {
			best = e
		}
	}
	return best, true
}

func readHandoffReply(ctx context.Context, dir, code string) *handoffReplyResult {
	closed := &handoffReplyResult{State: "unavailable"}
	path := handoffReplyPath(dir, code)
	var l handoffReplyLink
	if laterLoad(path, 4096, &l) != nil {
		return closed
	}
	p, ok := l.verify(ctx, dir, code)
	if !ok {
		return closed
	}
	e, ok := l.latest(ctx, p)
	if !ok {
		return closed
	}
	var final handoffReplyLink
	if laterLoad(path, 4096, &final) != nil || !l.same(final) {
		return closed
	}
	p, ok = final.verify(ctx, dir, code)
	if !ok || ctx.Err() != nil {
		return closed
	}
	if e.Message.ID == "" {
		return &handoffReplyResult{State: "no_saved_reply", SentID: l.SentID}
	}
	id := e.Message.ID
	last, ok := p.smallDirectRecord("inbox", id, l.Peer[1:], l.PeerPin)
	if !ok || last.Digest != e.Digest || last.ReceivedAt != e.ReceivedAt || last.Message.ReplyTo != l.SentID ||
		!p.followPlain(last, true) || !p.ordinaryFollowText(last) || last.PackID != "" || last.RelayReceipt ||
		!p.outsideReviews(ctx, map[string]bool{id: true}) || ctx.Err() != nil {
		return closed
	}
	sender := last.Message.From
	// A project note can be opened from an unbound chat. Never pass
	// this profile's private address book to the next model.
	label := p.peerNames(nil, sender, l.PeerPin).SharedAlias
	return &handoffReplyResult{State: "received", SentID: l.SentID, ID: id, From: sender, DisplayName: label, Text: last.Message.Text, ReceivedAt: last.ReceivedAt}
}

func (l handoffReplyLink) same(other handoffReplyLink) bool {
	return l.handoffReplyInput == other.handoffReplyInput && l.Chat == other.Chat && l.PeerPin == other.PeerPin &&
		l.QuestionDigest == other.QuestionDigest && l.AnswerDigest == other.AnswerDigest &&
		l.Policy == other.Policy && l.ReceivedAt == other.ReceivedAt && bytes.Equal(l.Signature, other.Signature)
}
