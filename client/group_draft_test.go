package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	q := GroupDraftQuery{Title: first.Title}
	missing, err := a.groupDraft(t.Context(), g, q)
	must(t, err)
	if missing.State != "not_found" || missing.HeadCount != 0 || missing.VersionCount != 0 || len(missing.Versions) != 0 {
		t.Fatal("unpublished title was visible", missing)
	}
	q.PostID = messageRef(post.PostID)
	if _, err := a.groupDraft(t.Context(), g, q); !errors.Is(err, errDraftVersion) {
		t.Fatal("unpublished revision was available", err)
	}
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
	page, err := a.groupDraft(t.Context(), g, GroupDraftQuery{Title: "Draft"})
	must(t, err)
	if page.State != "parallel" || page.VersionCount != 3 || page.HeadCount != 2 || len(page.Versions) != 2 {
		t.Fatal("cancelled merge changed exact title lookup", page)
	}
	for _, v := range page.Versions {
		if !v.Current || v.PostID != left.PostID && v.PostID != right.PostID {
			t.Fatal("unexpected branch", v)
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
		page, err := a.groupDraft(t.Context(), g, GroupDraftQuery{Title: "Draft"})
		must(t, err)
		if page.State != "single" || page.HeadCount != 1 || len(page.Versions) != 1 || page.Versions[0].FileCount != 1 || page.Versions[0].PostID != post.PostID {
			t.Fatal("active draft with a cancelled copy became unavailable", page)
		}
		row := history.Messages[0]
		if row.Unpublished || !slices.Equal(history.Heads["Draft"], []string{post.PostID}) ||
			row.Deliveries[0].State != "cancelled" || row.Deliveries[1].State != state ||
			len(row.Files) != 1 || row.Files[0].SHA256 != hash([]byte("notes")) {
			t.Fatal("one cancelled copy hid another copy or its attachment", row)
		}
	}
	offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Draft", Text: "revision", Parents: []string{post.PostID}})
}

func TestGroupDraftScopeAndIncompleteHistory(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "News", b.self.Name)
	send := func(title string, parents ...string) GroupChange {
		return offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: title, Text: "draft text", Parents: parents})
	}
	g, err := a.findGroup(room.ID)
	must(t, err)
	q := GroupDraftQuery{Title: "Issue"}
	root := send("Issue")
	branch := send("Issue", root.PostID)
	other := send("Issue·Art")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.groupDraft(ctx, g, q); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	private := *g
	private.privatePeer = b.self.Name
	if _, err := a.groupDraft(t.Context(), &private, q); err == nil {
		t.Fatal("accepted private task state")
	}
	// Damage an unrelated original. Reading Issue must still work.
	must(t, os.Rename(a.file("sent", other.Deliveries[0].ID), filepath.Join(a.path, "art-unavailable")))
	page, err := a.groupDraft(t.Context(), g, q)
	must(t, err)
	if page.HeadCount != 1 || len(page.Versions) != 1 || page.Versions[0].PostID != branch.PostID {
		t.Fatal(page)
	}
	// A missing ancestor of this exact title makes its history incomplete.
	must(t, os.Rename(a.file("sent", root.Deliveries[0].ID), filepath.Join(a.path, "root-unavailable")))
	if incomplete, err := a.groupDraft(t.Context(), g, q); err == nil || len(incomplete.Versions) > 0 {
		t.Fatal("claimed a partial history was complete")
	}
}

func TestGroupDraftHelp(t *testing.T) {
	for _, args := range [][]string{{"group", "--help"}, {"help", "group"}, {"as", "editor", "group", "--help"}} {
		if h := cliHelp(args); h != groupUsage || !strings.Contains(h, "group draft GROUP") || !strings.Contains(h, `{"title":"Switch chats"}`) {
			t.Fatal("missing group help", args)
		}
	}
	if cliHelp([]string{"group", "send", "--help"}) != "" {
		t.Fatal("interpreted group name as a help command")
	}
}

func TestGroupDraftNoReceiptAfterCancellation(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Editorial", b.self.Name)
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	post := func(text string, parents ...string) GroupChange {
		return offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Guide", Text: text, Parents: parents})
	}
	root := post("Original")
	deliver(t, x)
	change := post("Revised", root.PostID)
	x, _ = pipe(t, a, b, true)
	deliver(t, x)
	if offeredCopy(t, a, change, b).State != "awaiting_receipt" {
		t.Fatal("expected lost acknowledgement")
	}
	must(t, a.cancel(change.Deliveries[0].ID))
	for _, p := range []*Profile{a, b} {
		g, err := p.findGroup(room.ID)
		must(t, err)
		for _, id := range []string{root.PostID, change.PostID} {
			history, err := p.groupHistory(g, id)
			must(t, err)
			row := history.Messages[0]
			if row.Unpublished || !slices.Equal(history.Heads["Guide"], []string{change.PostID}) {
				t.Fatal("sender rolled back a copy the recipient could have saved", history)
			}
			if p == a && id == change.PostID && (row.Deliveries[0].State != "cancelled" || !row.Deliveries[0].DeliveryUncertain) {
				t.Fatal("stopped retries turned into a receipt", row.Deliveries)
			}
		}
		result := readDraftTool(t, p, room.ID, "Guide", "", "")
		if len(result.Versions) != 1 || result.VersionCount != 2 || result.Versions[0].PostID != change.PostID || result.Versions[0].DeliveryUncertain != (p == a) {
			t.Fatal("lost revision or incorrect confirmation", result)
		}
	}
	if _, err := a.changeGroup(GroupInput{Action: "send", Group: room.ID, Title: "Guide", Text: "Another root"}); err == nil {
		t.Fatal("allowed duplicate after cancellation")
	}
}
func TestGroupDraftParentLimit(t *testing.T) {
	a, _ := friends(t)
	parents := make([]string, maxGroupMembers+1)
	for i := range parents {
		parents[i] = randomID()
	}
	if _, err := a.groupAction(t.Context(), GroupInput{Action: "send", Group: "News", Title: "Guide", Text: "Merged", Parents: parents}); err == nil || !strings.Contains(err.Error(), "16 parents") {
		t.Fatal("expected guidance for a large merge", err)
	}
}
