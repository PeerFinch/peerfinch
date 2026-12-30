package main

import (
	"bytes"
	"path/filepath"
	"testing"
)

// These two losses give the sender the same awaiting_receipt state.
// Only a lost acknowledgement leaves the formal answer on the asker's device.
func TestReviewEntryRequiresLocalAnswer(t *testing.T) {
	for _, tc := range []struct {
		name, state   string
		saved, closed bool
	}{
		{"queued", "queued", false, false},
		{"owner_approval", "awaiting_owner", false, false},
		{"sender_declined", "cancelled", false, false},
		{"recipient_approval", "awaiting_peer", false, false},
		{"refused", "refused", false, false},
		{"lost_finish", "awaiting_receipt", false, false},
		{"lost_ack", "awaiting_receipt", true, false},
		{"delivered", "delivered", true, false},
		{"asker_closed", "queued", false, true},
		{"reviewer_closed", "queued", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := localReviewers(t)
			code := reviewPair(t, a, b)
			move := func(from, to *Profile, drop string) {
				t.Helper()
				var x, y *transfer
				x = scopedTestStream(t, from, to, code, func(f frame) error {
					if f.Type == drop {
						return nil
					}
					return y.receive(f)
				})
				y = scopedTestStream(t, to, from, code, func(f frame) error {
					if f.Type == drop {
						return nil
					}
					return x.receive(f)
				})
				deliver(t, x)
			}
			q := reviewMsg(t, a, "NO_EXPORT question", "ask", code, "--to", b.self.Name, "--foreground", "1").entry.Message.ID
			move(a, b, "")
			if tc.name == "owner_approval" || tc.name == "sender_declined" {
				must(t, b.policy(a.self.Name, Send))
			}
			if tc.name == "recipient_approval" || tc.name == "refused" {
				must(t, a.policy(b.self.Name, Both))
			}
			id := reviewMsg(t, b, "NO_EXPORT answer", "answer", code, "--reply-to", q, "--foreground", "1").entry.Message.ID
			switch tc.name {
			case "sender_declined":
				must(t, b.decide(id, "deny"))
			case "recipient_approval", "refused":
				move(b, a, "")
				if tc.name == "refused" {
					must(t, a.decide(id, "deny"))
					move(b, a, "")
				}
			case "lost_finish":
				move(b, a, "finish")
			case "lost_ack":
				move(b, a, "ack")
			case "delivered":
				move(b, a, "")
			}
			if v := runReview(t, b, "read", code); v.Answer == nil || v.Answer.State != tc.state {
				t.Fatalf("missing reviewer fixture %s", tc.state)
			}
			view := runReview(t, a, "read", code)
			if tc.saved {
				if view.Phase != "answer_received" || view.Answer == nil || view.Answer.ID != id || view.Answer.ReplyTo != q {
					t.Fatal("missing exact formal answer")
				}
			} else if view.Phase != "waiting_for_answer" || view.Answer != nil {
				t.Fatal("a reservation became local evidence")
			}
			if tc.closed {
				closer := a
				if tc.name == "reviewer_closed" {
					closer = b
				}
				runReview(t, closer, "cancel", code)
				rejectReview(t, a, errReviewUnavailable, "read", code)
			}
			// Resume the original host after a restart. A new invitation must not
			// replace missing evidence, send mail or consume another identity.
			entryHost(t, entryA)
			target, _ := inspectChat("")
			must(t, target.saveIdentity(a))
			if tc.saved || tc.closed {
				v := enterReview(t, "invite", "--create-if-missing")
				if v.CreatedIdentity || v.Self != a.self.Name || v.Code == "" || v.Code == code || v.State != "waiting" {
					t.Fatal("could not start a fresh review")
				}
			} else {
				path := filepath.Join(a.owner, reviewFile)
				before := reviewBytes(t, path)
				denyEntry(t, errReviewInProgress, "invite", "--create-if-missing")
				if !bytes.Equal(before, reviewBytes(t, path)) {
					t.Fatal("retry changed the invitation book")
				}
			}
			entryCount(t, 2)
		})
	}
}
