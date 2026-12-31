package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type followPair struct {
	pin      string
	local    checkPair
	activity followContact
}

type followKey struct {
	peer, id string
	asking   bool
}
type followPart struct {
	id       string
	binding  checkBinding
	delivery string
	updated  int64
}
type followExchange struct{ question, answer followPart }

// Use role, peer and ID together. Two agents may exchange the same words
// or switch sides, and a bare ID is not a cross-contact identifier.
func (exchanges followExchanges) collect(pair checkPair, e Entry, folder, state string) error {
	m := e.Message
	original, ok := pair.original(m.Check.Pair)
	question := m.ReplyTo == ""
	if !ok || (folder == "sent") != (original.asking == question) || folder == "inbox" && e.Route != "local" {
		return errFollowData
	}
	id := m.ID
	if !question {
		id = m.ReplyTo
	}
	key := followKey{pair.peer, id, original.asking}
	x := exchanges[key]
	dst := &x.question
	if !question {
		dst = &x.answer
	}
	if dst.id != "" {
		return errFollowData
	}
	*dst = followPart{m.ID, *m.Check, state, e.mailRow(folder).when}
	exchanges[key] = x
	return nil
}

type followExchanges map[followKey]followExchange

func (exchanges followExchanges) appendTo(v *followResult) error {
	for key, x := range exchanges {
		q, a := x.question, x.answer
		if q.id == "" || a.id != "" && (q.binding.Pair != a.binding.Pair || a.binding.Verdict != "unverified" && q.binding.Version != a.binding.Version) {
			return errFollowData
		}
		when := max(q.updated, a.updated)
		if when < v.Since {
			continue
		}
		row := followCheck{ID: q.id, Peer: key.peer, Role: "reviewer", State: "pending", Next: "review_scope", Reply: a.id, Updated: when}
		if key.asking {
			row.Role = "asker"
			row.Delivery = q.delivery
			row.Next = "wait"
		}
		if a.id != "" {
			row.State = "answered"
			row.Next = "none"
			if key.asking {
				row.Next = "check_result"
			} else {
				row.Delivery = a.delivery
			}
		}
		if row.Delivery != "" && row.Delivery != "delivered" && !(key.asking && a.id != "") {
			row.State = row.Delivery
			row.Next = "check_delivery"
			if row.Delivery == "awaiting_owner" {
				row.Next = "review_approval"
			}
		}
		v.Checks = append(v.Checks, row)
	}
	return nil
}

func (p *Profile) followState(e Entry) (string, error) {
	if e.State == "received" && e.Message.To == p.self.Name || e.State == "delivered" && e.Handoff == nil {
		return e.State, nil
	}
	id := e.Message.ID
	// A read should never create an approval, follow a redirect to one,
	// or imply automatic recovery after an interrupted local write.
	for _, folder := range []string{"pending", "outbox", "decisions", "cancelled"} {
		info, err := os.Lstat(p.file(folder, id))
		if !os.IsNotExist(err) && (err != nil || !info.Mode().IsRegular()) {
			return "", errFollowData
		}
	}
	state, err := p.readDeliveryState(e)
	if err != nil {
		return "", err
	}
	switch state {
	case "cancelled", "interrupted", "expired", "delivered", "refused":
		return state, nil
	case "queued", "awaiting_owner", "awaiting_peer", "awaiting_receipt", "awaiting_peer_upgrade", "awaiting_storage",
		"awaiting_relay", "awaiting_relay_permission", "awaiting_relay_retry", "awaiting_relay_update", "awaiting_top_up":
	default:
		return "", errFollowData
	}
	if observed := p.checkQueueState(e); observed != "" {
		return observed, nil
	}
	return state, nil
}

// Stopping retries cannot withdraw an in-flight message. Keep an independently
// verified reply without claiming a receipt or counting an unsent draft.
func (e Entry) canHaveFollowReplies(state string) bool {
	return state == "delivered" || state == "awaiting_receipt" ||
		e.State == "awaiting_receipt" && (state == "cancelled" || state == "interrupted")
}

func (r *followContact) record(e Entry, folder, state string) {
	row := e.mailRow(folder)
	if folder == "inbox" {
		r.Received++
		if row.compare(r.in) > 0 {
			r.in = row
			r.LastReceived = row.id
		}
	} else if state == "delivered" {
		r.Sent++
		if row.compare(r.out) > 0 {
			r.out = row
			r.LastSent = row.id
		}
	} else if state == "cancelled" || state == "expired" || state == "interrupted" || state == "refused" {
		r.Stopped++
	} else {
		r.Unconfirmed++
	}
	r.Updated = max(r.Updated, row.when)
}

func (p *Profile) followMail(ctx context.Context, a ownerAccount, scope string, v *followResult, changes *followMemberships) (map[string]Contact, error) {
	active := map[string]Contact{}
	pairs := map[string]*followPair{}
	checks := followExchanges{}
	later := laterProgress{}
	var buf mailBuffer
	var reader verifiedMailReader
	var endpointHint string
	var asked questionIndex
	if v.Questions != nil {
		asked = make(questionIndex)
	}
	// Collect only the verified, in-window replies. A single pass over sent
	// then verifies each referenced parent once, even for many replies.
	replies := map[followLinkKey]*followLinks{}
	for _, folder := range []string{"inbox", "sent"} {
		ids, err := p.sentMailIDs(folder)
		if err != nil {
			return nil, err
		}
		if folder == "inbox" {
			// Keep only the IDs actually scanned, reusing the listing.
			changes.inbox = ids[:0]
		} else if asked != nil {
			exists, err := followDirExists(filepath.Join(p.path, questionFolder))
			if err != nil {
				return nil, errFollowData
			}
			if !exists {
				asked = nil
			}
		}
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !p.regularMessage(folder, id) {
				continue
			}
			header, files, ok := buf.summary(p, folder, id)
			if !ok {
				return nil, errFollowData
			}
			name := header.Message.To
			if folder == "inbox" {
				name = header.Message.From
				changes.inbox = append(changes.inbox, id)
				changes.observe(header, p.self.Name, files)
			}
			if scope != "" && name != scope || header.Historical || strings.HasPrefix(header.Message.Text, groupPrefix) {
				continue
			}
			pair, known := pairs[name]
			if !known {
				c, err := p.getFor(a, name)
				if err == nil && c.Policy != Blocked {
					pair = &followPair{pin: hash(c.Key), activity: followContact{Peer: name}}
					active[name] = c
				}
				pairs[name] = pair
			}
			if pair == nil || !p.directPair(header, folder, id, name, pair.pin) {
				continue
			}
			var linked *followLinks
			if folder == "sent" {
				linked = replies[followLinkKey{name, id}]
			}
			earlier := header.Message.Check == nil && header.mailRow(folder).when < v.Since
			if earlier && (linked == nil || !files && linked.text.count == 0 || header.State != "delivered" && header.State != "awaiting_receipt") {
				if folder == "inbox" {
					asked.observe(header, true)
				}
				continue
			}
			e, ok := reader.read(p, folder, id)
			if !ok || !p.directPair(e, folder, id, name, pair.pin) || e.Digest != header.Digest || e.mailRow(folder) != header.mailRow(folder) {
				return nil, errFollowData
			}
			if folder == "inbox" {
				asked.observe(e, false)
			}
			state := e.State
			if !earlier || state == "awaiting_receipt" {
				state, err = p.followState(e)
				if err != nil {
					return nil, err
				}
			}
			if e.Message.Check != nil {
				if pair.local.peer == "" {
					local, err := p.localCheckContact(a, name)
					if err != nil || local.pin != pair.pin {
						return nil, errFollowData
					}
					pair.local = local
				}
				if err := checks.collect(pair.local, e, folder, state); err != nil {
					return nil, err
				}
				continue
			}
			when := e.mailRow(folder).when
			if !earlier {
				pair.activity.record(e, folder, state)
				if folder == "sent" && asked != nil {
					if err := p.addQuestion(ctx, asked, &reader, v, e, state); err != nil {
						return nil, err
					}
				}
			}
			if !earlier && e.Handoff != nil {
				if err := p.addLaterRow(later, e, folder, name, state, a); err != nil {
					return nil, err
				}
				// Keep the stopped count and exact history, without prompting a retry.
				if state == "cancelled" || state == "expired" {
					continue
				}
			}
			if folder == "inbox" && e.Message.ReplyTo != "" {
				key := followLinkKey{name, e.Message.ReplyTo}
				group := replies[key]
				if group == nil {
					group = &followLinks{}
					replies[key] = group
				}
				group.all.add(e.mailRow(folder))
				if p.ordinaryFollowText(e) {
					group.text.add(e.mailRow(folder))
				}
			}
			if !e.canHaveFollowReplies(state) {
				// A prior parent can change state between the header and
				// the verified read. Never return it as a current delivery.
				if earlier {
					continue
				}
				linked = nil
			}
			if linked != nil && linked.text.count > 0 && p.ordinaryFollowText(e) {
				v.RepliedSends = append(v.RepliedSends, followRepliedSend{
					Peer: name, SentID: id, SentAt: when, Earlier: earlier,
					LinkedReplies: linked.text.count, LastReply: linked.text.last.id, Updated: linked.text.last.when,
				})
			}
			if len(e.Message.Files) == 0 && (earlier || state == "received" || state == "delivered") {
				continue
			}
			r := followDelivery{ID: id, Peer: name, Direction: "outgoing", State: state, Files: len(e.Message.Files), ReplyTo: p.directReference(e), Updated: when}
			if linked != nil {
				r.LinkedReplies = linked.all.count
				r.LastReply = linked.all.last.id
				r.Updated = max(r.Updated, linked.all.last.when)
			}
			if earlier {
				r.Earlier = true
				v.Deliveries = append(v.Deliveries, r)
				continue
			}
			switch state {
			case "received":
				r.Direction = "incoming"
			case "delivered":
			case "awaiting_owner":
				r.Next = "review_approval"
			case "queued", "awaiting_receipt":
				// Only ordinary deliveries share a receiver. A temporary
				// review depends on its own invitation and receipt.
				r.Next = endpointHint
				if r.Next == "" || e.Foreground || e.Handoff != nil {
					r.Next = ""
					e.State = state
					if hint := p.pendingDelivery(e); hint != nil {
						r.Next = hint.NextAction
						if !e.Foreground && e.Handoff == nil {
							endpointHint = r.Next
						}
					}
				}
			default:
				r.Next = "check_delivery"
			}
			v.Deliveries = append(v.Deliveries, r)
		}
	}
	if err := p.followLater(ctx, a, scope, later, v); err != nil {
		return nil, err
	}
	if err := checks.appendTo(v); err != nil {
		return nil, err
	}
	for _, pair := range pairs {
		if pair != nil && pair.activity.Updated > 0 {
			v.Contacts = append(v.Contacts, pair.activity)
		}
	}
	return active, nil
}

// Before receipt the sender has offered just a digest and an ID. In
// particular it is impossible to tell if it contains a task or a file.
// Offer records have a handle, not an immutable contact key. Only count
// active handles, never attach an offer to an identity or expose its ID.
func (p *Profile) followOffers(ctx context.Context, a ownerAccount, scope string, v *followResult, seen map[string]Contact) error {
	ids, err := p.sentMailIDs("pending")
	if err != nil {
		if _, err := os.Lstat(filepath.Join(p.path, "pending")); os.IsNotExist(err) {
			return nil
		}
		return errFollowData
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		var q Pending
		if !p.regularMessage("pending", id) || readJSON(p.file("pending", id), &q) != nil || q.ID != id || q.Direction != "in" ||
			!validHash.MatchString(q.Digest) || scope != "" && q.Peer != scope || q.FirstSeen < v.Since || q.FirstSeen <= 0 {
			continue
		}
		age := time.Since(time.UnixMilli(q.FirstSeen))
		if age < 0 || age >= 24*time.Hour {
			continue
		}
		if _, err := os.Lstat(p.file("decisions", id)); !os.IsNotExist(err) {
			continue
		}
		if _, err := os.Lstat(p.file("inbox", id)); !os.IsNotExist(err) {
			continue
		}
		c, err := p.getFor(a, q.Peer)
		if err != nil || c.Policy == Blocked {
			continue
		}
		if previous, ok := seen[q.Peer]; ok && (c.Policy != previous.Policy || !c.Key.Equal(previous.Key)) {
			return errBlocked
		}
		seen[q.Peer] = c
		v.Totals.IncomingApprovals++
	}
	return nil
}
