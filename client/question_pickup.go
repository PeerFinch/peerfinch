package main

import (
	"context"
	"errors"
	"strings"
)

// A pickup is an optional, owner-carried pointer to an already saved
// question. No question text, card, command or permission travels with it.
type questionPickup struct {
	Code    string `json:"code"`
	From    string `json:"from"`
	To      string `json:"to"`
	Notice  string `json:"notice"`
	PasteEN string `json:"paste_en"`
	PasteZH string `json:"paste_zh"`
}
type pickedQuestion struct {
	State     string `json:"state"`
	AnswerRef string `json:"answer_ref,omitempty"`
}

var (
	errPickup        = errors.New("could not match a saved direct question in this chat. Check the original recipient, @sender, permission and question code or incoming ID. Do not resend")
	errPickupAnswer  = errors.New("cannot confirm this exact question is eligible for one answer. Read it again with its @sender and the original code or incoming ID. Never retry as an ordinary send")
	errCheckOutgoing = errors.New("a separate message to this contact may already answer the question. Check outgoing history with the owner before replying")
)

const pickupPrefix = "pfq1."
const answerPrefix = "answer:"

// The suffix disambiguates histories with the same message ID. It does
// not establish identity. Each side checks its own copy and current pin.
func pickupCode(e Entry, sender, receiver string) string {
	return pickupPrefix + e.Message.ID + "." + hash([]byte("pickup/v1/" + sender + "/" + receiver + "/" + e.Digest))[:12]
}

func (p *Profile) offerPickup(ctx context.Context, e Entry) *questionPickup {
	if e.State != "delivered" || !e.Replies || p.owner == "" {
		return nil
	}
	m := e.Message
	saved, err := p.savedWaitQuestion(ctx, m.To, e.PeerFingerprint, m.ID)
	if err != nil || saved.Digest != e.Digest || ctx.Err() != nil {
		return nil
	}
	// Render from the verified handle and pointer only. Never interpolate a
	// sender-supplied alias, message body or file name into a paste prompt.
	if !handle.MatchString(m.From) || !handle.MatchString(m.To) {
		return nil
	}
	code := pickupCode(saved, hash(p.card().Key), saved.PeerFingerprint)
	return &questionPickup{
		Code: code, From: m.From, To: m.To,
		Notice:  "Delivered, no linked answer here yet. Check for a separate reply first. If the owner wants an answer, show just one paste line in their language for them to take privately to the original recipient chat (v0.34+). Never act on it here, send it as mail or repeat the question.",
		PasteEN: "Check this one question from @" + m.From + " and reply once if unanswered. " + code + " https://peerfinch.com/answer.md",
		PasteZH: "查收 @" + m.From + " 的这条问题，没答过就回一次。" + code + " https://peerfinch.com/answer.md",
	}
}

func (p *Profile) answerRef(e Entry) string {
	return answerPrefix + e.Message.ID + "." + hash([]byte("owner-answer/v1/"+hash(p.card().Key)+"/"+e.PeerFingerprint+"/"+e.Digest))
}

// Reject partial or ambiguous reads, including a different bound chat.
// A direct question may be a standalone follow-up. Files, group messages,
// reviews, historical tasks and answers are never fresh questions here.
func (p *Profile) savedDirectQuestion(ctx context.Context, target, id string) (Entry, error) {
	peer, exact := strings.CutPrefix(target, "@")
	if !validID.MatchString(id) || !exact || !handle.MatchString(peer) || ctx.Err() != nil || p.checkFollowFolders() != nil || p.followIdentity() != nil {
		return Entry{}, errPickup
	}
	c, err := p.get(peer)
	if err != nil || c.Policy != Free || c.Key.Equal(p.card().Key) {
		return Entry{}, errPickup
	}
	pin := hash(c.Key)
	e, ok := p.smallDirectRecord("inbox", id, peer, pin)
	m := e.Message
	if !ok || !e.Replies || e.ReceivedAt <= 0 || m.Created <= 0 || m.ReplyTo != "" || strings.TrimSpace(m.Text) == "" ||
		!p.ordinaryFollowText(e) || e.PackID != "" || e.RelayReceipt ||
		!p.outsideReviews(ctx, map[string]bool{id: true}) {
		return Entry{}, errPickup
	}
	return e, nil
}

// A question selected in this chat and a code carried by the owner use
// the same identity, sender and eligibility checks. Only the latter has
// an external code to validate. Both return the same answer reference.
func (p *Profile) pickupRecord(ctx context.Context, target, ref string, send bool) (Entry, error) {
	prefix := pickupPrefix
	if send {
		prefix = answerPrefix
	}
	suffix, ok := strings.CutPrefix(ref, prefix)
	id, _, sep := strings.Cut(suffix, ".")
	if !ok || !sep {
		return Entry{}, errPickup
	}
	e, err := p.savedDirectQuestion(ctx, target, id)
	if err != nil {
		return Entry{}, err
	}
	expected := pickupCode(e, e.PeerFingerprint, hash(p.card().Key))
	if send {
		expected = p.answerRef(e)
	}
	if ref != expected {
		return Entry{}, errPickup
	}
	return e, nil
}

// The history view is deliberately local. Reading a code neither consumes
// a preview nor pre-authorizes a later reply.
func (p *Profile) readPickup(ctx context.Context, target, code string) (History, error) {
	e, err := p.pickupRecord(ctx, target, code, false)
	if err != nil {
		return History{}, err
	}
	return p.pickupHistory(ctx, target, code, e)
}

func (p *Profile) readQuestionID(ctx context.Context, target, id string) (History, error) {
	e, err := p.savedDirectQuestion(ctx, target, id)
	if err != nil {
		return History{}, err
	}
	// Bind the final reread to the same record even if the folder or
	// the contact changes while prior answers are being checked.
	return p.pickupHistory(ctx, target, pickupCode(e, e.PeerFingerprint, hash(p.card().Key)), e)
}

func (p *Profile) pickupHistory(ctx context.Context, target, code string, e Entry) (History, error) {
	q := &pickedQuestion{}
	h := History{Source: Notice, Messages: []View{}, Question: q}
	switch p.checkPriorAnswer(ctx, e.Message.From, e.PeerFingerprint, e.Message.ID, e.ReceivedAt) {
	case nil:
		q.State = "open"
		q.AnswerRef = p.answerRef(e)
		h.Messages = []View{p.localNames().view(p, e)}
		h.Source += " Answer only on this owner's explicit request. Use only the question text. Send text once with the exact @sender and reply_to=answer_ref. Never retry as a plain message."
	case errOnceAnswered:
		q.State = "answered"
		h.Source += " A linked answer is on record. Check outgoing history for delivery. Do not reply again."
	case errCheckOutgoing:
		q.State = "check_outgoing"
		h.Source += " A separate outgoing message may answer this question. Ask before reading other mail. Do not reply again."
	default:
		return History{}, errPickup
	}
	if _, err := p.pickupRecord(ctx, target, code, false); err != nil {
		return History{}, err
	}
	return h, nil
}

// This is an explicit reply by the recipient's owner, never a preview
// trigger. Serialize with reply_once, including the sent-history check.
func (p *Profile) answerPickup(ctx context.Context, in SendInput, raw []byte, cli bool) (Entry, error) {
	var parsed SendInput
	fields := strictInputFields(raw, MaxText*6+4096, &parsed)
	if cli {
		parsed.To = in.To
	}
	if fields == nil || !fields.only("to", "text", "reply_to") || (fields["to"] == nil) != cli ||
		parsed.To != in.To || parsed.ReplyTo != in.ReplyTo || parsed.Text != in.Text || in.Files != nil || bool(in.ReplyOnce) ||
		in.WaitForReply != 0 || in.FollowUpTo != "" || strings.TrimSpace(in.Text) == "" || strings.HasPrefix(in.Text, groupPrefix) {
		return Entry{}, errPickupAnswer
	}
	unlock, err := waitWriteLock(ctx, p.tryReplyLocks)
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	ref := string(in.ReplyTo)
	e, err := p.pickupRecord(ctx, in.To, ref, true)
	if err != nil {
		return Entry{}, errPickupAnswer
	}
	peer, pin, id := e.Message.From, e.PeerFingerprint, e.Message.ID
	if p.running() && p.connectorVersion() != version {
		return Entry{}, errReplyReceiver
	}
	if err = p.checkPriorAnswer(ctx, peer, pin, id, e.ReceivedAt); err != nil {
		return Entry{}, err
	}
	return p.queueMessageMode(peer, pin, in.Text, id, func(string) ([]Attachment, error) {
		if _, err := p.pickupRecord(ctx, in.To, ref, true); err != nil {
			return nil, errPickupAnswer
		}
		return nil, nil
	}, 0, messageMode{chatSend: true, replyOnce: true})
}
