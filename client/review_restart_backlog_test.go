package main

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestScopedBacklogApproval(t *testing.T) {
	for _, end := range []string{"active", "expired", "peer_cancelled"} {
		t.Run(end, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := localReviewers(t)
				must(t, a.policy(b.self.Name, Send))
				code := reviewPair(t, a, b)
				time.Sleep(23 * time.Hour)
				id := reviewMsg(t, a, "NO_EXPORT approval", "ask", code, "--to", b.self.Name, "--foreground", "1").entry.Message.ID
				switch end {
				case "expired":
					// The invitation is closed but the owner's approval itself is only an hour old.
					time.Sleep(time.Hour + time.Second)
				case "peer_cancelled":
					runReview(t, b, "cancel", code)
				}
				p, err := namedProfile(a.self.Name)
				must(t, err)
				rows, err := pendingRows(p, time.Now())
				must(t, err)
				f := runFollow(t, p)
				if len(f.Deliveries) != 1 || f.Deliveries[0].ID != id {
					t.Fatal("missing delivery")
				}
				d := f.Deliveries[0]
				approve := func() error {
					return selectAgent(t.Context(), []string{"as", p.self.Name, "approve", id}, nil, io.Discard)
				}
				if end == "active" {
					if d.State != "awaiting_owner" || len(rows) != 1 || rows[0].ID != id || rows[0].Expired || rows[0].Review == nil || rows[0].Review.State != d.State {
						t.Fatal("lost an active approval")
					}
					must(t, approve())
					if got := runFollow(t, p).Deliveries[0]; got.State != "queued" || got.Next != "review_foreground" {
						t.Fatal("approval changed transport")
					}
					return
				}
				if d.Next != "check_delivery" || (d.State != "expired" && d.State != "interrupted") {
					t.Fatal("closed question is still actionable")
				}
				for _, row := range rows {
					if row.ID == id && !row.Expired && (row.Review == nil || row.Review.State == "awaiting_owner") {
						t.Error("pending still offers approval for a closed invitation")
					}
				}
				if approve() == nil {
					t.Error("approved an outgoing question after its invitation closed")
				}
				if b.regularMessage("inbox", id) {
					t.Fatal("closed question arrived")
				}
			})
		})
	}
}

func TestScopedBacklogOutbox(t *testing.T) {
	for _, kind := range []string{"ordinary", "active", "expired", "peer_cancelled"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := localReviewers(t)
				var id, code string
				var err error
				if kind == "ordinary" {
					e, eErr := a.queue(b.self.Name, "NO_EXPORT ordinary", nil)
					must(t, eErr)
					id = e.Message.ID
				} else {
					code = reviewPair(t, a, b)
					id = reviewMsg(t, a, "NO_EXPORT foreground", "ask", code, "--to", b.self.Name, "--foreground", "1").entry.Message.ID
				}
				for i := 1; i < outboxLimit; i++ {
					_, err = a.queue(b.self.Name, "NO_EXPORT other", nil)
					must(t, err)
				}
				switch kind {
				case "expired":
					time.Sleep(25 * time.Hour)
				case "peer_cancelled":
					runReview(t, b, "cancel", code)
				}
				p, err := namedProfile(a.self.Name)
				must(t, err)
				_, err = p.queue(b.self.Name, "NO_EXPORT subsequent", nil)
				if err == nil {
					if kind == "ordinary" || kind == "active" || p.regularMessage("outbox", id) || len(names(filepath.Join(p.path, "outbox"))) > outboxLimit {
						t.Fatal("bypassed capacity or discarded an active send")
					}
					return
				}
				msg := err.Error()
				for _, secret := range []string{a.owner, a.self.Name, b.self.Name, id, code, "NO_EXPORT"} {
					if secret != "" && strings.Contains(msg, secret) {
						t.Fatal("full queue error disclosed unrelated private data")
					}
				}
				if kind == "ordinary" || kind == "active" {
					if msg != "outbox full" {
						t.Fatal("ordinary capacity warning implied stale work")
					}
					return
				}
				if msg == "outbox full" {
					t.Error("closed foreground question blocks unrelated mail without recovery guidance")
				}
				// The original sender can free exactly this slot without touching another message.
				must(t, p.cancel(id))
				_, err = p.queue(b.self.Name, "NO_EXPORT subsequent", nil)
				must(t, err)
			})
		})
	}
}
