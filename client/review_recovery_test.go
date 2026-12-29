package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Exercise the same recovery path in each direction, always with a real
// delivered question before the reviewer attempts to answer.
func reviewRecoveryPair(t *testing.T, part string) (from, to *Profile, link *transfer, args []string) {
	t.Helper()
	f := localChecks(t)
	code := reviewPair(t, f.a, f.b)
	ask := []string{"ask", code, "--to", f.b.self.Name}
	if part == "question" {
		return f.a, f.b, f.x, ask
	}
	id := reviewMsg(t, f.a, "One test?", ask...).entry.Message.ID
	deliver(t, f.x)
	return f.b, f.a, f.y, []string{"answer", code, "--reply-to", id}
}

func TestReviewRecoveryPendingCapacity(t *testing.T) {
	for _, part := range []string{"question", "answer"} {
		t.Run(part, func(t *testing.T) {
			from, to, link, args := reviewRecoveryPair(t, part)
			must(t, from.policy(to.self.Name, Both))
			var last string
			for range pendingLimit {
				last = randomID()
				if err := from.authorize(to.self.Name, last, hash([]byte(last)), "in"); !errors.Is(err, errApproval) {
					t.Fatal("failed to populate incoming approval requests", err)
				}
			}
			path := filepath.Join(from.owner, reviewFile)
			before := reviewBytes(t, path)
			req, err := parseReview(args)
			must(t, err)
			req.text = "Approved wording"
			if _, err := from.reviewAction(t.Context(), req); err == nil || !strings.Contains(err.Error(), "pending review limit") {
				t.Fatal("expected a capacity error", err)
			}
			if !bytes.Equal(before, reviewBytes(t, path)) || len(names(filepath.Join(from.path, "sent"))) != 0 ||
				len(names(filepath.Join(from.path, "outbox"))) != 0 {
				t.Fatal("capacity rejection used up a review or created a send")
			}
			// Free one slot and reopen the profile. Reading cannot trigger a send.
			must(t, from.decide(last, "deny"))
			from, err = namedProfile(from.self.Name)
			must(t, err)
			read := runReview(t, from, "read", args[1])
			if read.Answer != nil || part == "question" && read.Question != nil || part == "answer" && read.Question == nil {
				t.Fatal("lost the original review after freeing a slot")
			}
			send := reviewMsg(t, from, req.text, args...)
			id := send.entry.Message.ID
			if send.Reused || send.entry.State != "awaiting_owner" {
				t.Fatal("missing approval request for the newly queued review")
			}
			// The queue is full again. It must still be possible to inspect the original ID.
			if again := reviewMsg(t, from, req.text, args...); !again.Reused || again.entry.Message.ID != id {
				t.Fatal("created a second send while approval was pending")
			}
			deliver(t, link)
			if to.regularMessage("inbox", id) {
				t.Fatal("sent without approval")
			}
			must(t, from.decide(id, "approve"))
			deliver(t, link)
			if !to.regularMessage("inbox", id) || len(names(filepath.Join(from.path, "sent"))) != 1 {
				t.Fatal("expected exactly one approved send")
			}
		})
	}
}

func TestReviewRecoveryUnknownReceiver(t *testing.T) {
	for _, part := range []string{"question", "answer"} {
		t.Run(part, func(t *testing.T) {
			from, to, _, args := reviewRecoveryPair(t, part)
			req, err := parseReview(args)
			must(t, err)
			req.text = "Approved wording"
			path := filepath.Join(from.owner, reviewFile)
			before := reviewBytes(t, path)
			for _, endpoint := range []*Profile{from, to} {
				marker := filepath.Join(endpoint.path, connectorFile)
				must(t, os.WriteFile(marker, []byte(`"`+connectorMarker+`" {}`), 0600))
				v := runReview(t, from, "status", args[1])
				if endpoint == from && v.ConnectorVersion != "unknown" || endpoint == to && v.PeerConnectorVersion != "unknown" {
					t.Fatal("damaged receiver reported as current")
				}
				if _, err := from.reviewAction(t.Context(), req); err == nil || !bytes.Equal(before, reviewBytes(t, path)) {
					t.Fatal("unknown receiver allowed a new review send")
				}
				must(t, writeJSON(marker, connectorMarker))
			}
			if r := reviewMsg(t, from, req.text, args...); r.Reused {
				t.Fatal("receiver failure reserved a message ID")
			}
		})
	}
}

func TestReviewRecoveryUnavailableLock(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	lock := filepath.Join(b.path, endpointLockFile)
	must(t, os.Mkdir(lock, 0700))
	if v := runReview(t, a, "status", code); v.PeerRunning != nil {
		t.Fatal("unreadable lock reported as a stopped receiver")
	}
	args := []string{"ask", code, "--to", b.self.Name}
	req, err := parseReview(args)
	must(t, err)
	req.text = "Approved wording"
	if _, err := a.reviewAction(t.Context(), req); err == nil {
		t.Fatal("queued to a receiver with an unreadable lock")
	}
	must(t, os.Remove(lock))
	if got := reviewMsg(t, a, req.text, args...); got.Reused || got.entry.State != "queued" {
		t.Fatal("genuinely stopped receiver cannot resume offline queueing")
	}
}

func TestReviewRecoveryLostOutbox(t *testing.T) {
	for _, phase := range []string{"awaiting_peer", "awaiting_receipt", "awaiting_peer_upgrade"} {
		t.Run(phase, func(t *testing.T) {
			from, to, link, args := reviewRecoveryPair(t, "answer")
			switch phase {
			case "awaiting_peer":
				must(t, to.policy(from.self.Name, Both))
			case "awaiting_receipt":
				send := link.send
				// Drop the finish frame after the sender records its attempt.
				link.send = func(packet frame) error {
					if packet.Type == "finish" {
						return nil
					}
					return send(packet)
				}
			case "awaiting_peer_upgrade":
				link.replies = false
			}
			req, err := parseReview(args)
			must(t, err)
			req.text = "Approved wording"
			sent := reviewMsg(t, from, req.text, args...)
			id := sent.entry.Message.ID
			deliver(t, link)
			if v := runReview(t, from, "read", args[1]); v.Answer.State != phase || v.Phase != "answer_unconfirmed" {
				t.Fatal("misreported active queue", v.Answer)
			}
			must(t, os.Remove(from.file("outbox", id)))
			if v := runReview(t, from, "read", args[1]); v.Answer.State != "interrupted" || v.Phase != "answer_interrupted" {
				t.Fatal("missing outbox still reported as active", v.Answer)
			}
			if _, err := from.reviewAction(t.Context(), req); !errors.Is(err, errReviewStopped) {
				t.Fatal("lost queue did not stop a repeated answer", err)
			}
		})
	}
}
