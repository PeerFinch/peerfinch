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
	state := p.deliveryState(e)
	switch state {
	case "cancelled", "interrupted", "expired", "delivered", "refused":
		return state, nil
	case "queued", "awaiting_owner", "awaiting_peer", "awaiting_receipt", "awaiting_peer_upgrade", "awaiting_storage":
	default:
		return "", errFollowData
	}
	if observed := p.checkQueueState(e); observed != "" {
		return observed, nil
	}
	if state == "awaiting_owner" {
		var q Pending
		if readJSON(p.file("pending", id), &q) != nil || q.ID != id || q.Peer != e.Message.To || q.Direction != "out" || q.Digest != e.Digest {
			return "", errFollowData
		}
		if time.Since(time.UnixMilli(q.FirstSeen)) >= 24*time.Hour {
			return "expired", nil
		}
	}
	return state, nil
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

func (p *Profile) followMail(ctx context.Context, a ownerAccount, scope string, v *followResult) (map[string]Contact, error) {
	active := map[string]Contact{}
	pairs := map[string]*followPair{}
	checks := followExchanges{}
	later := laterProgress{}
	var buf mailBuffer
	var reader verifiedMailReader
	var endpointHint string
	// Sent records are verified first. Match replies only within this
	// agent's current conversation and the requested time window.
	outgoing := map[string]int{}
	for _, folder := range []string{"sent", "inbox"} {
		ids, err := p.sentMailIDs(folder)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !p.regularMessage(folder, id) {
				continue
			}
			header, _, ok := buf.summary(p, folder, id)
			if !ok {
				return nil, errFollowData
			}
			name := header.Message.To
			if folder == "inbox" {
				name = header.Message.From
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
			if header.Message.Check == nil && header.mailRow(folder).when < v.Since {
				continue
			}
			e, ok := reader.read(p, folder, id)
			if !ok || !p.directPair(e, folder, id, name, pair.pin) || e.Digest != header.Digest || e.mailRow(folder) != header.mailRow(folder) {
				return nil, errFollowData
			}
			state, err := p.followState(e)
			if err != nil {
				return nil, err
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
			if when < v.Since {
				continue
			}
			pair.activity.record(e, folder, state)
			if e.Handoff != nil {
				if err := p.addLaterRow(later, e, folder, name, state, a); err != nil {
					return nil, err
				}
				// Keep the stopped count and exact history, without prompting a retry.
				if state == "cancelled" || state == "expired" {
					continue
				}
			}
			if folder == "inbox" && e.Message.ReplyTo != "" && e.Message.ReplyTo != id {
				p.linkFileReply(v, e, outgoing)
			}
			if len(e.Message.Files) == 0 && (state == "received" || state == "delivered") {
				continue
			}
			r := followDelivery{ID: id, Peer: name, Direction: "outgoing", State: state, Files: len(e.Message.Files), ReplyTo: p.directReference(e), Updated: when}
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
			if folder == "sent" && (state == "delivered" || state == "awaiting_receipt") {
				outgoing[id] = len(v.Deliveries)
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

// An explicit reply this morning can be about an older file. Include
// that verified delivery as context without counting it as a new send.
// The timestamp of the reply is the local receipt time, not sender time.
func (p *Profile) linkFileReply(v *followResult, e Entry, outgoing map[string]int) {
	parent := e.Message.ReplyTo
	name := e.Message.From
	index, ok := outgoing[parent]
	if !ok {
		if v.Since == 0 || !p.regularMessage("sent", parent) {
			return
		}
		header, files, found := p.mailSummary("sent", parent)
		if !found || !files || header.Message.Created >= v.Since || !p.directPair(header, "sent", parent, name, e.PeerFingerprint) {
			return
		}
		q, verified := p.directRecord("sent", parent, name, e.PeerFingerprint)
		if !verified || q.Digest != header.Digest || len(q.Message.Files) == 0 || q.State != "delivered" && q.State != "awaiting_receipt" {
			return
		}
		index = len(v.Deliveries)
		outgoing[parent] = index
		v.Deliveries = append(v.Deliveries, followDelivery{ID: parent, Peer: name, Direction: "outgoing", State: q.State, Files: len(q.Message.Files), ReplyTo: p.directReference(q), Earlier: true})
	}
	target := &v.Deliveries[index]
	if target.Peer != name {
		return
	}
	target.LinkedReplies++
	if row := e.mailRow("inbox"); row.compare(target.lastReply) > 0 {
		target.lastReply = row
		target.LastReply = row.id
		target.Updated = max(target.Updated, row.when)
	}
}
