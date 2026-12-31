package main

import (
	"context"
	"errors"
	"slices"
)

var errThreadUse = errors.New("use thread only on history with peer, a saved sent or received ID and optionally next_before from this conversation")

// The index is temporary. A header is only a candidate, never authority to
// show text, count a reply or claim verification of a file revision.
type directThreadRow struct {
	mailRow
	digest string
	check  *checkBinding
}

func (p *Profile) directThread(ctx context.Context, peer, seed, before string) (History, error) {
	if !validID.MatchString(seed) || before != "" && !validID.MatchString(before) {
		return History{}, errThreadUse
	}
	if err := ctx.Err(); err != nil {
		return History{}, err
	}
	pin, err := p.receivedPin(peer)
	if err != nil {
		return History{}, err
	}
	index := make(map[string]directThreadRow)
	parents := make(map[string]string)
	ambiguous := make(map[string]bool)
	var buf mailBuffer
	for _, folder := range []string{"sent", "inbox"} {
		ids, err := p.sentMailIDs(folder)
		if err != nil {
			return History{}, err
		}
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return History{}, err
			}
			if !p.regularMessage(folder, id) {
				continue
			}
			e, _, ok := buf.summary(p, folder, id)
			if !ok || !p.directPair(e, folder, id, peer, pin) {
				continue
			}
			// A repeated ID can hide an edge under either parent. Reject
			// those threads without blocking unrelated work with this peer.
			if _, duplicate := index[id]; duplicate {
				ambiguous[id] = true
				if parent := e.Message.ReplyTo; parent != "" {
					ambiguous[parent] = true
				}
				continue
			}
			index[id] = directThreadRow{e.mailRow(folder), e.Digest, e.Message.Check}
			parents[id] = e.Message.ReplyTo
		}
	}
	links, err := p.localFollowLinks(ctx, pin, index, parents, ambiguous)
	if err != nil {
		return History{}, err
	}
	root, ids, err := threadIDs(ctx, seed, parents)
	if err != nil {
		return History{}, err
	}
	// Only a new question may still await delivery. Earlier questions and
	// their incoming answers must have a verified, completed exchange.
	linked := make(map[string]bool)
	rows := make([]mailRow, 0, len(ids))
	for id := range ids {
		if err := ctx.Err(); err != nil {
			return History{}, err
		}
		if ambiguous[id] {
			return History{}, errThreadLookup
		}
		row := index[id]
		if parent := parents[id]; parent != "" && index[parent].folder == row.folder {
			return History{}, errThreadLookup
		}
		if answer := links[id]; answer != "" {
			question := parents[answer]
			if !p.validFollowLink(pin, id, answer, question, index) {
				return History{}, errThreadLookup
			}
			if _, exists := linked[id]; !exists {
				linked[id] = false
			}
			linked[answer], linked[question] = true, true
		}
		rows = append(rows, row.mailRow)
	}
	if len(linked) > 0 && !p.outsideReviews(ctx, linked) {
		return History{}, errThreadLookup
	}
	slices.SortFunc(rows, mailRow.compare)
	scope := "direct/" + hash(p.card().Key) + "/" + pin
	end := len(rows)
	if before != "" {
		end = slices.IndexFunc(rows, func(r mailRow) bool { return threadCursor(scope, seed, root, r.id) == before })
		if end <= 0 {
			return History{}, errThreadCursor
		}
	}
	start := max(0, end-threadPageSize)
	scopeNotice := " Only saved direct messages connected by explicit replies on this device."
	if len(linked) > 0 {
		scopeNotice = " This discussion includes local follow_up_to links between each new independent question and an earlier answer on this device."
	}
	out := History{
		Source:     Notice + scopeNotice + " Separate messages can exist. Order is local time, not revision order. A newer file may be a different version. Compare filenames and hashes, and confirm which copy to use. For reviews and file checks, verify the original result separately.",
		ThreadRoot: root, ThreadCount: len(ids), Messages: make([]View, 0, end-start),
	}
	if start > 0 {
		out.NextBefore = threadCursor(scope, seed, root, rows[start].id)
	}
	book := p.localNames()
	var reader verifiedMailReader
	// Verify even off-page links before reporting the root, count or cursor.
	// Never retain file byte slices between reads or show unrelated bodies.
	for i, r := range rows {
		if err := ctx.Err(); err != nil {
			return History{}, err
		}
		e, ok := reader.loadRow(p, r)
		parent := parents[r.id]
		if links[r.id] != "" {
			parent = ""
		}
		if completed, needed := linked[r.id]; needed && !p.followPlain(e, completed) {
			return History{}, errThreadLookup
		}
		if !ok || !p.directPair(e, r.folder, r.id, peer, pin) || e.Digest != index[r.id].digest ||
			e.Message.ReplyTo != parent || e.State == "" || r.folder == "sent" && e.State == "received" {
			return History{}, errThreadLookup
		}
		if e.Message.Check != nil {
			// A queued outgoing check has no route until its first delivery.
			pendingRoute := r.folder == "sent" && e.State != "delivered" && e.Route == ""
			if e.Route != "local" && !pendingRoute || parent != "" && !checkReplyMatches(index[parent].check, e.Message.Check) {
				return History{}, errThreadLookup
			}
		}
		if i < start || i >= end {
			continue
		}
		if r.folder == "sent" {
			e.State = p.deliveryState(e)
		}
		v := book.view(p, e)
		v.FollowUpTo = links[r.id]
		if v.ReplyTo != parent {
			return History{}, errThreadLookup
		}
		out.Messages = append(out.Messages, v)
	}
	return p.confirmReceived(peer, pin, out)
}
