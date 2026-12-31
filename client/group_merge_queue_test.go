package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func mergeQueueInput(t *testing.T, f mergeFixture) GroupInput {
	t.Helper()
	g, err := f.editor.findGroup(f.room.ID)
	must(t, err)
	page, err := f.editor.groupDraft(t.Context(), g, GroupDraftQuery{Title: "Issue", ForMerge: true})
	must(t, err)
	if page.MergeGuard == "" || len(page.Versions) != 2 {
		t.Fatal("expected two drafts to merge")
	}
	return GroupInput{Action: "send", Group: f.room.ID, Title: page.Title, Text: "Combined",
		Parents: []string{page.Versions[0].PostID, page.Versions[1].PostID}, MergeGuard: messageRef(page.MergeGuard)}
}

// The last viable copy of this parent's draft needs the owner's approval.
// A decision that wins the pending lock must be seen before a merge writes.
func TestGroupMergeQueueOwnerDeniesBeforeCommit(t *testing.T) {
	for _, policy := range []string{Send, Free} {
		t.Run(policy, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newMergeFixture(t, false)
				b := f.editor
				change := offerChange(t, b, GroupInput{Action: "send", Group: f.room.ID, Title: "Issue", Text: "Amended", Parents: []string{f.right.PostID}})
				// Even a new free send can depend on an older pending copy.
				must(t, b.policy(f.owner.self.Name, policy))
				in := mergeQueueInput(t, f)
				other, err := openProfile(b.path)
				must(t, err)
				held, err := other.profileLock(".pending.lock")
				must(t, err)
				defer held.Close()
				var q Pending
				must(t, readJSON(other.file("pending", change.Deliveries[0].ID), &q))
				done := make(chan error, 1)
				release, err := b.lockGroups(t.Context())
				must(t, err)
				defer release()
				go func() { _, err := b.changeGroupLocked(t.Context(), in); done <- err }()
				synctest.Wait()
				if len(done) != 0 {
					t.Fatal("merge did not wait for the owner decision")
				}
				must(t, other.writeDecisionLocked(Decision{q, "deny"}, os.Rename))
				before := mergeRecords(t, b)
				must(t, held.Close())
				if err := <-done; !errors.Is(err, errMergeChanged) || !reflect.DeepEqual(before, mergeRecords(t, b)) {
					t.Fatal("published a draft based on a denied parent", err)
				}
			})
		})
	}
}

// An actual competing decision that starts at the final check must wait
// until the entire fan-out is durable. Re-locking pending per copy would
// let the decision invalidate an already checked parent halfway through.
func TestGroupMergeQueueDecisionAfterCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newMergeFixture(t, true)
		b := f.editor
		parent := offerChange(t, b, GroupInput{Action: "send", Group: f.room.ID, Title: "Issue", Text: "Replacement", Parents: []string{f.right.PostID}})
		must(t, b.cancel(parent.Deliveries[1].ID))
		in := mergeQueueInput(t, f)
		g, err := b.findGroup(in.Group)
		must(t, err)
		other, err := openProfile(b.path)
		must(t, err)
		release, err := b.lockGroups(t.Context())
		must(t, err)
		defer release()
		done := make(chan error, 1)
		count := 0
		verify := func() error {
			if err := b.verifyMerge(t.Context(), g, in); err != nil {
				return err
			}
			count++
			if count == 2 {
				go func() { done <- other.decide(parent.Deliveries[0].ID, "deny") }()
				synctest.Wait()
				if len(done) != 0 {
					t.Fatal("approval lock released between final check and publication")
				}
			}
			return nil
		}
		h := groupHeader{ID: in.Group, Revision: g.latest.Header.Revision, Kind: "post", Nonce: randomID(), Title: in.Title, Parents: in.Parents}
		event := groupEvent{Header: h, At: time.Now().UnixMilli(), Author: b.self.Name, Pin: hash(b.card().Key)}
		func() {
			unlock, err := waitWriteLock(t.Context(), b.tryLockMergeQueue)
			must(t, err)
			defer unlock()
			event.Deliveries, err = b.queueGroupLocked(t.Context(), []groupTarget{queueTarget(f.owner), queueTarget(f.helper)}, h.encode(in.Text), nil, verify)
			must(t, err)
			if count != 2 || len(event.Deliveries) != 2 {
				t.Fatal("missing final check or fan-out")
			}
			must(t, b.indexGroup(event))
			synctest.Wait()
			if len(done) != 0 {
				t.Fatal("approval changed before publication completed")
			}
		}()
		must(t, <-done)
		for _, d := range event.Deliveries {
			if d.State != "awaiting_owner" || !b.regularMessage("pending", d.ID) || !b.regularMessage("outbox", d.ID) || !b.regularMessage("sent", d.ID) {
				t.Fatal("lost a pending merge copy", d.State)
			}
		}
	})
}

func TestGroupMergeQueueIndexWaitReleasesReservations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newMergeFixture(t, false)
		in := mergeQueueInput(t, f)
		b := f.editor
		rx, offer, _, last := prepareMergeArrival(t, f, b, false)
		held, err := b.profileLock(".draft-index.lock")
		must(t, err)
		defer held.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		sending, receiving := make(chan error, 1), make(chan error, 1)
		go func() { _, err := b.groupAction(ctx, in); sending <- err }()
		go func() { receiving <- rx.receive(offer.as("finish")) }()
		synctest.Wait()
		if len(sending) != 0 || len(receiving) != 0 || !b.mu.TryLock() {
			t.Fatal("sender or receiver did not back off cleanly")
		}
		b.mu.Unlock()
		// An unrelated direct send needs the same mutex, outbox and pending locks.
		start := time.Now()
		direct, err := b.queuePinned(t.Context(), f.owner.self.Name, hash(f.owner.card().Key), "Direct", nil)
		must(t, err)
		if direct.State != "awaiting_owner" || !time.Now().Equal(start) {
			t.Fatal("draft index contention delayed direct approvals")
		}
		before := mergeRecords(t, b)
		cancel()
		if err := <-sending; !errors.Is(err, context.Canceled) || !reflect.DeepEqual(before, mergeRecords(t, b)) {
			t.Fatal("canceled merge published a copy", err)
		}
		must(t, held.Close())
		must(t, <-receiving)
		if *last != "ack" {
			t.Fatal("receiver could not finish after index release")
		}
		f.reject(t, in)
	})
}

// Use transfer.receive's real offer, chunk, finish and lost-receipt paths.
// Frames stay inside the test and no connector runs.
func prepareMergeArrival(t *testing.T, f mergeFixture, receiver *Profile, roster bool) (*transfer, frame, frame, *string) {
	t.Helper()
	input := GroupInput{Action: "send", Group: f.room.ID, Title: "Issue", Text: "Late update", Parents: []string{f.right.PostID}}
	if roster {
		input = GroupInput{Action: "add", Group: f.room.ID, Members: []string{f.helper.self.Name}}
	}
	change := offerChange(t, f.owner, input)
	e := offeredCopy(t, f.owner, change, receiver)
	body, err := json.Marshal(e.Message)
	must(t, err)
	peer, err := receiver.get(f.owner.self.Name)
	must(t, err)
	last := ""
	rx := &transfer{p: receiver, peer: peer, via: "local", send: func(reply frame) error { last = reply.Type; return nil }}
	offer := frame{Type: "offer", ID: e.Message.ID, Digest: e.Digest}
	must(t, rx.receive(offer))
	chunk := offer.as("chunk")
	chunk.Data = body
	must(t, rx.receive(chunk))
	if last != "ready" {
		t.Fatal("expected a ready receiver", last)
	}
	return rx, offer, chunk, &last
}

func TestGroupMergeQueueIncomingDuringPendingWait(t *testing.T) {
	for _, tc := range []struct {
		name             string
		separate, roster bool
	}{
		{"same_receiver", false, false}, {"other_process", true, false}, {"new_member", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newMergeFixture(t, false)
				in := mergeQueueInput(t, f)
				other, err := openProfile(f.editor.path)
				must(t, err)
				receiver := f.editor
				if tc.separate {
					receiver = other
				}
				rx, offer, _, last := prepareMergeArrival(t, f, receiver, tc.roster)
				held, err := other.profileLock(".pending.lock")
				must(t, err)
				defer held.Close()
				done := make(chan error, 1)
				go func() { _, err := f.editor.groupAction(t.Context(), in); done <- err }()
				synctest.Wait()
				if len(done) != 0 {
					t.Fatal("expected merge to wait for pending capacity")
				}
				if !f.editor.mu.TryLock() {
					t.Fatal("waiting for pending capacity blocked the receiver")
				}
				f.editor.mu.Unlock()
				must(t, rx.receive(offer.as("finish")))
				if _, ok := receiver.verifiedMail("inbox", offer.ID); !ok || *last != "ack" {
					t.Fatal("incoming change was not durably received")
				}
				before := mergeRecords(t, f.editor)
				must(t, held.Close())
				if err := <-done; !errors.Is(err, errMergeChanged) || !reflect.DeepEqual(before, mergeRecords(t, f.editor)) {
					t.Fatal("published while newer input was already received", err)
				}
			})
		})
	}
}

func TestGroupMergeQueueIndexTimeoutAndRetry(t *testing.T) {
	for _, roster := range []bool{false, true} {
		name := "draft"
		if roster {
			name = "roster"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newMergeFixture(t, false)
				in := mergeQueueInput(t, f)
				other, err := openProfile(f.editor.path)
				must(t, err)
				rx, offer, chunk, last := prepareMergeArrival(t, f, other, roster)
				held, err := f.editor.profileLock(".draft-index.lock")
				must(t, err)
				defer held.Close()
				before := time.Now()
				if err := rx.receive(offer.as("finish")); !errors.Is(err, errWriteTimeout) || time.Since(before) != 15*time.Second {
					t.Fatal("expected bounded index wait", err)
				}
				if _, err := os.Lstat(other.file("inbox", offer.ID)); !os.IsNotExist(err) || *last != "ready" {
					t.Fatal("index timeout published an unindexed message or receipt")
				}
				must(t, held.Close())
				must(t, rx.receive(offer))
				if *last != "ready" {
					t.Fatal("retry must request the previously unsaved body")
				}
				must(t, rx.receive(chunk))
				must(t, rx.receive(offer.as("finish")))
				if *last != "ack" {
					t.Fatal("missing receipt after retry")
				}
				f.reject(t, in)
				// Previously stored messages can still repair a lost index
				// using just an offer. Their attachments must not be resent.
				dir := other.groupDir(in.Group)
				if !roster {
					dir = filepath.Join(dir, "posts")
				}
				index := filepath.Join(dir, "in-"+offer.ID+".json")
				must(t, os.Remove(index))
				*last = ""
				must(t, rx.receive(offer))
				if _, err := os.Stat(index); err != nil || *last != "ack" {
					t.Fatal("lost receipt did not repair the index", err)
				}
			})
		})
	}
}

func TestGroupMergeQueueOwnerCancel(t *testing.T) {
	for _, change := range []string{"draft", "roster", "delivered"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newMergeFixture(t, false)
				sender, recipient, post := f.owner, f.editor, f.room
				if change != "roster" {
					sender, recipient = f.editor, f.owner
					post = offerChange(t, sender, GroupInput{Action: "send", Group: f.room.ID, Title: "Issue", Text: "Update", Parents: []string{f.right.PostID}})
				}
				in := mergeQueueInput(t, f)
				direct, err := sender.queue(recipient.self.Name, "Direct", nil)
				must(t, err)
				id := post.Deliveries[0].ID
				held, err := sender.profileLock(".pending.lock")
				must(t, err)
				defer held.Close()
				cancel := func(id string) error { return cli(t.Context(), []string{"cancel", sender.path, id}) }
				done := make(chan error, 1)
				go func() { done <- cancel(id) }()
				synctest.Wait()
				if len(done) != 0 || sender.isCancelled(id) {
					t.Fatal("group cancellation crossed a guarded publication")
				}
				// Direct mail still cancels immediately.
				must(t, cancel(direct.Message.ID))
				if !sender.isCancelled(direct.Message.ID) {
					t.Fatal("missing direct cancellation")
				}
				if change == "delivered" {
					var e Entry
					must(t, readJSON(sender.file("sent", id), &e))
					e.State = "delivered"
					must(t, writeJSON(sender.file("sent", id), e))
				}
				must(t, held.Close())
				err = <-done
				if change == "delivered" {
					if err == nil || sender.isCancelled(id) {
						t.Fatal("canceled a copy delivered while waiting")
					}
					return
				}
				must(t, err)
				if !sender.isCancelled(id) {
					t.Fatal("missing group cancellation")
				}
				if change == "draft" {
					f.reject(t, in)
				}
			})
		})
	}
}

func TestGroupMergeQueueIndexWaitRechecksGrant(t *testing.T) {
	for _, change := range []string{Blocked, Both, "expiry", "new_key"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newMergeFixture(t, false)
				b, name := f.editor, f.owner.self.Name
				rx, offer, chunk, last := prepareMergeArrival(t, f, b, change == Blocked)
				index, err := b.profileLock(".draft-index.lock")
				must(t, err)
				defer index.Close()
				if change == "expiry" {
					q := Pending{offer.ID, name, offer.Digest, "in", time.Now().Add(-24*time.Hour + time.Millisecond).UnixMilli()}
					must(t, writeJSON(b.file("decisions", q.ID), Decision{q, "approve"}))
				}
				done := make(chan error, 1)
				go func() { done <- rx.receive(offer.as("finish")) }()
				synctest.Wait()
				if len(done) != 0 {
					t.Fatal("receiver did not wait for the index")
				}
				switch change {
				case Blocked, Both:
					must(t, b.policy(name, change))
				case "new_key":
					c, err := b.get(name)
					must(t, err)
					c.Key = f.helper.card().Key
					must(t, writeJSON(b.file("contacts", name), c))
				}
				// Rechecking a grant cannot request a new pending row or
				// acquire pending after the draft index.
				pending, err := b.profileLock(".pending.lock")
				must(t, err)
				defer pending.Close()
				start := time.Now()
				must(t, index.Close())
				err = <-done
				if !errors.Is(err, errProtocol) || time.Since(start) > time.Second || *last != "ready" ||
					b.regularMessage("inbox", offer.ID) || b.regularMessage("pending", offer.ID) {
					t.Fatal("accepted or queued after losing permission", err)
				}
				must(t, pending.Close())
				if change == Both {
					must(t, rx.receive(offer))
					if *last != "wait" {
						t.Fatal("new offer did not request owner approval")
					}
					must(t, b.decide(offer.ID, "approve"))
					must(t, rx.receive(offer))
					must(t, rx.receive(chunk))
					must(t, rx.receive(offer.as("finish")))
					if *last != "ack" || !b.regularMessage("inbox", offer.ID) {
						t.Fatal("approved retry failed")
					}
				}
			})
		})
	}
}
