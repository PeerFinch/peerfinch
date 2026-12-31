package main

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestOvernightFullReceiverApprovalQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := friends(t)
		room := newGroupTest(t, a, "Team", b.self.Name)
		x, _ := pipe(t, a, b, false)
		deliver(t, x) // Deliver the roster before requiring approval.
		must(t, b.policy(a.self.Name, Both))

		// Outgoing drafts share the receiver's approval slots. None can
		// be retired to make room for a new incoming offer.
		var drafts []string
		for range pendingLimit {
			e, err := b.queue(a.self.Name, "Needs approval", nil)
			must(t, err)
			drafts = append(drafts, e.Message.ID)
		}
		path := filepath.Join(a.path, "share", "report.txt")
		must(t, os.WriteFile(path, []byte("original"), 0600))
		e, err := a.queue(b.self.Name, "For tomorrow", []string{"report.txt"})
		must(t, err)
		must(t, os.Remove(path))
		post, err := a.changeGroup(GroupInput{Action: "send", Group: room.ID, Text: "Team update"})
		must(t, err)
		file, group := e.Message.ID, post.Deliveries[0].ID

		time.Sleep(12 * time.Hour)
		a, err = openProfile(a.path)
		must(t, err)
		b, err = openProfile(b.path)
		must(t, err)
		x, _ = pipe(t, a, b, false)
		for range 4 {
			deliver(t, x)
		}
		for _, id := range []string{file, group} {
			var sent Entry
			must(t, readJSON(a.file("sent", id), &sent))
			if sent.State != "awaiting_peer" || !a.regularMessage("outbox", id) ||
				b.regularMessage("pending", id) || b.regularMessage("decisions", id) || b.regularMessage("inbox", id) {
				t.Fatalf("full approval queue must leave original offer retryable, got %s", sent.State)
			}
		}
		for _, id := range drafts[:2] {
			must(t, b.decide(id, "deny"))
		}
		for range 2 {
			deliver(t, x)
		}
		if len(names(filepath.Join(b.path, "pending"))) != pendingLimit ||
			b.regularMessage("inbox", file) || b.regularMessage("inbox", group) {
			t.Fatal("expected two new approval requests and no bodies")
		}
		must(t, b.decide(file, "approve"))
		must(t, b.decide(group, "deny"))
		for range 2 {
			deliver(t, x)
		}
		var received, denied Entry
		must(t, readJSON(b.file("inbox", file), &received))
		must(t, readJSON(a.file("sent", group), &denied))
		if received.Digest != e.Digest || len(received.Message.Files) != 1 || string(received.Message.Files[0].Bytes) != "original" ||
			denied.State != "refused" || b.regularMessage("inbox", group) || len(names(filepath.Join(a.path, "outbox"))) != 0 {
			t.Fatal("lost the saved file or ignored the group refusal")
		}
	})
}
