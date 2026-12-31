//go:build linux && !devicecheck

package main

import (
	"os"
	"testing"
)

func TestPendingItemReadScope(t *testing.T) {
	a, b := pendingFriends(t, Both)
	_, y := replyPipe(t, a, b)
	offer, err := b.queue(a.self.Name, "PRIVATE_INCOMING", nil)
	must(t, err)
	deliver(t, y)
	draft, err := a.queue(b.self.Name, "draft", nil)
	must(t, err)
	other, err := a.queue(b.self.Name, "PRIVATE_OTHER", nil)
	must(t, err)
	// The list would fail on this record. A lookup must leave it unopened.
	must(t, os.WriteFile(a.file("sent", other.Message.ID), []byte("{"), 0600))
	in := watchNoteFile(t, a.file("pending", offer.Message.ID))
	out := watchNoteFile(t, a.file("pending", draft.Message.ID))
	sent := watchNoteFile(t, a.file("sent", draft.Message.ID))
	neighbor := watchNoteFile(t, a.file("pending", other.Message.ID))
	broken := watchNoteFile(t, a.file("sent", other.Message.ID))
	body := watchNoteFile(t, b.file("sent", offer.Message.ID))

	rejectPending(t, a, randomID())
	in(false)
	out(false)
	sent(false)
	inspectPending(t, a, draft.Message.ID)
	in(false)
	out(true)
	sent(true)
	inspectPending(t, a, offer.Message.ID)
	in(true)
	out(false)
	sent(false)
	// Neither a pending record nor its draft can redirect a lookup.
	for _, dir := range []string{"sent", "pending"} {
		path := a.file(dir, draft.Message.ID)
		must(t, os.Remove(path))
		must(t, os.Symlink(a.file(dir, other.Message.ID), path))
		rejectPending(t, a, draft.Message.ID)
	}
	neighbor(false)
	broken(false)
	body(false)
}
