package main

import (
	"context"
	"time"
)

// Use this chat's saved mail first. In either iteration order, the reply
// supersedes its parent. A receipt does not show who read the text.
type laterProgress map[string]followReview

func (p *Profile) addLaterRow(rows laterProgress, e Entry, folder, peer, state string, a ownerAccount) error {
	h := e.Handoff
	now := time.Now().UnixMilli()
	if h == nil || state == "expired" || now-h.Created >= reviewRetention {
		return nil
	}
	card, ok := a.find(peer)
	if !ok || !p.defaultPair(a, card) {
		return nil
	}
	author, dest := p.card(), card
	if folder == "inbox" {
		author, dest = card, author
	}
	if !h.verified(author) || h.Owner != a.ID || h.To != localActor(dest) || !h.matches(e.Message) || e.Route != "local" || !e.Replies ||
		h.Created > now || p.savedReviewStamp(h.id()) != reviewStamp(h.id(), h.markerKey()) {
		return errFollowData
	}
	// A stopped question may already be in this inbox after an interrupted
	// pickup. Keep the local copy without offering an unavailable action.
	if folder == "inbox" && h.Answer == "" && p.laterStopped(*h) {
		return nil
	}
	old := rows[h.Question]
	if old.Peer != "" && (old.Peer != peer || old.Reply != "" && h.Answer != "") {
		return errFollowData
	}
	if old.Reply != "" {
		return nil
	}
	row := followReview{LocalHandoff: true, Peer: peer, Question: h.Question, Reply: h.Answer, Updated: e.mailRow(folder).when, Expires: h.Created + reviewRetention, Next: "review_later"}
	row.Role = "asker"
	if (folder == "inbox") == (h.Answer == "") {
		row.Role = "reviewer"
	}
	part := "question"
	if h.Answer != "" {
		part = "answer"
	}
	switch state {
	case "received":
		row.Phase = part + "_received"
		if h.Answer != "" {
			row.Next = "review_recall"
		} else {
			row.Next = "review_pickup"
		}
	case "delivered":
		row.Phase = part + "_delivered"
		row.Next = "none"
		if h.Answer == "" {
			row.Phase = "waiting_for_answer"
			row.Next = "review_later"
		}
	case "cancelled":
		// Keep the reply ID until the inbox scan is over. Otherwise the
		// original question would reappear after withdrawing an answer.
		row.Phase = "cancelled"
	case "awaiting_receipt":
		row.Phase = part + "_left"
		row.Next = "await_local_pickup"
	default:
		row.Phase = part + "_failed"
		row.Next = "check_delivery"
	}
	rows[h.Question] = row
	return nil
}

// Only the destination's bound chat can discover a waiting handoff here.
// The signed header is not an inbox entry. Never read its body in follow-up.
func (p *Profile) followLater(ctx context.Context, a ownerAccount, scope string, rows laterProgress, v *followResult) error {
	if _, state := inspectChat(""); state != sessionSingle {
		return nil
	}
	book, err := p.laterIndex(a)
	if err != nil {
		return err
	}
	me := localActor(p.card())
	now := time.Now().UnixMilli()
	for _, h := range book.Pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		if h.To != me || scope != "" && h.From.Name != scope || h.Created < v.Since || h.Created > now || now-h.Created >= reviewRetention {
			continue
		}
		from, ok := a.find(h.From.Name)
		if !ok || !h.verified(from) || !p.defaultPair(a, from) || p.laterStopped(h) || !p.laterPublished(h) {
			continue
		}
		ack, err := p.laterAck(h, p.card())
		if err != nil {
			return err
		}
		if ack {
			continue
		}
		row := followReview{LocalHandoff: true, Peer: from.Name, Question: h.Question, Updated: h.Created, Expires: h.Created + reviewRetention, Next: "review_pickup", Role: "reviewer", Phase: "question_ready"}
		if h.Answer != "" {
			row.Role, row.Phase = "asker", "answer_ready"
		}
		rows[h.Question] = row
	}
	if len(rows) == 0 {
		return nil
	}
	fresh, err := p.members()
	if err != nil || fresh.ID != a.ID {
		return errFollowData
	}
	for _, row := range rows {
		if row.Phase == "cancelled" {
			continue
		}
		peer, ok := fresh.find(row.Peer)
		if !ok || !p.defaultPair(fresh, peer) {
			return errBlocked
		}
		v.Reviews = append(v.Reviews, row)
	}
	v.Source += " For local_handoff only, ready means available for approved review pickup. Left means awaiting pickup. No receiver or re-send needed."
	return ctx.Err()
}
