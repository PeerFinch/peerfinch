//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// A private friend outside this login's account. Transfers use in-memory
// frames only. Run inspection through the named-agent CLI dispatcher.
func pendingFriends(t *testing.T, policy string) (*Profile, *Profile) {
	t.Helper()
	target := identityChat(t)
	a := newOwned(t, "lin")
	must(t, target.saveIdentity(a))
	b, err := initProfile(t.TempDir(), "wang")
	must(t, err)
	exchangeCall(t, exchangeInput(b.card(), policy), "as", a.self.Name, "exchange", "add", "--approved")
	must(t, b.add(a.card()))
	return a, b
}

func pendingCommand(t *testing.T, p *Profile, args ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), append([]string{"as", p.self.Name, "pending"}, args...), nil, &out))
	return out.Bytes()
}

func inspectPending(t *testing.T, p *Profile, id string) approvalRow {
	t.Helper()
	data := pendingCommand(t, p, id)
	var row approvalRow
	must(t, json.Unmarshal(data, &row))
	if row.ID != id {
		t.Fatal("wrong approval request")
	}
	// Reject any extra fields, including a second preview or raw file bytes.
	expected, err := json.Marshal(row)
	must(t, err)
	var compact bytes.Buffer
	must(t, json.Compact(&compact, data))
	if !bytes.Equal(compact.Bytes(), expected) {
		t.Fatal("unexpected approval fields")
	}
	return row
}

func rejectPending(t *testing.T, p *Profile, args ...string) {
	t.Helper()
	var out bytes.Buffer
	err := selectAgent(t.Context(), append([]string{"as", p.self.Name, "pending"}, args...), nil, &out)
	if err == nil || out.Len() != 0 || strings.Contains(err.Error(), "PRIVATE_") || strings.Contains(err.Error(), p.path) {
		t.Fatal("failed lookup returned approval data")
	}
}

func TestPendingItemMatchesListAndLeavesState(t *testing.T) {
	a, b := pendingFriends(t, Send)
	_, y := replyPipe(t, a, b)
	question, err := b.queue(a.self.Name, "PRIVATE_PARENT", nil)
	must(t, err)
	deliver(t, y)
	const file = "snapshot.txt"
	payload := []byte("PRIVATE_FILE")
	path := filepath.Join(a.path, "share", file)
	must(t, os.WriteFile(path, payload, 0600))
	e, err := a.queueDirect(t.Context(), b.self.Name, "", "One reply.\n只回复一次。", []string{file}, question.Message.ID)
	must(t, err)
	must(t, os.WriteFile(path, []byte("changed"), 0600))
	other, err := a.queue(b.self.Name, "PRIVATE_OTHER", nil)
	must(t, err)
	before := taskHistoryDisk(t, a)
	row := inspectPending(t, a, e.Message.ID)
	if row.Direction != "out" || row.Peer != b.self.Name || row.Digest != e.Digest || row.Expired || row.Closed ||
		row.Review == nil || row.Review.ID != row.ID || row.Review.Text != e.Message.Text ||
		row.Review.ReplyTo != question.Message.ID || row.Review.State != "awaiting_owner" ||
		!reflect.DeepEqual(row.Review.Files, []FileView{{Name: file, Size: int64(len(payload)), SHA256: hash(payload)}}) {
		t.Fatal("wrong outgoing message, parent or attachment metadata")
	}
	var list []approvalRow
	must(t, json.Unmarshal(pendingCommand(t, a), &list))
	if len(list) != 2 {
		t.Fatal("no-argument pending lost entries")
	}
	for _, item := range list {
		if !reflect.DeepEqual(item, inspectPending(t, a, item.ID)) {
			t.Fatal("selected approval and list disagree")
		}
	}
	if !reflect.DeepEqual(before, taskHistoryDisk(t, a)) {
		t.Fatal("inspection wrote to the owner's profile")
	}
	// A policy change cannot silently release an existing hold.
	must(t, a.policy(b.self.Name, Free))
	if !reflect.DeepEqual(row, inspectPending(t, a, row.ID)) || !errors.Is(a.authorize(b.self.Name, row.ID, row.Digest, "out"), errApproval) {
		t.Fatal("policy change or read discharged the pending approval")
	}
	must(t, a.decide(row.ID, "approve"))
	rejectPending(t, a, row.ID)
	must(t, a.decide(other.Message.ID, "deny"))
	rejectPending(t, a, other.Message.ID)
	if string(pendingCommand(t, a)) != "[]\n" {
		t.Fatal("empty list format changed")
	}
}

func TestPendingItemIncomingMetadataOnly(t *testing.T) {
	a, b := pendingFriends(t, Both)
	_, y := replyPipe(t, a, b)
	e, err := b.queue(a.self.Name, "PRIVATE_NOT_YET_RECEIVED", nil)
	must(t, err)
	deliver(t, y)
	namePeer(t, a, b.self.Name, "PRIVATE_OWNER", "PRIVATE_LABEL")
	q := Pending{}
	must(t, readJSON(a.file("pending", e.Message.ID), &q))
	row := inspectPending(t, a, q.ID)
	if q.Direction != "in" || q.Peer != b.self.Name || q.Digest != e.Digest ||
		!reflect.DeepEqual(row, approvalRow{Pending: q}) || a.regularMessage("inbox", q.ID) {
		t.Fatal("an incoming offer exposed more than its verified metadata")
	}
	must(t, a.decide(q.ID, "approve"))
	rejectPending(t, a, q.ID)
	// Simulate a completed decision followed by a crash before cleanup.
	must(t, writeJSON(a.file("pending", q.ID), q))
	rejectPending(t, a, q.ID)
	must(t, os.Remove(a.file("pending", q.ID)))
	deliver(t, y)
	if !a.regularMessage("inbox", q.ID) {
		t.Fatal("inspection affected subsequent delivery")
	}
	must(t, os.Remove(a.file("decisions", q.ID)))
	must(t, writeJSON(a.file("pending", q.ID), q))
	rejectPending(t, a, q.ID)
}

func TestPendingItemExpiryAndClosedReview(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := localReviewers(t)
		must(t, a.policy(b.self.Name, Both))
		e, err := a.queue(b.self.Name, "question", nil)
		must(t, err)
		id := randomID()
		if !errors.Is(a.authorize(b.self.Name, id, hash([]byte("incoming")), "in"), errApproval) {
			t.Fatal("no incoming hold")
		}
		code := reviewPair(t, a, b)
		time.Sleep(23 * time.Hour)
		ask := reviewMsg(t, a, "review", "ask", code, "--to", b.self.Name, "--foreground", "1").entry.Message.ID
		if row := inspectPending(t, a, ask); row.Closed || row.Expired || row.Review.State != "awaiting_owner" {
			t.Fatal("live review was closed")
		}
		runReview(t, b, "cancel", code)
		row := inspectPending(t, a, ask)
		if !row.Closed || row.Expired || row.Review.State != "interrupted" {
			t.Fatal("peer cancellation was hidden")
		}
		time.Sleep(time.Hour)
		in := inspectPending(t, a, id)
		out := inspectPending(t, a, e.Message.ID)
		if !in.Expired || in.Closed || in.Review != nil || !out.Expired || !out.Closed || out.Review.State != "expired" {
			t.Fatal("approval expiry does not match the saved request")
		}
		for _, row := range []approvalRow{in, out} {
			if !a.regularMessage("pending", row.ID) || a.decide(row.ID, "approve") == nil {
				t.Fatal("inspection removed or reactivated an expired approval")
			}
		}
	})
}

func TestPendingItemRechecksDuringRead(t *testing.T) {
	a, b := pendingFriends(t, Send)
	e, err := a.queue(b.self.Name, "PRIVATE_IN_FLIGHT", nil)
	must(t, err)
	id := e.Message.ID
	check := func(ctx context.Context) {
		t.Helper()
		var out bytes.Buffer
		err := selectAgent(ctx, []string{"as", a.self.Name, "pending", id}, nil, &out)
		if !errors.Is(err, errPendingItem) || out.Len() != 0 {
			t.Fatal("lookup returned a stale review")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	check(ctx)
	// Inject concurrent changes between preview construction and release.
	check(&groupScanContext{Context: t.Context(), change: func() { must(t, a.policy(b.self.Name, Both)) }})
	check(&groupScanContext{Context: t.Context(), change: func() { must(t, a.decide(id, "approve")) }})
}

func TestPendingItemRejectsInvalidSelection(t *testing.T) {
	a, b := pendingFriends(t, Send)
	e, err := a.queue(b.self.Name, "PRIVATE_SELECTED", nil)
	must(t, err)
	id := e.Message.ID
	other, err := a.queue(b.self.Name, "PRIVATE_OTHER", nil)
	must(t, err)
	for _, bad := range []string{"", "--help", "--all", randomID(), id[:31], id + "0", " " + id, "../" + id,
		strings.Repeat("A", 32), strings.Repeat("g", 32), "@wang", "PRIVATE_SELECTED"} {
		rejectPending(t, a, bad)
	}
	rejectPending(t, a, id, other.Message.ID)
	rejectPending(t, a, id, "--approved")
	path := a.file("pending", id)
	var q Pending
	must(t, readJSON(path, &q))
	for _, change := range []func(*Pending){
		func(v *Pending) { v.ID = other.Message.ID },
		func(v *Pending) { v.Peer = "lin" },
		func(v *Pending) { v.Peer = "missing" },
		func(v *Pending) { v.Digest = other.Digest },
		func(v *Pending) { v.Direction = "in" },
		func(v *Pending) { v.Direction = "anything" },
		func(v *Pending) { v.FirstSeen = 0 },
		func(v *Pending) { v.FirstSeen = time.Now().Add(time.Hour).UnixMilli() },
	} {
		bad := q
		change(&bad)
		must(t, writeJSON(path, bad))
		rejectPending(t, a, id)
	}
	raw, err := json.Marshal(q)
	must(t, err)
	for _, bad := range []string{"{", string(raw) + "{}", `{"peer":"other",` + string(raw[1:]), `{"text":"PRIVATE_OTHER",` + string(raw[1:])} {
		must(t, os.WriteFile(path, []byte(bad), 0600))
		rejectPending(t, a, id)
	}
	must(t, writeJSON(path, q))
	sent := a.file("sent", id)
	for _, change := range []func(*Entry){
		func(v *Entry) { v.Message.Text = "changed" },
		func(v *Entry) { v.PeerFingerprint = hash([]byte("other key")) },
		func(v *Entry) { v.State = "delivered" },
		func(v *Entry) { v.ReceivedAt = 1 },
	} {
		bad := e
		change(&bad)
		must(t, writeJSON(sent, bad))
		rejectPending(t, a, id)
	}
	must(t, os.Remove(sent))
	rejectPending(t, a, id)
	inspectPending(t, a, other.Message.ID)
	must(t, writeJSON(sent, e))
	must(t, writeJSON(a.file("decisions", id), Decision{q, "deny"}))
	rejectPending(t, a, id)
	must(t, os.Remove(a.file("decisions", id)))
	must(t, writeJSON(a.file("contacts", b.self.Name), Contact{cloudCard(t, b.self.Name), Send}))
	rejectPending(t, a, id)
	must(t, writeJSON(a.file("contacts", b.self.Name), Contact{b.card(), Blocked}))
	rejectPending(t, a, id)
	must(t, writeJSON(a.file("contacts", b.self.Name), Contact{b.card(), Send}))
	inspectPending(t, a, id)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	rejectPending(t, a, id) // Ambiguous host session.
}

func TestPendingItemGroupDraft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := localReviewers(t)
		room := newGroupTest(t, a, "News", b.self.Name)
		must(t, a.policy(b.self.Name, Send))
		post := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "Draft"})
		id := post.Deliveries[0].ID
		for _, expired := range []bool{false, true} {
			if expired {
				time.Sleep(24 * time.Hour)
			}
			row := inspectPending(t, a, id)
			if row.Expired != expired || row.Closed != expired || row.Review == nil ||
				row.Review.Text != "Draft" || row.Review.Group == nil || row.Review.Group.ID != room.ID {
				t.Fatal("group draft preview or deadline changed")
			}
		}
	})
}
