package main

import (
	"errors"
	"io"
	"path/filepath"
	"sync"
	"testing"
)

func TestChatChoiceAtSendCommit(t *testing.T) {
	identityChat(t)
	a, b := newOwned(t, "lin"), newOwned(t, "wang")
	must(t, b.policy("lin", Send))
	// Acquiring the outbox lock starts a cancellable wait. Confirm a
	// different identity at that point, after the send has been parsed.
	ctx := chatChoiceDuringRead{Context: t.Context(), choose: sync.OnceFunc(func() { must(t, a.rememberHere(t.Context(), io.Discard)) })}
	if _, err := b.queueSend(ctx, SendInput{To: "@lin", Text: "wrong sender"}, nil, false); !errors.Is(err, errChatConflict) {
		t.Fatalf("send crossed an identity change: %v", err)
	}
	for _, dir := range []string{"sent", "pending", "outbox"} {
		if len(names(filepath.Join(b.path, dir))) != 0 {
			t.Fatalf("rejected request wrote %s", dir)
		}
	}
}
