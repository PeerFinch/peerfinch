package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

var errWaitQuestion = errors.New("wait_for_reply requires an explicit @handle, plain question text and an integer from 1 to 60")

// Zero means omitted. Explicit zero or null must never silently send.
type waitSeconds int

func (s *waitSeconds) UnmarshalJSON(data []byte) error {
	var v int
	if json.Unmarshal(data, &v) != nil || v < 1 || v > 60 {
		return errWaitQuestion
	}
	*s = waitSeconds(v)
	return nil
}

// Check original names and values before writing. An MCP decoder may
// normalize a number or keep only the last occurrence of a field.
func (in SendInput) validQuestion(data []byte, cli bool) bool {
	var original SendInput
	fields := strictInputFields(data, MaxText*6+4096, &original)
	peer, exact := strings.CutPrefix(in.To, "@")
	return exact && handle.MatchString(peer) && strings.TrimSpace(in.Text) != "" &&
		!bool(in.ReplyOnce) && in.ReplyTo == "" && in.Files == nil &&
		fields != nil && fields.only("text", "wait_for_reply", "to", "follow_up_to") && (fields["to"] == nil) == cli &&
		(cli || original.To == in.To) && original.Text == in.Text &&
		original.WaitForReply == in.WaitForReply && original.FollowUpTo == in.FollowUpTo
}

type replyWait struct {
	Pickup *questionPickup `json:"pickup,omitempty"`
	State  string          `json:"state"`
	Reply  *questionReply  `json:"reply,omitempty"`
}

type questionReply struct {
	Source    string   `json:"source_notice"`
	ID        string   `json:"id"`
	From      string   `json:"from"`
	ReplyTo   string   `json:"reply_to"`
	ReplyRef  string   `json:"reply_ref"`
	Text      string   `json:"text"`
	Filenames []string `json:"filenames,omitempty"`
}

// Sending has already committed. Never turn a failed wait into a send error
// or lose the receipt needed to resume the exact read after a restart.
func (p *Profile) sendResult(ctx context.Context, e Entry, seconds waitSeconds) SendOutput {
	out := p.sendOutput(e)
	if seconds == 0 {
		return out
	}
	w := &replyWait{State: "unavailable"}
	out.ReplyWait = w
	switch {
	case e.State != "delivered":
		w.State = "delivery_unconfirmed"
	case !e.Replies:
		w.State = "unsupported"
	case ctx.Err() != nil:
		w.State = "cancelled"
	case !p.running():
		w.State = "receiver_offline"
	case validHash.MatchString(e.PeerFingerprint):
		h, err := p.awaitPinnedInbox(ctx, out.To, false, "", out.ID, int(seconds), e.PeerFingerprint)
		c, contactErr := p.get(out.To)
		switch {
		case ctx.Err() != nil:
			w.State = "cancelled"
		case !p.running():
			w.State = "receiver_offline"
		case err != nil || contactErr != nil || c.Policy != Free || hash(c.Key) != e.PeerFingerprint:
			// A changed identity or policy cannot authorize this reply.
		case len(h.Messages) == 0:
			w.State = "timeout"
			w.Pickup = p.offerPickup(ctx, e)
		default:
			m := h.Messages[0]
			reply := &questionReply{Source: h.Source + " A chat alert may carry this answer too. Show it once per reply_ref, even when two answers have the same text.", ID: m.ID, ReplyRef: p.previewRef(e.PeerFingerprint, m.ID), From: m.From, ReplyTo: m.ReplyTo, Text: m.Text}
			for _, f := range m.Files {
				reply.Filenames = append(reply.Filenames, f.Name)
			}
			w.State, w.Reply = "received", reply
		}
	}
	return out
}
