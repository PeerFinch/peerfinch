package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func queueTarget(p *Profile) groupTarget {
	return groupTarget{Name: p.self.Name, Pin: hash(p.card().Key)}
}

func queueFriends(t *testing.T) (*Profile, *Profile, *Profile) {
	t.Helper()
	a, b := friends(t)
	c, err := initProfile(t.TempDir(), "qing")
	must(t, err)
	must(t, a.add(c.card()))
	must(t, c.add(a.card()))
	return a, b, c
}

func TestGroupQueueSeparateReceiptsAndApprovals(t *testing.T) {
	a, b, c := queueFriends(t)
	must(t, a.policy(c.self.Name, Send))
	must(t, c.policy(a.self.Name, Both))
	namePeer(t, a, b.self.Name, "王工", "编辑")
	path := filepath.Join(a.path, "share", "初稿.txt")
	must(t, os.WriteFile(path, []byte("第一版"), 0600))
	ds, err := a.queueGroup([]groupTarget{queueTarget(b), queueTarget(c)}, "请审阅", []string{"初稿.txt"})
	must(t, err)
	if len(ds) != 2 || ds[0].To != "wang" || ds[0].DisplayName != "王工 · 编辑" ||
		ds[0].State != "queued" || ds[1].State != "awaiting_owner" || ds[0].ID == ds[1].ID {
		t.Fatal(ds)
	}
	must(t, os.WriteFile(path, []byte("第二版"), 0600))
	var first, second Entry
	must(t, readJSON(a.file("sent", ds[0].ID), &first))
	must(t, readJSON(a.file("sent", ds[1].ID), &second))
	if first.Digest == second.Digest || first.PeerFingerprint != queueTarget(b).Pin || second.PeerFingerprint != queueTarget(c).Pin {
		t.Fatal("shared receipt or wrong key")
	}
	// A change of policy after enqueue must not approve the existing copy.
	must(t, a.policy(c.self.Name, Free))
	if !errors.Is(a.authorize(c.self.Name, ds[1].ID, second.Digest, "out"), errApproval) {
		t.Fatal("pending review lost")
	}
	x, _ := pipe(t, a, b, false)
	x.via = "direct"
	deliver(t, x)
	got := a.settleGroup(t.Context(), ds)
	if got[0].State != "delivered" || got[0].Route != "direct" || got[1].State != "awaiting_owner" || ds[0].State != "queued" {
		t.Fatal(got)
	}
	must(t, a.decide(ds[1].ID, "approve"))
	ac, err := a.get(c.self.Name)
	must(t, err)
	ca, err := c.get(a.self.Name)
	must(t, err)
	tx := &transfer{p: a, peer: ac, via: "direct"}
	rx := &transfer{p: c, peer: ca}
	tx.send, rx.send = rx.receive, tx.receive
	deliver(t, tx)
	if got := a.settleGroup(t.Context(), ds); got[1].State != "awaiting_peer" || len(c.log("", 1, true)) != 0 {
		t.Fatal(got)
	}
	must(t, c.decide(ds[1].ID, "approve"))
	deliver(t, tx)
	for i, recipient := range []*Profile{b, c} {
		var e Entry
		must(t, readJSON(recipient.file("inbox", ds[i].ID), &e))
		if e.Message.Text != "请审阅" || len(e.Message.Files) != 1 || string(e.Message.Files[0].Bytes) != "第一版" || e.Message.To != recipient.self.Name {
			t.Fatal("wrong content delivered")
		}
	}
	if got := a.settleGroup(t.Context(), ds); got[0].State != "delivered" || got[1].State != "delivered" {
		t.Fatal(got)
	}
}

func TestGroupQueueUnavailableMembers(t *testing.T) {
	a, b, c := queueFriends(t)
	must(t, a.policy(b.self.Name, Blocked))
	unknown := groupTarget{"unknown", hash(nil)}
	for _, target := range []groupTarget{queueTarget(b), unknown, {"wang", ""}, {"wang", hash(nil)}} {
		ds, err := a.queueGroup([]groupTarget{target, queueTarget(c)}, "one", nil)
		must(t, err)
		if len(ds) != 2 || ds[0].State != "unavailable" || ds[0].ID != "" || ds[1].State != "queued" {
			t.Fatal(ds)
		}
		must(t, a.cancel(ds[1].ID))
		if got := a.settleGroup(t.Context(), ds); got[1].State != "cancelled" {
			t.Fatal(got)
		}
		must(t, a.policy(b.self.Name, Free))
	}
	if _, err := a.get(unknown.Name); err == nil {
		t.Fatal("group granted a contact")
	}
	if n := len(names(filepath.Join(a.path, "sent"))); n != 4 {
		t.Fatalf("%d copies", n)
	}
}

func TestGroupQueuePreflight(t *testing.T) {
	a, b, c := queueFriends(t)
	targets := []groupTarget{queueTarget(b), queueTarget(c)}
	share := filepath.Join(a.path, "share")
	must(t, os.WriteFile(filepath.Join(share, "small"), []byte("x"), 0600))
	must(t, os.WriteFile(filepath.Join(share, "large"), nil, 0600))
	must(t, os.Truncate(filepath.Join(share, "large"), MaxFileBytes))
	for _, tc := range []struct {
		text  string
		files []string
	}{
		{"", nil},
		{strings.Repeat("x", MaxText+1), nil},
		{"x", []string{"../identity.json"}},
		{"x", []string{"small", "small"}},
		{"x", []string{"small", "large"}},
		{"x", []string{"small", "b", "c", "d", "e"}},
	} {
		if ds, err := a.queueGroup(targets, tc.text, tc.files); err == nil || ds != nil {
			t.Fatal("invalid batch accepted", ds)
		}
	}
	if _, err := a.queueGroup(append(targets, targets[0]), "x", nil); err == nil {
		t.Fatal("duplicate recipient")
	}
	if _, err := a.queue("wang", groupPrefix+"reserved", nil); err == nil {
		t.Fatal("direct send used reserved group header")
	}
	for range outboxLimit - 1 {
		must(t, os.WriteFile(a.file("outbox", randomID()), []byte("{}"), 0600))
	}
	if ds, err := a.queueGroup(targets, "x", nil); err == nil || ds != nil {
		t.Fatal("partial fan-out into almost full outbox")
	}
	if len(names(filepath.Join(a.path, "sent"))) != 0 {
		t.Fatal("failed preflight left a sent copy")
	}
	must(t, a.policy(b.self.Name, Blocked))
	ds, err := a.queueGroup(targets, groupPrefix+"event", nil)
	must(t, err)
	if ds[0].State != "unavailable" || ds[1].State != "queued" || len(names(filepath.Join(a.path, "outbox"))) != outboxLimit {
		t.Fatal(ds)
	}
}

func TestGroupQueueCapacityAndLocking(t *testing.T) {
	a, b, c := queueFriends(t)
	targets := []groupTarget{queueTarget(b), queueTarget(c)}
	other, err := openProfile(a.path)
	must(t, err)
	lock, err := a.lockOutbox()
	must(t, err)
	_, groupErr := other.queueGroup(targets, "competing batch", nil)
	_, directErr := other.queue(b.self.Name, "competing direct message", nil)
	lock()
	if !errors.Is(groupErr, errOutboxBusy) || !errors.Is(directErr, errOutboxBusy) {
		t.Fatal("outbox not reserved across profile handles", groupErr, directErr)
	}
	must(t, a.policy(c.self.Name, Both))
	for range pendingLimit {
		must(t, os.WriteFile(a.file("pending", randomID()), []byte("{}"), 0600))
	}
	if ds, err := a.queueGroup(targets, "x", nil); err == nil || ds != nil || len(names(filepath.Join(a.path, "sent"))) != 0 {
		t.Fatal("first copy released before checking review capacity")
	}
	groups, err := other.profileLock(".groups.lock")
	must(t, err)
	defer groups.Close()
	ds, err := a.queueGroup(targets[:1], "x", nil)
	must(t, err)
	if len(ds) != 1 || ds[0].State != "queued" {
		t.Fatal(ds)
	}
}

func TestGroupQueueSettleSharedDeadline(t *testing.T) {
	a, b, c := queueFriends(t)
	ds, err := a.queueGroup([]groupTarget{queueTarget(b), queueTarget(c)}, "x", nil)
	must(t, err)
	before := slices.Clone(ds)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	results := make(chan []GroupDelivery, 1)
	go func() { results <- a.settleGroup(ctx, ds) }()
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	select {
	case got := <-results:
		if got[0].State != "delivered" || got[1].State != "queued" || !slices.Equal(ds, before) {
			t.Fatal(got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ignored caller's deadline")
	}
	// A delivery ID belonging to a different contact cannot establish success.
	ds[0].To = c.self.Name
	if got := a.settleGroup(t.Context(), ds[:1]); got[0].State == "delivered" {
		t.Fatal("receipt reassigned to a different peer")
	}
}
