package main

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func dispatchStatusRoom(t *testing.T) (*Profile, *Profile, *Profile, GroupChange) {
	t.Helper()
	a, b, c := queueFriends(t)
	must(t, b.add(c.card()))
	must(t, c.add(b.card()))
	room := newGroupTest(t, a, "Room", "wang", "qing")
	in := GroupTaskInput{Op: "assign", Assignee: "wang", Text: "Check the draft"}
	start, err := a.changeGroup(GroupInput{Action: "task", Group: room.ID, Task: &in})
	must(t, err)
	copyTaskEvent(t, a, c, room)
	copyTaskEvent(t, a, c, start)
	return a, b, c, start
}

func TestDispatchStatusDeliveryAndDecision(t *testing.T) {
	a, b, c, task := dispatchStatusRoom(t)
	s := readManualTask(t, a, task)
	if s.State != "waiting_confirmation" || s.Next != "wait" || s.Reason != "queued" ||
		s.AssigneeDelivery != "queued" || s.UpdatedAt != s.CreatedAt || !slices.Equal(s.Pending, []string{"wang"}) {
		t.Fatal("queued assignment", s)
	}
	tx, _ := pipe(t, a, b, false)
	deliver(t, tx) // roster
	deliver(t, tx) // assignment
	s = readManualTask(t, a, task)
	if s.State != "waiting_confirmation" || s.AssigneeDelivery != "delivered" || s.AcceptedAt != 0 || s.Seq != 0 {
		t.Fatal("receipt advanced the task", s)
	}
	manualTaskStep(t, c, task, "decline", errTaskPhase)
	question := manualTaskStep(t, b, task, "clarify", nil)
	copyTaskEvent(t, b, a, question)
	if s := readManualTask(t, a, task); s.State != "clarifying" || s.Reason != "wang clarify" || s.NextAction != "answer_question" {
		t.Fatal("clarification lost", s)
	}
	if s := readManualTask(t, b, task); s.Next != "decide" || s.Seq != 1 || s.AcceptedAt != 0 {
		t.Fatal("clarification closed the decision", s)
	}
	decline := manualTaskStep(t, b, task, "decline", nil)
	copyTaskEvent(t, b, a, decline)
	if s := readManualTask(t, a, task); s.State != "declined" || s.Reason != "wang decline" || s.Next != "done" || len(s.Pending) != 0 {
		t.Fatal("decline did not close the task", s)
	}
	manualTaskStep(t, a, task, "cancel", errTaskPhase)
}

func TestDispatchStatusPartialDeliveryFailure(t *testing.T) {
	a, _, _, task := dispatchStatusRoom(t)
	for _, d := range task.Deliveries {
		if d.To == "wang" {
			must(t, a.cancel(d.ID))
		}
	}
	s := readManualTask(t, a, task)
	if s.State != "blocked" || s.Next != "done" || s.Reason != "delivery_failed" || s.AssigneeDelivery != "cancelled" || len(s.Deliveries) != 2 {
		t.Fatal("observer's queued copy masked failure to the assignee", s)
	}
}

func TestDispatchStatusUnpublishedReply(t *testing.T) {
	a, b, _, task := dispatchStatusRoom(t)
	tx, _ := pipe(t, a, b, false)
	deliver(t, tx)
	deliver(t, tx)
	failed := manualTaskStep(t, b, task, "clarify", nil)
	for _, d := range failed.Deliveries {
		must(t, b.cancel(d.ID))
	}
	s := readManualTask(t, b, task)
	if s.Seq != 0 || s.State != "waiting_confirmation" || s.ManualRetry != "clarify" || len(s.FailedPosts) != 1 || s.LastUpdate != nil {
		t.Fatal("unpublished reply changed the decision", s)
	}
	replacement := manualTaskStep(t, b, task, "clarify", nil)
	s = readManualTask(t, b, task)
	if s.Seq != 1 || s.ManualRetry != "" || len(s.FailedPosts) != 1 || s.LastUpdate == nil || s.LastUpdate.PostID != replacement.PostID {
		t.Fatal("replacement lost or counted twice", s)
	}
}

// Insert a structurally valid group post independent of the sender's host.
// This tests receiving-side sequencing, authorization and local receipt time.
func receiveDispatchPost(t *testing.T, dst, from *Profile, task GroupChange, op string, seq int, at int64) Entry {
	t.Helper()
	g, err := dst.findGroup(task.ID)
	must(t, err)
	meta := &groupTaskMeta{Op: op, Roster: taskRoster(g), Seq: seq}
	if op == "complete" {
		meta.Evidence = "Checked all seven paragraphs"
	}
	h := groupHeader{ID: task.ID, Kind: "post", Revision: task.Revision, Nonce: randomID(), Task: meta, ReplyTo: task.PostID}
	m := Message{ID: randomID(), From: from.self.Name, To: dst.self.Name, Text: h.encode(op), Created: at}
	e := Entry{Message: m, State: "received", PeerFingerprint: hash(from.card().Key), ReceivedAt: at}
	if !h.valid(m.From, e.PeerFingerprint, op, 0) {
		t.Fatal("invalid test envelope", op)
	}
	must(t, writeJSON(dst.file("inbox", m.ID), e))
	must(t, dst.indexIncoming(e))
	return e
}

func TestDispatchStatusReorderedAndRepeated(t *testing.T) {
	a, b, c, task := dispatchStatusRoom(t)
	at := time.Now().UnixMilli()
	receiveDispatchPost(t, a, c, task, "accept", 1, at)
	receiveDispatchPost(t, a, b, task, "cancel", 0, at)
	finish := receiveDispatchPost(t, a, b, task, "complete", 4, at+1)
	// The same logical update with a new transport ID is still one post.
	finish.Message.ID, finish.ReceivedAt = randomID(), at+100
	must(t, writeJSON(a.file("inbox", finish.Message.ID), finish))
	must(t, a.indexIncoming(finish))
	if s := readManualTask(t, a, task); s.State != "waiting_confirmation" || s.Seq != 0 || s.Reason != "missing_updates" || s.Summary != nil {
		t.Fatal("invalid role or early result advanced the task", s)
	}
	receiveDispatchPost(t, a, b, task, "accept", 1, at+2)
	receiveDispatchPost(t, a, b, task, "begin", 2, at+3)
	if s := readManualTask(t, a, task); s.State != "in_progress" || s.Seq != 2 || s.NextAction != "wait_for_missing_updates" || s.Evidence != "" {
		t.Fatal("missing progress was silently skipped", s)
	}
	receiveDispatchPost(t, a, b, task, "progress", 3, at+4)
	s := readManualTask(t, a, task)
	if s.State != "completed" || s.Next != "done" || s.Seq != 4 || s.Summary == nil || s.Summary.Text != "complete" ||
		s.Evidence != "Checked all seven paragraphs" || s.AcceptedAt != at+2 || s.StartedAt != at+3 || s.UpdatedAt != at+4 {
		t.Fatal("sequence or receipt timestamps lost", s)
	}
}

func TestDispatchStatusCancellationWinsRace(t *testing.T) {
	a, b, _, task := dispatchStatusRoom(t)
	manualTaskStep(t, a, task, "cancel", nil)
	for i, op := range []string{"accept", "begin", "complete"} {
		receiveDispatchPost(t, a, b, task, op, i+1, time.Now().UnixMilli())
	}
	if s := readManualTask(t, a, task); s.State != "cancelled" || s.Next != "done" || s.Evidence != "" || s.Summary != nil || s.Reason != "lin cancel" {
		t.Fatal("late result reversed cancellation", s)
	}
}

func TestDispatchStatusProgressThenBlock(t *testing.T) {
	a, b, _, task := dispatchStatusRoom(t)
	at := time.Now().UnixMilli()
	for i, op := range []string{"clarify", "accept", "begin", "progress", "progress"} {
		receiveDispatchPost(t, a, b, task, op, i+1, at+int64(i))
	}
	s := readManualTask(t, a, task)
	if s.State != "in_progress" || s.Reason != "" || s.LastUpdate == nil || s.LastUpdate.Created != at+4 || s.LastUpdate.Task.Op != "progress" {
		t.Fatal("latest progress not visible", s)
	}
	receiveDispatchPost(t, a, b, task, "block", 6, at+5)
	s = readManualTask(t, a, task)
	if s.State != "blocked" || s.Next != "done" || s.Reason != "block" || s.Summary != nil || s.Evidence != "" {
		t.Fatal("block did not stop work", s)
	}
}

func TestDispatchStatusRejectsConflicts(t *testing.T) {
	for _, tc := range []struct {
		op  string
		seq int
	}{{"decline", 1}, {"complete", 2}, {"accept", 2}} {
		t.Run(tc.op, func(t *testing.T) {
			a, b, _, task := dispatchStatusRoom(t)
			receiveDispatchPost(t, a, b, task, "accept", 1, time.Now().UnixMilli())
			receiveDispatchPost(t, a, b, task, tc.op, tc.seq, time.Now().UnixMilli())
			g, err := a.findGroup(task.ID)
			must(t, err)
			if _, err := a.taskStatus(g, task.PostID); !errors.Is(err, errTaskPhase) {
				t.Fatal("accepted a conflicting sequence or skipped begin", err)
			}
		})
	}
}

func TestDispatchStatusTimeoutHints(t *testing.T) {
	for _, tc := range []struct {
		state, next, timeout string
		limit                time.Duration
	}{
		{"waiting_confirmation", "decide", "acceptance_timeout", 10 * time.Minute},
		{"accepted", "begin", "launch_timeout", 2 * time.Minute},
	} {
		t.Run(tc.state, func(t *testing.T) {
			const at = int64(1000000)
			s := GroupTaskStatus{DispatchStatus: DispatchStatus{Assignee: "wang", State: tc.state, CreatedAt: at, UpdatedAt: at}}
			if s.State == "accepted" {
				s.Seq, s.AcceptedAt, s.CreatedAt = 1, at, at-50000
			}
			s.dispatchNext("wang", at+tc.limit.Milliseconds()-1)
			if s.Timeout != "" || s.Next != tc.next {
				t.Fatal("premature timeout", s)
			}
			s.dispatchNext("wang", at+tc.limit.Milliseconds())
			if s.Timeout != tc.timeout || s.Reason != tc.timeout || s.Next != tc.next || s.State != tc.state || s.UpdatedAt != at || s.Allowed {
				t.Fatal("timeout advanced or authorized work", s)
			}
		})
	}
}

func TestDispatchTimeoutDoesNotReplacePendingDelivery(t *testing.T) {
	const started = int64(1000000)
	after := started + (11 * time.Minute).Milliseconds()
	for _, state := range []string{"queued", "awaiting_owner", "awaiting_peer", "awaiting_receipt", "awaiting_peer_upgrade"} {
		s := GroupTaskStatus{DispatchStatus: DispatchStatus{State: "waiting_confirmation", Assignee: "wang", AssigneeDelivery: state, CreatedAt: started}}
		s.dispatchNext("lin", after)
		if s.Reason != state || s.NextAction != "check_delivery" || s.Timeout != "" || s.Next != "wait" || s.Allowed {
			t.Errorf("unconfirmed %s replaced by an acceptance timeout: %+v", state, s.DispatchStatus)
		}
	}
	s := GroupTaskStatus{DispatchStatus: DispatchStatus{State: "waiting_confirmation", Assignee: "wang", AssigneeDelivery: "delivered", CreatedAt: started}}
	s.dispatchNext("lin", after)
	if s.Timeout != "acceptance_timeout" || s.NextAction != "check_confirmation" || s.Allowed {
		t.Fatal("lost the existing confirmation hint after delivery")
	}
}
