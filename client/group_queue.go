package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// GroupDelivery is a local view. Only the ordinary per-contact message and
// attachments travel to a peer, never another member's status or private name.
type GroupDelivery struct {
	DeliveryUncertain bool   `json:"delivery_uncertain,omitempty"`
	To                string `json:"to"`
	ID                string `json:"id,omitempty"`
	State             string `json:"state"`
	Route             string `json:"route,omitempty"`
	DisplayName       string `json:"display_name,omitempty"`
}

type groupTarget struct {
	Name string
	Pin  string
}

// queueGroup accepts an already encoded group event. Errors before publication
// mean nothing was queued. After publication starts, report each recipient
// separately so a caller never has to retry an entire partially sent post.
func (p *Profile) queueGroup(ctx context.Context, targets []groupTarget, text string, files []string) ([]GroupDelivery, error) {
	unlock, err := waitWriteLock(ctx, p.tryLockOutbox)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return p.queueGroupLocked(ctx, targets, text, files, nil)
}

// A denial can unpublish the last copy of a parent even when the new
// post needs no approvals. Keep pending through every guarded write.
// Drop all reservations on contention so the waiting writer never blocks
// the receiver from saving a newer version or membership change.
func (p *Profile) tryLockMergeQueue() (func(), error) {
	outbox, err := p.tryLockOutbox()
	if err != nil {
		return nil, err
	}
	pending, err := p.tryLockPending()
	if err != nil {
		outbox()
		return nil, err
	}
	index, err := p.tryLockDraftIndex()
	if err != nil {
		pending()
		outbox()
		return nil, err
	}
	return func() {
		index()
		pending()
		outbox()
	}, nil
}

// The caller holds the outbox lock. A non-nil verify also requires
// pending and the draft index to remain locked through group publication.
func (p *Profile) queueGroupLocked(ctx context.Context, targets []groupTarget, text string, files []string, verify func() error) ([]GroupDelivery, error) {
	if verify != nil {
		if err := verify(); err != nil {
			return nil, err
		}
	}

	a, err := p.members()
	if err != nil {
		return nil, err
	}
	book := p.localNames()
	seen := make(map[string]bool, len(targets))
	deliveries := make([]GroupDelivery, len(targets))
	var ready []int
	reviews := 0
	for i, target := range targets {
		if seen[target.Name] {
			return nil, errors.New("duplicate group recipient")
		}
		seen[target.Name] = true
		deliveries[i] = GroupDelivery{To: target.Name, State: "unavailable"}
		c, err := p.getFor(a, target.Name)
		// A missing pin must never fall back to the direct-send @handle
		// shortcut. Membership refers to the originally approved public key.
		if err != nil || c.Policy == Blocked || hash(c.Key) != target.Pin {
			continue
		}
		labels := PeerNames{LocalNames: book.lookup(c.Name, target.Pin)}
		deliveries[i].DisplayName = p.labelsFor(a, c, labels).DisplayName
		ready = append(ready, i)
		if c.Policy != Free {
			reviews++
		}
	}
	// An incomplete task audience could leave peers waiting forever for a
	// missing contribution. Fail before creating the first outgoing copy.
	if len(ready) != len(targets) {
		if verify != nil {
			return nil, errMergeChanged
		}
		if h, _, ok := parseGroup(text); ok && h.Task != nil {
			return nil, errors.New("every member needs a verified contact and current roster before starting or continuing a group task")
		}
	}
	if len(ready) == 0 {
		return deliveries, nil
	}
	if len(names(filepath.Join(p.path, "outbox")))+len(ready) > outboxLimit {
		return nil, p.outboxFullError()
	}
	if reviews > 0 {
		if verify != nil {
			err = p.pendingSpaceLocked(reviews)
		} else {
			err = p.pendingSpace(ctx, reviews)
		}
		if err != nil {
			return nil, err
		}
	}

	// Read the owner's files exactly once. Stream snapshots are keyed by
	// transport ID and cannot be reused across a fan-out.
	attachments, err := p.snapshot(files)
	if errors.Is(err, errStream) {
		return nil, errors.New("group attachments must total at most 8 MiB")
	}
	if err != nil {
		return nil, err
	}
	if err := validate(Message{ID: randomID(), From: p.self.Name, To: targets[ready[0]].Name, Text: text, Files: attachments}); err != nil {
		return nil, err
	}
	// Waiting for approval capacity or reading the selected files can take
	// time. Check the draft again under the same locks just before writing.
	if verify != nil && (reviews > 0 || len(files) > 0) {
		if err := verify(); err != nil {
			return nil, err
		}
	}
	snapshot := func(string) ([]Attachment, error) { return attachments, nil }
	for _, i := range ready {
		target := targets[i]
		// Recheck current contact policy and pin at the actual write. Each
		// recipient gets a distinct ID, digest, outbox row and review.
		e, err := p.queueMessageMode(target.Name, target.Pin, text, "", snapshot, 0, messageMode{pendingHeld: verify != nil})
		if err != nil {
			continue
		}
		deliveries[i].ID = e.Message.ID
		deliveries[i].State = e.State
	}
	return deliveries, nil
}

// Wait once for the batch. Missing outbox rows can mean delivery, refusal or
// cancellation. Only a matching sent record can establish actual delivery.
func (p *Profile) settleGroup(ctx context.Context, deliveries []GroupDelivery) []GroupDelivery {
	wait, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	result := slices.Clone(deliveries)
	var wg sync.WaitGroup
	// Bound simultaneous file decodes even for a full outbox of 8 MiB posts.
	slots := make(chan struct{}, 4)
	for i, d := range result {
		if !validID.MatchString(d.ID) || !handle.MatchString(d.To) {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			var q Pending
			var e Entry
			err := readJSON(p.file("outbox", d.ID), &q)
			if err == nil {
				if q.ID != d.ID || q.Direction != "out" || q.Peer != d.To || !validHash.MatchString(q.Digest) {
					return
				}
				e = p.settle(wait, Entry{Message: Message{ID: d.ID}, Digest: q.Digest})
			} else {
				if !os.IsNotExist(err) || readJSON(p.file("sent", d.ID), &e) != nil {
					return
				}
				if e.State != "delivered" && p.isCancelled(d.ID) {
					e.State = "cancelled"
				}
			}
			if e.Message.ID == d.ID && e.Message.From == p.self.Name && e.Message.To == d.To {
				result[i].State = p.deliveryState(e)
				result[i].Route = e.Route
			}
		})
	}
	wg.Wait()
	return result
}
