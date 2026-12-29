package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestWaitingForBackgroundReceiver(t *testing.T) {
	a, b := friends(t)
	q, err := a.queue(b.self.Name, "Tomorrow's review", nil)
	must(t, err)
	a.owner = t.TempDir()
	peer := b.self.Name
	id := randomID()
	write := func(file string, value any) { must(t, writeJSON(filepath.Join(a.path, file), value)) }
	write(startFile, id)
	write(readyFile, id)
	if a.backgroundWaiting(peer) {
		t.Fatal("files left by a dead endpoint are not a receiver")
	}
	lock, err := a.endpointLock()
	must(t, err)
	defer lock.Close()
	write(readyFile, randomID())
	if a.backgroundWaiting(peer) {
		t.Fatal("a lock and mismatched receiver IDs are not enough")
	}
	write(readyFile, id)
	for _, route := range []string{"local", "direct", "relay"} {
		write(".routes.json", map[string]string{peer: route})
		if a.backgroundWaiting(peer) {
			t.Fatalf("a %s connection may be transferring the file", route)
		}
	}
	write(".routes.json", map[string]string{"another": "direct"})
	if !a.backgroundWaiting(peer) {
		t.Fatal("a different contact's route must not delay this receipt")
	}
	write(".routes.json", map[string]string{peer: "retrying"})
	if !a.backgroundWaiting(peer) {
		t.Fatal("the receiver will keep retrying a disconnected contact")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	got := a.waitForReceipt(ctx, q, time.After(0))
	if ctx.Err() != nil || got.State != "queued" || got.Message.ID != q.Message.ID {
		t.Fatal("expected an early, still queued receipt for the same message")
	}
	a.enableConnections()
	if a.backgroundWaiting(peer) {
		t.Fatal("a one-shot sender must keep its connection attempt alive")
	}
}

func TestWaitingDoesNotOverrideReceipt(t *testing.T) {
	a, b := friends(t)
	q, err := a.queue(b.self.Name, "question", nil)
	must(t, err)
	x, _ := pipe(t, a, b, false)
	deliver(t, x)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if got := a.waitForReceipt(ctx, q, time.After(0)); got.State != "delivered" || got.Message.ID != q.Message.ID {
		t.Fatal("the saved delivery receipt takes precedence over a queued result")
	}
}
