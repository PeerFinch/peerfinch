package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestGroupDraftRetryAfterRefusal(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "News", b.self.Name, c.self.Name)
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	must(t, a.policy(c.self.Name, Blocked))
	must(t, b.policy(a.self.Name, Both))
	g, err := a.findGroup(room.ID)
	must(t, err)

	first := GroupInput{Action: "send", Group: room.ID, Title: "Draft", Text: "first"}
	post := offerChange(t, a, first)
	deliver(t, x)
	pending, err := a.groupHistory(g, post.PostID)
	must(t, err)
	if pending.Messages[0].Unpublished || !slices.Equal(pending.Heads[first.Title], []string{post.PostID}) {
		t.Fatal("review should keep a draft active", pending)
	}
	if _, err := a.changeGroup(first); err == nil {
		t.Fatal("accepted a duplicate while approval was pending")
	}
	must(t, b.decide(post.Deliveries[0].ID, "deny"))
	deliver(t, x)
	failed, err := a.groupHistory(g, post.PostID)
	must(t, err)
	row := failed.Messages[0]
	if !row.Unpublished || len(failed.Heads) != 0 || row.Text != first.Text ||
		row.Deliveries[0].State != "refused" || row.Deliveries[1].State != "unavailable" {
		t.Fatal("lost a failed draft or its receipts", failed)
	}
	child := first
	child.Parents = []string{post.PostID}
	if _, err := a.changeGroup(child); err == nil {
		t.Fatal("allowed a reference to an unpublished draft")
	}

	must(t, b.policy(a.self.Name, Free))
	retry := offerChange(t, a, first)
	deliver(t, x)
	history, err := a.groupHistory(g, "")
	must(t, err)
	if len(history.Messages) != 2 || !slices.Equal(history.Heads[first.Title], []string{retry.PostID}) {
		t.Fatal("could not restart a failed first draft", history)
	}
	remote, err := b.findGroup(room.ID)
	must(t, err)
	received, err := b.groupHistory(remote, "")
	must(t, err)
	if len(received.Messages) != 1 || received.Messages[0].Unpublished || received.Messages[0].PostID != retry.PostID ||
		!slices.Equal(received.Heads[first.Title], history.Heads[first.Title]) {
		t.Fatal("recipient's first draft disagrees with sender", received)
	}
}

func TestGroupDraftCancelledMergePreservesBranches(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "News", b.self.Name)
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	g, err := a.findGroup(room.ID)
	must(t, err)
	send := func(text string, parents ...string) GroupChange {
		return offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Draft", Text: text, Parents: parents})
	}
	root := send("first")
	deliver(t, x)
	left := send("left", root.PostID)
	deliver(t, x)
	right := send("right", root.PostID)
	deliver(t, x)
	must(t, a.policy(b.self.Name, Send))
	merge := send("merged", left.PostID, right.PostID)
	must(t, a.decide(merge.Deliveries[0].ID, "deny"))
	for _, id := range []string{merge.PostID, root.PostID} {
		// When looking up the root the failed merge is outside the result.
		history, err := a.groupHistory(g, id)
		must(t, err)
		heads := history.Heads["Draft"]
		if len(heads) != 2 || !slices.Contains(heads, left.PostID) || !slices.Contains(heads, right.PostID) {
			t.Fatal("cancelled merge hid live versions", history)
		}
		if row := history.Messages[0]; id == merge.PostID && (!row.Unpublished || row.Deliveries[0].State != "cancelled") {
			t.Fatal("missing cancelled receipt", row)
		}
	}
	retry := send("new merge", left.PostID, right.PostID)
	history, err := a.groupHistory(g, "")
	must(t, err)
	if !slices.Equal(history.Heads["Draft"], []string{retry.PostID}) {
		t.Fatal("merge awaiting owner review should remain active", history)
	}
}

func TestGroupDraftPartialDeliveryRemainsActive(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "News", c.self.Name, b.self.Name)
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	must(t, os.WriteFile(filepath.Join(a.path, "share", "notes.txt"), []byte("notes"), 0600))
	post := offerChange(t, a, GroupInput{
		Action: "send", Group: room.ID, Title: "Draft", Text: "draft", Files: []string{"notes.txt"},
	})
	must(t, a.cancel(post.Deliveries[0].ID))
	g, err := a.findGroup(room.ID)
	must(t, err)
	for _, state := range []string{"queued", "delivered"} {
		if state == "delivered" {
			deliver(t, x)
		}
		history, err := a.groupHistory(g, post.PostID)
		must(t, err)
		row := history.Messages[0]
		if row.Unpublished || !slices.Equal(history.Heads["Draft"], []string{post.PostID}) ||
			row.Deliveries[0].State != "cancelled" || row.Deliveries[1].State != state ||
			len(row.Files) != 1 || row.Files[0].SHA256 != hash([]byte("notes")) {
			t.Fatal("one cancelled copy hid another copy or its attachment", row)
		}
	}
	offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Draft", Text: "revision", Parents: []string{post.PostID}})
}
