package main

import (
	"os"
	"testing"
	"testing/synctest"
	"time"
)

// Deliver the original brief through the normal transfer. The assignee may
// report work over a new connection before the leader recovers the ACK.
func receiptOrderPair(t *testing.T, dropACK bool) (*taskTestChat, *taskTestChat, GroupChange) {
	t.Helper()
	useHome(t)
	a := bindTaskChat(t, newOwned(t, "lin"), "abcdeabc-aabb-1111-2233-0123456789ab")
	b := bindTaskChat(t, newOwned(t, "wang"), testChatID)
	b.state.Dispatch = true
	b.save(t)
	a.enter(t)
	root := privateSendTest(t, a.Profile, "wang", PrivateTaskInput{Op: "assign", Text: "Check the date."})
	x, y := pipe(t, a.Profile, b.Profile, dropACK)
	defer x.close()
	defer y.close()
	x.privateTasks, y.privateTasks = true, true
	deliver(t, x)
	return a, b, root
}

// Return the acceptance so a test can delay just its local index entry.
func receiptOrderStart(t *testing.T, a, b *taskTestChat, id string) GroupChange {
	t.Helper()
	b.enter(t)
	g, err := b.privateChannel("lin")
	must(t, err)
	accepted, err := b.acceptOn(t.Context(), g.latest.Header.ID, id, true, nil, g)
	must(t, err)
	deliverPrivateStep(t, b.Profile, a.Profile, accepted)
	claim, err := b.claimOn(t.Context(), g.latest.Header.ID, id, g)
	must(t, err)
	if !claim.Claimed {
		t.Fatal("missing claim")
	}
	begin := privateSendTest(t, b.Profile, "lin", PrivateTaskInput{Op: "begin", TaskID: id, Text: "Checking the date."})
	deliverPrivateStep(t, b.Profile, a.Profile, begin)
	return accepted
}

func receiptOrderFinish(t *testing.T, a, b *taskTestChat, id string) {
	t.Helper()
	receiptOrderStart(t, a, b, id)
	done := privateSendTest(t, b.Profile, "lin", PrivateTaskInput{Op: "complete", TaskID: id, Text: "Friday.", Evidence: "Checked the calendar."})
	deliverPrivateStep(t, b.Profile, a.Profile, done)
	a.enter(t)
}

func TestPrivateReceiptStoppedRetryKeepsReports(t *testing.T) {
	a, b, root := receiptOrderPair(t, true)
	receiptOrderFinish(t, a, b, root.TaskID)
	check := func(want string) {
		t.Helper()
		r := readReceiptTest(t, a.Profile, "wang", root.TaskID, "result")
		if r.AssigneeDelivery != want || r.BriefDelivered || !r.Accepted || !r.Started || !r.ResultReceived || r.State != "completed" || r.NextAction != "review_result" || r.Outcome != "met" {
			t.Fatal("lost independent reports or inferred a storage ACK", r)
		}
	}
	check("awaiting_receipt")
	// Stop retrying the unacknowledged mail. This is not a task cancel.
	must(t, a.cancelByOwner(t.Context(), root.Deliveries[0].ID))
	check("cancelled")
}

func TestPrivateReceiptClarificationOrder(t *testing.T) {
	for _, tc := range []string{"failed_cancel", "late_accept"} {
		t.Run(tc, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b, root := receiptOrderPair(t, false)
				id := root.TaskID
				b.enter(t)
				q := privateSendTest(t, b.Profile, "lin", PrivateTaskInput{Op: "clarify", TaskID: id, Text: "Which date?"})
				deliverPrivateStep(t, b.Profile, a.Profile, q)
				a.enter(t)
				if tc == "failed_cancel" {
					must(t, a.policy("wang", Send))
					cancel := privateSendTest(t, a.Profile, "wang", PrivateTaskInput{Op: "cancel", TaskID: id, Text: "Stop."})
					must(t, a.decide(cancel.Deliveries[0].ID, "deny"))
					r := readReceiptTest(t, a.Profile, "wang", id, "result")
					if r.State != "clarifying" || r.NextAction != "review_failed_post" || r.Outcome != "attention" {
						t.Fatal("stale question obscured a failed cancellation", r)
					}
					return
				}
				accepted := receiptOrderStart(t, a, b, id)
				a.enter(t)
				g, err := a.privateChannel("wang")
				must(t, err)
				ev := groupEvent{Header: groupHeader{Kind: privateKind, ID: g.latest.Header.ID}, InboxID: accepted.Deliveries[0].ID}
				path := ev.path(a.Profile)
				// Legacy clients could queue several steps. If begin arrives first,
				// the last contiguous question cannot end this wait.
				must(t, os.Rename(path, path+".late"))
				start := time.Now()
				r := readReceiptTest(t, a.Profile, "wang", id, "started")
				if time.Since(start) != 3*time.Second || r.Outcome != "timeout" || r.NextAction != "wait_for_missing_updates" || r.Accepted || r.Started {
					t.Fatal("missing acceptance treated as a new clarification", r)
				}
				must(t, os.Rename(path+".late", path))
				r = readReceiptTest(t, a.Profile, "wang", id, "started")
				if r.Outcome != "met" || !r.Accepted || !r.Started || r.ResultReceived || r.NextAction != "wait_for_result" {
					t.Fatal("late acceptance did not close the gap", r)
				}
			})
		})
	}
}

func TestPrivateReceiptDecisionApproval(t *testing.T) {
	for _, tc := range []struct{ op, state, approval, queued, outcome string }{
		{"cancel", "cancelled", "review_cancellation_approval", "check_cancellation_delivery", "terminal"},
		{"verify", "verified", "review_verification_approval", "check_verification_delivery", "met"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			a, b, root := receiptOrderPair(t, false)
			id := root.TaskID
			if tc.op == "verify" {
				receiptOrderFinish(t, a, b, id)
			}
			must(t, a.policy("wang", Send))
			decision := privateSendTest(t, a.Profile, "wang", PrivateTaskInput{Op: tc.op, TaskID: id, Text: "Owner decision."})
			check := func(next, delivery string) {
				t.Helper()
				r := readReceiptTest(t, a.Profile, "wang", id, "result")
				if r.DecisionDelivery != delivery || r.State != tc.state || !r.BriefDelivered || r.NextAction != next || r.Outcome != tc.outcome || r.ResultReceived != (tc.op == "verify") {
					t.Fatalf("expected %s for %s, got %+v", next, tc.op, r)
				}
			}
			check(tc.approval, "awaiting_owner")
			must(t, a.decide(decision.Deliveries[0].ID, "approve"))
			check(tc.queued, "queued")
			deliverPrivateStep(t, a.Profile, b.Profile, decision)
			check("none", "delivered")
		})
	}
}

func TestPrivateReceiptLateReportAfterStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, root := receiptOrderPair(t, true)
		id := root.TaskID
		must(t, a.cancelByOwner(t.Context(), root.Deliveries[0].ID))
		r := readReceiptTest(t, a.Profile, "wang", id, "delivered")
		if r.State != "blocked" || r.AssigneeDelivery != "cancelled" || r.BriefDelivered || r.Outcome != "attention" {
			t.Fatal("stop before first report", r)
		}
		receiptOrderStart(t, a, b, id)
		a.enter(t)
		start := time.Now()
		r = readReceiptTest(t, a.Profile, "wang", id, "delivered")
		if r.State != "in_progress" || r.AssigneeDelivery != "cancelled" || !r.Accepted || !r.Started || r.BriefDelivered {
			t.Fatal("lost late start report", r)
		}
		if time.Since(start) != 0 || r.Outcome != "attention" {
			t.Error("waited for an ACK that can no longer arrive")
		}
		start = time.Now()
		r = readReceiptTest(t, a.Profile, "wang", id, "result")
		if time.Since(start) != 3*time.Second || r.Outcome != "timeout" {
			t.Error("stopping brief retries should not stop waiting for a later result", r)
		}
		b.enter(t)
		done := privateSendTest(t, b.Profile, "lin", PrivateTaskInput{Op: "complete", TaskID: id, Text: "Friday.", Evidence: "Checked calendar."})
		deliverPrivateStep(t, b.Profile, a.Profile, done)
		a.enter(t)
		r = readReceiptTest(t, a.Profile, "wang", id, "result")
		if r.Outcome != "met" || !r.ResultReceived || r.BriefDelivered || r.AssigneeDelivery != "cancelled" {
			t.Fatal("lost completion after stopping retries", r)
		}
		history := readDeliveryHistory(t, a, "wang", id)
		if history.State != "completed" || history.ResultDelivery != "received" || history.Result != "Friday." {
			t.Fatal("disagreement with task history", history)
		}
	})
}

func TestPrivateReceiptQueuedResult(t *testing.T) {
	a, b, root := receiptOrderPair(t, false)
	receiptOrderStart(t, a, b, root.TaskID)
	b.enter(t)
	res := privateSendTest(t, b.Profile, "lin", PrivateTaskInput{Op: "complete", TaskID: root.TaskID, Text: "Friday.", Evidence: "Checked calendar."})
	check := func(delivery, action string) {
		t.Helper()
		r := privateStatusTest(t, b.Profile, "lin", root.TaskID)
		if r.State != "completed" || r.ResultDelivery != delivery || r.NextAction != action {
			t.Fatalf("status of the result %s, next=%s", r.ResultDelivery, r.NextAction)
		}
	}
	check("queued", "check_result_delivery")
	deliverPrivateStep(t, b.Profile, a.Profile, res)
	check("delivered", "wait_for_verification")
}
