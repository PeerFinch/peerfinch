package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func seedExpiredOffers(t *testing.T, p *Profile, peer string, n int) []Pending {
	t.Helper()
	rows := make([]Pending, n)
	for i := range rows {
		id := randomID()
		rows[i] = Pending{id, peer, hash([]byte(id)), "in", time.Now().Add(-25 * time.Hour).UnixMilli()}
		must(t, writeJSON(p.file("pending", id), rows[i]))
	}
	return rows
}

func TestIncomingExpiryAtCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := localReviewers(t)
		must(t, b.policy(a.self.Name, Both))
		ca, err := a.get(b.self.Name)
		must(t, err)
		cb, err := b.get(a.self.Name)
		must(t, err)
		x, y := &transfer{p: a, peer: ca}, &transfer{p: b, peer: cb}
		x.send, y.send = y.receive, x.receive
		offer := func() Entry {
			e, err := a.queue(b.self.Name, "Synthetic question", nil)
			must(t, err)
			deliver(t, x)
			h, err := a.sentHistory(b.self.Name, e.Message.ID)
			must(t, err)
			if h.Messages[0].State != "awaiting_peer" {
				t.Fatal(h.Messages[0].State)
			}
			return e
		}
		first := offer()
		must(t, a.cancel(first.Message.ID))
		var original Pending
		must(t, readJSON(b.file("pending", first.Message.ID), &original))
		time.Sleep(time.Millisecond)
		for range pendingLimit - 1 {
			if err := b.authorize(a.self.Name, randomID(), hash(nil), "in"); !errors.Is(err, errApproval) {
				t.Fatal(err)
			}
		}
		time.Sleep(24*time.Hour - 2*time.Millisecond)
		if err := b.authorize(a.self.Name, randomID(), hash(nil), "in"); !errors.Is(err, errPendingFull) {
			t.Fatal("freed a slot too soon", err)
		}
		time.Sleep(time.Millisecond)
		v, err := b.followUp(t.Context(), followInput{})
		must(t, err)
		if v.Totals.IncomingApprovals != pendingLimit-1 || b.regularMessage("decisions", original.ID) {
			t.Fatal("incorrect active count or a read modified the queue")
		}
		if b.decide(original.ID, "approve") == nil || !errors.Is(b.authorize(original.Peer, original.ID, original.Digest, "in"), errBlocked) {
			t.Fatal("accepted or renewed an offer at exactly 24 hours")
		}
		fresh := offer()
		b, err = namedProfile(b.self.Name)
		must(t, err)
		v, err = b.followUp(t.Context(), followInput{})
		must(t, err)
		if v.Totals.IncomingApprovals != pendingLimit || v.Totals.Received != 0 || !a.isCancelled(original.ID) ||
			!b.regularMessage("pending", fresh.Message.ID) || b.regularMessage("pending", original.ID) {
			t.Fatal("wrong request replaced, released or delivered")
		}
		if b.decide(original.ID, "approve") == nil || !errors.Is(b.pending(original), errBlocked) ||
			!errors.Is(b.authorize(original.Peer, original.ID, original.Digest, "in"), errBlocked) ||
			!errors.Is(b.authorize(original.Peer, original.ID, hash(nil), "in"), errBlocked) {
			t.Fatal("restarted receiver renewed a retired ID")
		}
		var d Decision
		must(t, readJSON(b.file("decisions", original.ID), &d))
		if d != (Decision{original, "expired"}) {
			t.Fatal("lost the original request or recorded an owner choice")
		}
	})
}

func TestIncomingExpiryOutboundCapacity(t *testing.T) {
	for _, op := range []string{"direct", "group", "question", "answer"} {
		t.Run(op, func(t *testing.T) {
			var p, peer *Profile
			var args []string
			if op == "direct" || op == "group" {
				p, peer = localReviewers(t)
			} else {
				p, peer, _, args = reviewRecoveryPair(t, op)
			}
			must(t, p.policy(peer.self.Name, Both))
			seedExpiredOffers(t, p, peer.self.Name, pendingLimit)
			var ids []string
			switch op {
			case "direct":
				e, err := p.queue(peer.self.Name, "New question", nil)
				must(t, err)
				ids = append(ids, e.Message.ID)
			case "group":
				other := newOwned(t, "another")
				must(t, p.policy(other.self.Name, Send))
				rows, err := p.queueGroup(t.Context(), []groupTarget{queueTarget(peer), queueTarget(other)}, "New group post", nil)
				must(t, err)
				if len(rows) != 2 {
					t.Fatal(rows)
				}
				ids = append(ids, rows[0].ID, rows[1].ID)
			default:
				e := reviewMsg(t, p, "New wording", args...)
				again := reviewMsg(t, p, "New wording", args...)
				if !again.Reused || e.entry.Message.ID != again.entry.Message.ID {
					t.Fatal("duplicated review")
				}
				ids = append(ids, e.entry.Message.ID)
			}
			for _, id := range ids {
				var q Pending
				must(t, readJSON(p.file("pending", id), &q))
				if q.Direction != "out" || !p.regularMessage("outbox", id) || !errors.Is(p.authorize(q.Peer, id, q.Digest, "out"), errApproval) {
					t.Fatal("bypassed outbound approval")
				}
			}
			if len(names(filepath.Join(p.path, "pending"))) != pendingLimit || len(names(filepath.Join(p.path, "decisions"))) != len(ids) {
				t.Fatal("reclaimed more or fewer slots than needed")
			}
		})
	}
}

func TestIncomingExpiryConcurrentReplay(t *testing.T) {
	for _, policy := range []string{Free, Send, Both} {
		t.Run(policy, func(t *testing.T) {
			p, oldPeer, freshPeer := queueFriends(t)
			must(t, p.policy(oldPeer.self.Name, policy))
			must(t, p.policy(freshPeer.self.Name, Both))
			old := seedExpiredOffers(t, p, oldPeer.self.Name, pendingLimit)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range 4 {
				other, err := openProfile(p.path)
				must(t, err)
				wg.Go(func() {
					<-start
					for j := i; j < pendingLimit; j += 4 {
						if err := other.authorize(freshPeer.self.Name, randomID(), hash(nil), "in"); !errors.Is(err, errApproval) {
							t.Error("lost incoming slot", err)
						}
					}
				})
				wg.Go(func() {
					<-start
					for range 4 {
						for _, q := range old {
							if err := other.authorize(q.Peer, q.ID, q.Digest, "in"); !errors.Is(err, errBlocked) {
								t.Error("renewed a replay during expiry", err)
								return
							}
						}
					}
				})
			}
			close(start)
			wg.Wait()
			if len(names(filepath.Join(p.path, "pending"))) != pendingLimit || len(names(filepath.Join(p.path, "decisions"))) != pendingLimit {
				t.Fatal("concurrent writers miscounted the queue")
			}
			for _, q := range old {
				var d Decision
				must(t, readJSON(p.file("decisions", q.ID), &d))
				if d != (Decision{q, "expired"}) || p.regularMessage("pending", q.ID) || !errors.Is(p.authorize(q.Peer, q.ID, q.Digest, "in"), errBlocked) {
					t.Fatal("a retired request changed or returned")
				}
			}
		})
	}
}

func TestIncomingExpiryRetainsEvidence(t *testing.T) {
	p, peer := friends(t)
	must(t, p.policy(peer.self.Name, Both))
	e, err := p.queue(peer.self.Name, "Owner still needs to decide", nil)
	must(t, err)
	out := p.file("pending", e.Message.ID)
	var sent Pending
	must(t, readJSON(out, &sent))
	sent.FirstSeen = time.Now().Add(-25 * time.Hour).UnixMilli()
	must(t, writeJSON(out, sent))

	rows := seedExpiredOffers(t, p, peer.self.Name, pendingLimit-1)
	for i, q := range rows {
		path := p.file("pending", q.ID)
		switch i {
		case 0, 1:
			must(t, writeJSON(p.file("decisions", q.ID), Decision{q, []string{"approve", "deny"}[i]}))
		case 2:
			d := Decision{q, "expired"}
			d.FirstSeen--
			must(t, writeJSON(p.file("decisions", q.ID), d))
		case 3:
			must(t, os.WriteFile(path, append(reviewBytes(t, path), []byte("{}")...), 0600))
		case 4:
			must(t, os.WriteFile(path, bytes.Repeat([]byte("x"), 1025), 0600))
		case 5, 10, 11:
			folder := map[int]string{5: "inbox", 10: "outbox", 11: "sent"}[i]
			must(t, writeJSON(p.file(folder, q.ID), true))
		case 6:
			q.FirstSeen = 0
			must(t, writeJSON(path, q))
		case 7:
			q.ID = randomID()
			must(t, writeJSON(path, q))
		case 8:
			q.Digest = "bad digest"
			must(t, writeJSON(path, q))
		case 9:
			q.Peer = p.self.Name
			must(t, writeJSON(path, q))
		default:
			q.FirstSeen = time.Now().Add(time.Minute).UnixMilli()
			must(t, writeJSON(path, q))
		}
	}
	before := make(map[string][]byte)
	for _, folder := range []string{"pending", "decisions", "outbox", "sent", "inbox"} {
		for _, id := range names(filepath.Join(p.path, folder)) {
			path := p.file(folder, id)
			before[path] = reviewBytes(t, path)
		}
	}
	if err := p.pendingSpace(t.Context(), 1); !errors.Is(err, errPendingFull) {
		t.Fatal("retired a conflicting, invalid or outbound request", err)
	}
	if p.decide(rows[0].ID, "deny") == nil || p.isCancelled(sent.ID) {
		t.Fatal("overrode a decision or cancelled outgoing mail")
	}
	for path, old := range before {
		if !bytes.Equal(old, reviewBytes(t, path)) {
			t.Fatal("changed preserved evidence", path)
		}
	}

	// Crash after publishing a terminal record but before removing its
	// original pending copy. Neither replay nor a late owner command wins.
	q := rows[len(rows)-1]
	must(t, writeJSON(p.file("pending", q.ID), q))
	dest := p.file("decisions", q.ID)
	must(t, writeJSON(dest, Decision{q, "expired"}))
	saved, err := os.Lstat(dest)
	must(t, err)
	p, err = openProfile(p.path)
	must(t, err)
	if p.decide(q.ID, "deny") == nil || !errors.Is(p.authorize(q.Peer, q.ID, q.Digest, "in"), errBlocked) {
		t.Fatal("reopened a partially retired request")
	}
	if err := p.authorize(q.Peer, randomID(), hash(nil), "in"); !errors.Is(err, errApproval) {
		t.Fatal("failed to resume a completed expiry", err)
	}
	after, err := os.Lstat(dest)
	must(t, err)
	if !os.SameFile(saved, after) || p.regularMessage("pending", q.ID) || p.isCancelled(sent.ID) {
		t.Fatal("replaced an existing decision or lost an outgoing request")
	}
}

func TestIncomingExpiryReceiverVersions(t *testing.T) {
	for _, mode := range []string{"named", "standalone"} {
		t.Run(mode, func(t *testing.T) {
			p, peer := friends(t)
			if mode == "named" {
				p, peer = localReviewers(t)
			}
			must(t, p.policy(peer.self.Name, Both))
			seedExpiredOffers(t, p, peer.self.Name, pendingLimit)
			lock, err := p.endpointLock()
			must(t, err)
			defer lock.Close()
			for _, marker := range []string{"unknown", "0.1.0/groups-7", version + "/groups-100"} {
				must(t, writeJSON(filepath.Join(p.path, connectorFile), marker))
				if _, err := p.queue(peer.self.Name, "Another question", nil); !errors.Is(err, errPendingFull) {
					t.Fatal("moved a pending request under an incompatible receiver", err)
				}
			}
			if len(names(filepath.Join(p.path, "decisions"))) != 0 || len(names(filepath.Join(p.path, "pending"))) != pendingLimit {
				t.Fatal("changed old receiver state")
			}
			defer p.markVersion()()
			e, err := p.queue(peer.self.Name, "Another question", nil)
			must(t, err)
			if e.State != "awaiting_owner" || len(names(filepath.Join(p.path, "decisions"))) != 1 {
				t.Fatal("current receiver did not reclaim one slot")
			}
		})
	}
}

func TestPendingRowsMarkExpiredWithoutMoving(t *testing.T) {
	a, b := localReviewers(t)
	old := seedExpiredOffers(t, a, b.self.Name, 1)[0]
	deadline := time.UnixMilli(old.FirstSeen).Add(24 * time.Hour)
	for _, now := range []time.Time{deadline.Add(-time.Millisecond), deadline} {
		in, err := pendingRows(a, now)
		must(t, err)
		if len(in) != 1 || in[0].Pending != old || in[0].Expired != now.Equal(deadline) || in[0].Review != nil {
			t.Fatalf("pending rows %+v", in)
		}
	}
	if len(names(filepath.Join(a.path, "decisions"))) != 0 {
		t.Fatal("reading an approval must not move it")
	}
}

func TestIncomingExpiryMixedPressure(t *testing.T) {
	f := localChecks(t)
	p, peer, other := f.a, f.b, newOwned(t, "another")
	must(t, p.policy(peer.self.Name, Both))
	must(t, p.policy(other.self.Name, Send))
	old := seedExpiredOffers(t, p, peer.self.Name, pendingLimit)
	seen := map[string]bool{}
	record := func(id, state string) {
		t.Helper()
		if seen[id] || !validID.MatchString(id) || state != "awaiting_owner" || !p.regularMessage("outbox", id) {
			t.Fatal("wrong send state", state)
		}
		seen[id] = true
		var q Pending
		must(t, readJSON(p.file("pending", id), &q))
		if q.Direction != "out" || !errors.Is(p.authorize(q.Peer, id, q.Digest, "out"), errApproval) {
			t.Fatal("outgoing approval bypass")
		}
	}
	for i := 0; i < 16; i++ {
		e, err := p.queue(peer.self.Name, "Synthetic ordinary", nil)
		must(t, err)
		record(e.Message.ID, e.State)
		d, err := p.queueGroup(t.Context(), []groupTarget{queueTarget(peer), queueTarget(other)}, "Synthetic group", nil)
		must(t, err)
		if len(d) != 2 {
			t.Fatal("incomplete group")
		}
		for _, row := range d {
			record(row.ID, row.State)
		}
		code := reviewPair(t, p, peer)
		rev := reviewMsg(t, p, "Synthetic review", "ask", code, "--to", peer.self.Name)
		record(rev.entry.Message.ID, rev.entry.State)
		if len(names(filepath.Join(p.path, "pending"))) != pendingLimit || len(names(filepath.Join(p.path, "decisions"))) != 4*(i+1) {
			t.Fatal("count drift", i)
		}
	}
	deliver(t, f.x)
	if len(seen) != 64 || len(names(filepath.Join(p.path, "outbox"))) != 64 || len(names(filepath.Join(peer.path, "inbox"))) != 0 {
		t.Fatal("pressure released a send")
	}
	for _, q := range old {
		if !errors.Is(p.authorize(q.Peer, q.ID, q.Digest, "in"), errBlocked) {
			t.Fatal("retired ID returned")
		}
	}
	t.Log("16 direct + 32 group + 16 review = 64 awaiting_owner, zero deliveries, 64 replay refusals")
}
