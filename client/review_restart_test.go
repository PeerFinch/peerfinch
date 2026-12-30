package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestScopedRestartMixedDeliveries(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	question := reviewMsg(t, a, "NO_EXPORT private", "ask", code, "--to", b.self.Name, "--foreground", "1").entry
	plain, err := a.queue(b.self.Name, "NO_EXPORT ordinary", nil)
	must(t, err)
	p, err := namedProfile(a.self.Name)
	must(t, err)
	// The two sends share the same peer and offline sender, but not a way to resume.
	check := func(ordinary string) {
		t.Helper()
		remaining := map[string]string{question.Message.ID: "review_foreground", plain.Message.ID: ordinary}
		for _, d := range runFollow(t, p).Deliveries {
			want, ok := remaining[d.ID]
			if !ok || d.Next != want {
				t.Fatalf("mixed queues: got %q, want %q", d.Next, want)
			}
			delete(remaining, d.ID)
		}
		if len(remaining) != 0 {
			t.Fatal("lost pending send")
		}
	}
	check("start_sender")
	lock, err := p.endpointLock()
	must(t, err)
	defer lock.Close()
	check("keep_both_online")
}

func TestScopedRestartClosed(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		expired, lostReceipt bool
		want                 string
	}{
		{"expired", true, false, "expired"},
		{"peer_cancelled", false, false, "interrupted"},
		{"expired_without_receipt", true, true, "awaiting_receipt"},
		{"cancelled_without_receipt", false, true, "awaiting_receipt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := localReviewers(t)
				code := reviewPair(t, a, b)
				// The invitation expires before this late message becomes a day old.
				time.Sleep(23 * time.Hour)
				id := reviewMsg(t, a, "NO_EXPORT question", "ask", code, "--to", b.self.Name, "--foreground", "1").entry.Message.ID
				if tc.lostReceipt {
					// The recipient saved the body but the sender did not receive the receipt.
					var x, y *transfer
					x = scopedTestStream(t, a, b, code, func(f frame) error { return y.receive(f) })
					y = scopedTestStream(t, b, a, code, func(f frame) error {
						if f.Type == "ack" {
							return nil
						}
						return x.receive(f)
					})
					deliver(t, x)
					if runReview(t, a, "read", code).Question.State != "awaiting_receipt" || runReview(t, b, "read", code).Question.ID != id {
						t.Fatal("lost receipt fixture")
					}
				}
				if tc.expired {
					time.Sleep(time.Hour + time.Second)
				} else {
					runReview(t, b, "cancel", code)
				}
				p, err := namedProfile(a.self.Name)
				must(t, err)
				rejectReview(t, p, errReviewUnavailable, "read", code, "--foreground", "1")
				follow := runFollow(t, p)
				page := readRecentReviews(t, p, "")
				history, err := p.sentHistory(b.self.Name, id)
				must(t, err)
				if len(follow.Reviews) != 0 || len(follow.Deliveries) != 1 || len(page.Reviews) != 1 || len(history.Messages) != 1 {
					t.Fatal("closed review remained active or local history disappeared")
				}
				d, r, h := follow.Deliveries[0], page.Reviews[0], history.Messages[0]
				if d.ID != id || r.QuestionID != id || h.ID != id || d.State != tc.want || h.State != tc.want || r.State != tc.want || d.Next != "check_delivery" {
					t.Fatalf("follow=%s next=%s recent=%s history=%s want=%s", d.State, d.Next, r.State, h.State, tc.want)
				}
				hint := h.PendingDelivery
				if tc.lostReceipt {
					if !b.regularMessage("inbox", id) || hint == nil || hint.NextAction != "check_delivery" || !strings.Contains(hint.Notice, "may already have saved") {
						t.Fatal("lost receipt was treated as a failed delivery or a retry")
					}
					// A fresh invitation must never recover the earlier send.
					reviewPair(t, p, b)
					if next := runFollow(t, p).Deliveries[0]; next.ID != id || next.Next != "check_delivery" || next.State != tc.want {
						t.Fatal("new invitation revived an old delivery")
					}
				} else if hint != nil && hint.NextAction != "check_delivery" {
					t.Fatal("recommended an invalid recovery")
				}
			})
		})
	}
}

func TestScopedRestartUnknownReceiver(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	for _, c := range []struct {
		p    *Profile
		want string
	}{{a, "self_unknown"}, {b, "peer_unknown"}} {
		path := filepath.Join(c.p.path, endpointLockFile)
		must(t, os.Mkdir(path, 0700))
		if v := observeReview(t, a, code, "1"); v.ForegroundStatus != c.want || (c.p == a && v.Running != nil) || (c.p == b && v.PeerRunning != nil) {
			t.Fatal("unknown receiver reported as stopped or ready")
		}
		rejectReview(t, a, errReviewForegroundBusy, "read", code, "--foreground", "1")
		must(t, os.Remove(path))
	}
}

func TestScopedRestartSignedInOffline(t *testing.T) {
	a, calls := rosterServer(t, nil)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	must(t, selectAgent(t.Context(), []string{"join", "editor"}, nil, io.Discard))
	b, err := namedProfile("editor")
	must(t, err)
	code := runReview(t, a, "invite").Code
	runReview(t, b, "preview", code)
	runReview(t, b, "accept", code, "--from", a.self.Name)
	if observeReview(t, a, code, "1").ForegroundStatus != "accepted" {
		t.Fatal("not paired")
	}
	read := startFG(t.Context(), b, "", "read", code, "--foreground", "5")
	awaitFG(t, b, code)
	asking := startFG(t.Context(), a, "NO_EXPORT question", "ask", code, "--to", b.self.Name, "--foreground", "5")
	got := finishFG(t, read)
	if got.Question == nil {
		t.Fatal("missing question")
	}
	answered := finishFG(t, startFG(t.Context(), b, "NO_EXPORT answer", "answer", code, "--reply-to", got.Question.ID, "--foreground", "5"))
	if v := finishFG(t, asking); v.Phase != "answer_received" || answered.Phase != "answer_delivered" || v.Answer == nil || answered.Receipt == nil || v.Answer.ID != answered.Receipt.ID {
		t.Fatal("missing local answer")
	}
	p, err := namedProfile(a.self.Name)
	must(t, err)
	follow := runFollow(t, p)
	page := readRecentReviews(t, p, "")
	if len(follow.Reviews) != 1 || follow.Reviews[0].Reply != answered.Receipt.ID || len(page.Reviews) != 1 || page.Reviews[0].ReviewAnswerID != answered.Receipt.ID {
		t.Fatal("restart lost the formal answer")
	}
	if calls.Load() != 0 || p.running() || b.running() {
		t.Fatal("foreground review started a receiver or refreshed the account")
	}
	// Positive control for the synthetic session and request counter.
	p.listedContacts(t.Context(), nil)
	if calls.Load() == 0 {
		t.Fatal("account fixture did not register an explicit refresh")
	}
}
