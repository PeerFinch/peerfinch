package main

import (
	"errors"
	"io"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// The owner approves the peer and exact text shown from the first observation.
// Changes while that prompt is open must be caught by ask itself.
func TestForegroundAskRechecksAfterStatus(t *testing.T) {
	for _, change := range []string{"identity", "recipient", "cancel", "sender blocks", "reviewer blocks", "sender busy", "reviewer busy", "different review", "owner approval"} {
		t.Run(change, func(t *testing.T) {
			a, b := localReviewers(t)
			code := reviewPair(t, a, b)
			if change == "identity" {
				entryHost(t, entryA)
				must(t, a.rememberHere(t.Context(), io.Discard))
			}
			seen := observeReview(t, a, code, "1")
			if seen.Role != "asker" || seen.State != "accepted" || seen.ForegroundStatus != "accepted" || seen.Self != a.self.Name || seen.Peer != b.self.Name {
				t.Fatal("missing initial recipient")
			}
			to := seen.Peer
			want := errReviewUnavailable
			switch change {
			case "identity":
				entryHost(t, entryB)
				must(t, b.rememberHere(t.Context(), io.Discard))
				want = errChatConflict
			case "recipient":
				to = newOwned(t, "other").self.Name
			case "cancel":
				runReview(t, b, "cancel", code)
			case "sender blocks":
				must(t, a.policy(b.self.Name, Blocked))
			case "reviewer blocks":
				must(t, b.policy(a.self.Name, Blocked))
			case "sender busy", "reviewer busy", "different review":
				target := b
				if change == "sender busy" {
					target = a
				}
				other := ""
				if change == "different review" {
					other = reviewPair(t, a, b)
				}
				lock, err := target.endpointLock()
				must(t, err)
				defer lock.Close()
				if other != "" {
					lease, err := target.profileLock(foregroundLock(reviewKey(other)))
					must(t, err)
					defer lease.Close()
				}
				want = errReviewForegroundBusy
			case "owner approval":
				must(t, a.policy(b.self.Name, Send))
			}
			got := <-startFG(t.Context(), a, "One approved question", "ask", code, "--to", to, "--foreground", "2")
			if len(names(filepath.Join(b.path, "inbox"))) != 0 {
				t.Fatal("question delivered despite changed state")
			}
			if change == "owner approval" {
				must(t, got.err)
				if got.v.ForegroundStatus != "awaiting_owner" || got.v.Receipt == nil || got.v.Receipt.State != "awaiting_owner" {
					t.Fatal("missing new owner decision")
				}
				return
			}
			if !errors.Is(got.err, want) || got.v.Receipt != nil || len(names(filepath.Join(a.path, "sent"))) != 0 || len(names(filepath.Join(a.path, "outbox"))) != 0 {
				t.Fatalf("expected %v and no send, got %v", want, got.err)
			}
		})
	}
}

func TestForegroundAskAfterExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := localReviewers(t)
		code := reviewPair(t, a, b)
		seen := observeReview(t, a, code, "1")
		if seen.ForegroundStatus != "accepted" || seen.Peer != b.self.Name {
			t.Fatal("missing initial recipient")
		}
		time.Sleep(25 * time.Hour)
		got := <-startFG(t.Context(), a, "One approved question", "ask", code, "--to", seen.Peer, "--foreground", "2")
		if !errors.Is(got.err, errReviewUnavailable) || got.v.Receipt != nil || len(names(filepath.Join(a.path, "sent"))) != 0 {
			t.Fatal("stale approval should not queue a question")
		}
	})
}

func TestForegroundAskRechecksPeerApproval(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	seen := observeReview(t, a, code, "1")
	if seen.ForegroundStatus != "accepted" || seen.Peer != b.self.Name {
		t.Fatal("missing initial recipient")
	}
	must(t, b.policy(a.self.Name, Both))
	waiting := startFG(t.Context(), b, "", "read", code, "--foreground", "3")
	awaitFG(t, b, code)
	asking := startFG(t.Context(), a, "One approved question", "ask", code, "--to", seen.Peer, "--foreground", "3")
	reviewer := finishFG(t, waiting)
	asker := finishFG(t, asking)
	if reviewer.ForegroundStatus != "awaiting_owner" || reviewer.Question != nil || asker.ForegroundStatus != "awaiting_peer" ||
		asker.Receipt == nil || asker.Receipt.State != "awaiting_peer" || b.regularMessage("inbox", asker.Receipt.ID) {
		t.Fatal("missing new reviewer decision")
	}
}
