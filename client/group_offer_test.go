package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func offerChange(t *testing.T, p *Profile, in GroupInput) GroupChange {
	t.Helper()
	change, err := p.changeGroup(in)
	must(t, err)
	return change
}

func offeredCopy(t *testing.T, p *Profile, change GroupChange, peer *Profile) Entry {
	t.Helper()
	for _, d := range change.Deliveries {
		if d.To == peer.self.Name {
			var e Entry
			must(t, readJSON(p.file("sent", d.ID), &e))
			return e
		}
	}
	t.Fatal("missing group copy for", peer.self.Name)
	return Entry{}
}

func checkRevoked(t *testing.T, p *Profile, e Entry) {
	t.Helper()
	id := e.Message.ID
	if !p.isCancelled(id) || p.groupOffer(e) || p.decide(id, "approve") == nil {
		t.Fatal("revoked message still sendable", id)
	}
	for _, folder := range []string{"pending", "outbox"} {
		if _, err := os.Stat(p.file(folder, id)); !os.IsNotExist(err) {
			t.Fatal("revocation left a live row", folder, id)
		}
	}
}

func TestGroupOfferRevokesOnlyAffectedCopies(t *testing.T) {
	a, b, c := queueFriends(t)
	g := offerChange(t, a, GroupInput{Action: "create", Name: "草稿", Members: []string{"wang", "qing"}})
	other := offerChange(t, a, GroupInput{Action: "create", Name: "另一个群", Members: []string{"wang"}})
	must(t, a.policy(b.self.Name, Send))
	must(t, os.WriteFile(filepath.Join(a.path, "share", "稿件.txt"), []byte("draft"), 0600))
	post := offerChange(t, a, GroupInput{Action: "send", Group: g.ID, Files: []string{"稿件.txt"}})
	pb, pc := offeredCopy(t, a, post, b), offeredCopy(t, a, post, c)
	otherPost := offeredCopy(t, a, offerChange(t, a, GroupInput{Action: "send", Group: other.ID, Text: "other"}), b)
	private, err := a.queue("wang", "private", nil)
	must(t, err)
	offerChange(t, a, GroupInput{Action: "rename", Group: g.ID, Name: "终稿"})
	if !a.groupOffer(pb) || !a.groupOffer(pc) {
		t.Fatal("rename revoked an unchanged member")
	}
	update := offerChange(t, a, GroupInput{Action: "remove", Group: g.ID, Members: []string{"wang"}})
	checkRevoked(t, a, pb)
	if !a.groupOffer(pc) || !a.groupOffer(offeredCopy(t, a, update, b)) {
		t.Fatal("remaining member or removal notice was suppressed")
	}
	offerChange(t, a, GroupInput{Action: "add", Group: g.ID, Members: []string{"wang"}})
	// Simulate restart before the proactive cancellation marker was written.
	must(t, os.Remove(a.file("cancelled", pb.Message.ID)))
	if a.groupOffer(pb) {
		t.Fatal("readmission revived an old post")
	}
	newPost := offerChange(t, a, GroupInput{Action: "send", Group: g.ID, Text: "new membership"})
	bNew := offeredCopy(t, a, newPost, b)
	if !a.groupOffer(bNew) {
		t.Fatal("new post rejected after readmission")
	}
	offerChange(t, a, GroupInput{Action: "close", Group: g.ID})
	checkRevoked(t, a, pc)
	checkRevoked(t, a, bNew)
	for _, kept := range []Entry{private, otherPost} {
		if a.isCancelled(kept.Message.ID) || !a.groupOffer(kept) {
			t.Fatal("revocation affected unrelated message")
		}
		must(t, a.decide(kept.Message.ID, "approve"))
	}
}

func TestGroupOfferPeerControls(t *testing.T) {
	for _, action := range []string{"leave", "remove", "close"} {
		t.Run(action, func(t *testing.T) {
			a, b, c := queueFriends(t)
			must(t, b.add(c.card()))
			g := offerChange(t, a, GroupInput{Action: "create", Name: "编辑组", Members: []string{"wang", "qing"}})
			x, y := pipe(t, a, b, false)
			deliver(t, x)
			// Keep a real owner review outstanding on a copy to an offline
			// third member. A remote control event must revoke it now.
			must(t, b.policy("qing", Both))
			post := offerChange(t, b, GroupInput{Action: "send", Group: g.ID, Text: "waiting"})
			toA, toC := offeredCopy(t, b, post, a), offeredCopy(t, b, post, c)
			if action == "leave" {
				must(t, a.policy("wang", Send))
				waiting := offerChange(t, a, GroupInput{Action: "send", Group: g.ID, Text: "waiting"})
				toB := offeredCopy(t, a, waiting, b)
				offerChange(t, b, GroupInput{Action: "leave", Group: g.ID})
				deliver(t, y)
				checkRevoked(t, a, toB)
				if !a.groupOffer(offeredCopy(t, a, waiting, c)) {
					t.Fatal("one departure removed another sender's rights")
				}
			} else {
				cmd := GroupInput{Action: action, Group: g.ID}
				if action == "remove" {
					cmd.Members = []string{"wang"}
				}
				offerChange(t, a, cmd)
				deliver(t, x)
			}
			checkRevoked(t, b, toA)
			checkRevoked(t, b, toC)
		})
	}
}

func TestGroupOfferRequiresCommitAndRechecksAtReady(t *testing.T) {
	a, b := friends(t)
	g := offerChange(t, a, GroupInput{Action: "create", Name: "Review", Members: []string{"wang"}})
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	post := offerChange(t, a, GroupInput{Action: "send", Group: g.ID, Text: "private draft"})
	e := offeredCopy(t, a, post, b)
	h, _, ok := parseGroup(e.Message.Text)
	if !ok {
		t.Fatal("missing group header")
	}
	path := (groupEvent{Header: h, Pin: hash(a.card().Key)}).path(a)
	var event groupEvent
	must(t, readJSON(path, &event))
	must(t, os.Remove(path))
	if a.groupOffer(e) || a.isCancelled(e.Message.ID) {
		t.Fatal("uncommitted batch must wait")
	}
	foreign := event
	foreign.Deliveries = []GroupDelivery{{To: "wang", ID: randomID()}}
	must(t, writeJSON(path, foreign))
	if a.groupOffer(e) {
		t.Fatal("different transport ID released")
	}
	must(t, writeJSON(path, event))
	var sent frame
	x.send = func(f frame) error { sent = f; return nil }
	must(t, x.offer())
	if sent.Type != "offer" || sent.ID != e.Message.ID {
		t.Fatal("committed post was not offered")
	}
	must(t, os.Remove(path))
	must(t, x.receive(sent.as("ready")))
	if sent.Type != "abort" || x.hasData() || x.outgoing.ID != "" {
		t.Fatal("sent bytes without a valid commit")
	}
}

func TestGroupOfferRechecksControlRaceAndSenderPin(t *testing.T) {
	a, b, c := queueFriends(t)
	g := offerChange(t, a, GroupInput{Action: "create", Name: "Review", Members: []string{"wang", "qing"}})
	post := offerChange(t, a, GroupInput{Action: "send", Group: g.ID, Text: "waiting"})
	e := offeredCopy(t, a, post, b)
	h := groupHeader{ID: g.ID, Revision: 1, Kind: "leave", Nonce: randomID(), Since: 1}
	// The same handle under another key cannot cause an offline cancellation.
	must(t, a.indexIncoming(Entry{
		Message:    Message{ID: randomID(), From: "wang", To: "lin", Text: h.encode("")},
		ReceivedAt: time.Now().UnixMilli(), State: "received", PeerFingerprint: hash(c.card().Key),
	}))
	if a.isCancelled(e.Message.ID) || !a.groupOffer(e) {
		t.Fatal("wrong sender key revoked a post")
	}
	offerChange(t, a, GroupInput{Action: "remove", Group: g.ID, Members: []string{"wang"}})
	// A process that still holds revision 1 queues after an incoming update.
	// Publishing its index must revoke just the now-unauthorized copy.
	h = groupHeader{ID: g.ID, Revision: 1, Kind: "post", Nonce: randomID()}
	ds, err := a.queueGroup(t.Context(), []groupTarget{queueTarget(b), queueTarget(c)}, h.encode("late"), nil)
	must(t, err)
	must(t, a.indexGroup(groupEvent{Header: h, Author: "lin", Pin: hash(a.card().Key), At: time.Now().UnixMilli(), Deliveries: ds}))
	checkRevoked(t, a, offeredCopy(t, a, GroupChange{Deliveries: ds}, b))
	if !a.groupOffer(offeredCopy(t, a, GroupChange{Deliveries: ds}, c)) {
		t.Fatal("authorized peer revoked")
	}
}
