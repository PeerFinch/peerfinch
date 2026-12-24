package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// Control receipt order without network timing. Use the exact per-peer bytes
// from the sender and the normal authenticated inbox indexing path.
func copyTaskEvent(t *testing.T, from, to *Profile, post GroupChange) {
	t.Helper()
	for _, d := range post.Deliveries {
		if d.To != to.self.Name {
			continue
		}
		var e Entry
		must(t, readJSON(from.file("sent", d.ID), &e))
		if e.Message.From != from.self.Name || e.Message.To != to.self.Name || d.ID != e.Message.ID {
			t.Fatal("wrong delivery", d)
		}
		e.State, e.ReceivedAt, e.PeerFingerprint = "received", time.Now().UnixMilli(), hash(from.card().Key)
		must(t, writeJSON(to.file("inbox", d.ID), e))
		must(t, to.indexIncoming(e))
		return
	}
	t.Fatal("missing delivery for", to.self.Name)
}

func manualTaskRoom(t *testing.T, in GroupTaskInput) (a, b, c *Profile, start GroupChange) {
	t.Helper()
	a, b, c = queueFriends(t)
	must(t, b.add(c.card()))
	must(t, c.add(b.card()))
	room := newGroupTest(t, a, "Room", "wang", "qing")
	in.Op, in.Text = "start", "Prepare the draft"
	must(t, in.validate())
	start, err := a.changeGroup(GroupInput{Action: "task", Group: room.ID, Task: &in})
	must(t, err)
	for _, dst := range []*Profile{b, c} {
		copyTaskEvent(t, a, dst, room)
		copyTaskEvent(t, a, dst, start)
	}
	return
}

func manualTaskStep(t *testing.T, p *Profile, start GroupChange, op string, wantErr error) GroupChange {
	t.Helper()
	in := GroupTaskInput{Op: op, TaskID: start.PostID, Text: p.self.Name + " " + op}
	must(t, in.validate())
	post, err := p.changeGroup(GroupInput{Action: "task", Group: start.ID, Task: &in})
	if !errors.Is(err, wantErr) || err != nil && len(post.Deliveries) > 0 {
		t.Fatalf("%s %s returned %v, want %v", p.self.Name, op, err, wantErr)
	}
	return post
}

func readManualTask(t *testing.T, p *Profile, start GroupChange) GroupTaskStatus {
	t.Helper()
	g, err := p.findGroup(start.ID)
	must(t, err)
	s, err := p.taskStatus(g, start.PostID)
	must(t, err)
	return s
}

func TestGroupTaskManualRolesAndCancellation(t *testing.T) {
	a, b, c, start := manualTaskRoom(t, GroupTaskInput{Assignments: map[string]string{"@wang": "Write"}})
	if s := readManualTask(t, c, start); s.Leader != "lin" || s.Next != "wait" ||
		!slices.Equal(s.Pending, []string{"wang"}) || s.Assignments["wang"] != "Write" {
		t.Fatal("unassigned observer lost the group context", s)
	}
	manualTaskStep(t, c, start, "contribute", errTaskPhase)
	manualTaskStep(t, a, start, "finish", errTaskPhase)
	manualTaskStep(t, b, start, "cancel", errTaskPhase)
	manualTaskStep(t, b, start, "review", errTaskPhase)
	draft := manualTaskStep(t, b, start, "contribute", nil)
	manualTaskStep(t, b, start, "contribute", errTaskPhase)
	copyTaskEvent(t, b, a, draft)
	if s := readManualTask(t, a, start); s.Next != "finish" || len(s.Contributions) != 1 {
		t.Fatal("unassigned member blocked the coordinator", s)
	}
	cancel := manualTaskStep(t, a, start, "cancel", nil)
	copyTaskEvent(t, a, c, cancel)
	copyTaskEvent(t, b, c, draft)
	copyTaskEvent(t, a, b, cancel)
	for _, p := range []*Profile{a, b, c} {
		s := readManualTask(t, p, start)
		if s.Phase != "cancelled" || s.Next != "done" || s.Summary == nil || s.Summary.Text != "lin cancel" {
			t.Fatal("cancel was undone by a late post", s)
		}
		manualTaskStep(t, p, start, "finish", errTaskPhase)
		manualTaskStep(t, p, start, "cancel", errTaskPhase)
	}
}

func TestGroupTaskManualReorderedReceipts(t *testing.T) {
	a, b, c, start := manualTaskRoom(t, GroupTaskInput{Review: true})
	bDraft := manualTaskStep(t, b, start, "contribute", nil)
	cDraft := manualTaskStep(t, c, start, "contribute", nil)
	copyTaskEvent(t, b, c, bDraft)
	copyTaskEvent(t, c, b, cDraft)
	bReview := manualTaskStep(t, b, start, "review", nil)
	cReview := manualTaskStep(t, c, start, "review", nil)
	// The coordinator receives reviews first and contributions in reverse
	// roster order. A receipt retry must not advance the task twice.
	copyTaskEvent(t, c, a, cReview)
	copyTaskEvent(t, b, a, bReview)
	copyTaskEvent(t, c, a, cDraft)
	copyTaskEvent(t, c, a, cDraft)
	if s := readManualTask(t, a, start); s.Next != "wait" || s.Phase != "contribute" || !slices.Equal(s.Pending, []string{"wang"}) {
		t.Fatal("early review skipped the remaining contribution", s)
	}
	manualTaskStep(t, a, start, "finish", errTaskPhase)
	copyTaskEvent(t, b, a, bDraft)
	s := readManualTask(t, a, start)
	if s.Next != "finish" || len(s.Contributions) != 2 || len(s.Reviews) != 2 ||
		s.Contributions[0].From != "wang" || s.Reviews[0].From != "wang" {
		t.Fatal("delivery order affected the result", s)
	}
	// A second *logical* submission for the same role is a conflict.
	var e Entry
	must(t, readJSON(a.file("inbox", s.Contributions[0].ID), &e))
	h, _, ok := parseGroup(e.Message.Text)
	if !ok {
		t.Fatal("missing task envelope")
	}
	h.Nonce, e.Message.ID = randomID(), randomID()
	e.Message.Text = h.encode("a different draft")
	must(t, writeJSON(a.file("inbox", e.Message.ID), e))
	must(t, a.indexIncoming(e))
	manualTaskStep(t, a, start, "finish", errTaskPhase)
}

func TestGroupTaskManualUnrelatedPostsDoNotAdvance(t *testing.T) {
	a, b, c, start := manualTaskRoom(t, GroupTaskInput{Assignments: map[string]string{"wang": "Write"}})
	note, err := b.changeGroup(GroupInput{
		Action: "send", Group: start.ID, ReplyTo: start.PostID, Mentions: []string{"@lin"}, Text: "finish",
	})
	must(t, err)
	copyTaskEvent(t, b, a, note)
	g, err := a.findGroup(start.ID)
	must(t, err)
	roster := taskRoster(g)
	// The metadata can be well formed yet inapplicable to this task. Test
	// the receiving side independently of a compliant sender's validation.
	for _, tc := range []struct {
		sender           *Profile
		op, root, roster string
	}{
		{c, "contribute", start.PostID, roster},
		{b, "cancel", start.PostID, roster},
		{b, "finish", start.PostID, roster},
		{b, "review", start.PostID, roster},
		{b, "contribute", randomID(), roster},
		{b, "contribute", start.PostID, hash([]byte("different members"))},
	} {
		h := groupHeader{ID: start.ID, Revision: start.Revision, Kind: "post", Nonce: randomID(),
			Task: &groupTaskMeta{Op: tc.op, Roster: tc.roster}, ReplyTo: tc.root}
		now := time.Now().UnixMilli()
		m := Message{ID: randomID(), From: tc.sender.self.Name, To: a.self.Name, Created: now, Text: h.encode("ignored")}
		e := Entry{Message: m, State: "received", PeerFingerprint: hash(tc.sender.card().Key), ReceivedAt: now}
		if !h.valid(m.From, e.PeerFingerprint, "ignored", 0) {
			t.Fatal("test requires structurally valid event", tc.op)
		}
		must(t, writeJSON(a.file("inbox", m.ID), e))
		must(t, a.indexIncoming(e))
		view, err := a.groupHistory(g, h.postID(e.PeerFingerprint))
		must(t, err)
		ref, _ := a.presentGroup(m.Text, m.From, e.PeerFingerprint, now, 0)
		if view.Messages[0].Task != nil || ref == nil || ref.Task != nil {
			t.Fatal("unverified task action shown as valid", tc.op)
		}
	}
	s := readManualTask(t, a, start)
	if s.Phase != "contribute" || s.Next != "wait" || s.Summary != nil || len(s.Contributions)+len(s.Reviews) != 0 {
		t.Fatal("an unrelated post affected the task", s)
	}
	good := manualTaskStep(t, b, start, "contribute", nil)
	copyTaskEvent(t, b, a, good)
	if s := readManualTask(t, a, start); s.Next != "finish" || len(s.Contributions) != 1 || s.Contributions[0].PostID != good.PostID {
		t.Fatal("unrelated posts displaced the actual contribution", s)
	}
}

func TestGroupTaskManualRosterChangeStopsWork(t *testing.T) {
	for _, op := range []string{"leave", "remove"} {
		t.Run(op, func(t *testing.T) {
			a, b, c, start := manualTaskRoom(t, GroupTaskInput{Assignments: map[string]string{"wang": "Write"}})
			// Even the departure of a non-assignee changes the audience.
			if op == "leave" {
				leave, err := c.changeGroup(GroupInput{Action: "leave", Group: start.ID})
				must(t, err)
				copyTaskEvent(t, c, a, leave)
				copyTaskEvent(t, c, b, leave)
			} else {
				for _, action := range []string{"remove", "add"} {
					change, err := a.changeGroup(GroupInput{Action: action, Group: start.ID, Members: []string{"qing"}})
					must(t, err)
					copyTaskEvent(t, a, b, change)
				}
			}
			for _, p := range []*Profile{a, b} {
				if s := readManualTask(t, p, start); s.Phase != "stopped" || s.Next != "done" {
					t.Fatal("old task resumed under a changed audience", s)
				}
			}
			manualTaskStep(t, b, start, "contribute", errTaskPhase)
			manualTaskStep(t, a, start, "cancel", errTaskPhase)
		})
	}
}

func TestGroupTaskManualInput(t *testing.T) {
	a, _, _ := queueFriends(t)
	room := newGroupTest(t, a, "Room", "wang", "qing")
	for _, in := range []GroupTaskInput{
		{Assignments: map[string]string{"unknown": "Role"}},
		{Assignments: map[string]string{"lin": "Role"}},
		{Assignments: map[string]string{"wang": "A", "@wang": "B"}},
		{Assignments: map[string]string{"wang": "  "}},
		{Assignments: map[string]string{"wang": strings.Repeat("字", 241)}},
		{Assignments: map[string]string{"wang": "Role"}, Review: true},
	} {
		in.Op, in.Text = "start", "write"
		if _, err := a.changeGroup(GroupInput{Action: "task", Group: room.ID, Task: &in}); !errors.Is(err, errTask) {
			t.Fatal("accepted invalid task assignment", in, err)
		}
	}
	for _, in := range []GroupTaskInput{
		{Op: "start", Text: "write", TaskID: randomID()},
		{Op: "cancel", Text: "stop"},
		{Op: "status", TaskID: randomID(), Text: "reply"},
		{Op: "contribute", Text: " ", TaskID: randomID()},
		{Op: "review", Text: "reply", TaskID: randomID(), Assignments: map[string]string{"wang": "Edit"}},
		{Op: "finish", Text: "summary", TaskID: randomID(), Review: true},
	} {
		if err := in.validate(); !errors.Is(err, errTask) {
			t.Fatal("accepted invalid command", in, err)
		}
	}
}

func TestGroupTaskManualFailedBrief(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "Room", b.self.Name, c.self.Name)
	tx, _ := pipe(t, a, b, false)
	deliver(t, tx)
	must(t, b.policy("lin", Both))
	must(t, a.policy("qing", Send))
	in := GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "start", Text: "Prepare the draft"}}
	start, err := a.changeGroup(in)
	must(t, err)
	must(t, a.decide(start.Deliveries[1].ID, "deny"))
	deliver(t, tx)
	if s := readManualTask(t, a, start); s.Phase != "contribute" || len(s.FailedPosts) != 0 || s.Deliveries[0].State != "awaiting_peer" {
		t.Fatal("pending approval incorrectly discarded a brief", s)
	}
	must(t, b.decide(start.Deliveries[0].ID, "deny"))
	deliver(t, tx)
	s := readManualTask(t, a, start)
	if s.Phase != "failed" || s.Next != "done" || s.ManualRetry != "" || len(s.FailedPosts) != 1 ||
		!s.FailedPosts[0].Unpublished || s.FailedPosts[0].PostID != start.PostID ||
		s.Deliveries[0].State != "refused" || s.Deliveries[1].State != "cancelled" {
		t.Fatal("unpublished brief still active or receipts lost", s)
	}
	manualTaskStep(t, a, start, "cancel", errTaskPhase)
	manualTaskStep(t, a, start, "finish", errTaskPhase)
	must(t, b.policy("lin", Free))
	replacement, err := a.changeGroup(in)
	must(t, err)
	if replacement.PostID == start.PostID || readManualTask(t, a, replacement).Phase != "contribute" {
		t.Fatal("a new brief must be a separate task")
	}
}

func TestGroupTaskManualRetryWork(t *testing.T) {
	for _, op := range []string{"contribute", "review"} {
		t.Run(op, func(t *testing.T) {
			a, b, c, start := manualTaskRoom(t, GroupTaskInput{Review: true})
			if op == "review" {
				manualTaskStep(t, b, start, "contribute", nil)
				_, tx := pipe(t, a, b, false)
				deliver(t, tx)
				other := manualTaskStep(t, c, start, "contribute", nil)
				copyTaskEvent(t, c, b, other)
			}
			must(t, b.policy("lin", Send))
			must(t, b.policy("qing", Send))
			failed := manualTaskStep(t, b, start, op, nil)
			must(t, b.decide(failed.Deliveries[0].ID, "deny"))
			manualTaskStep(t, b, start, op, errTaskPhase)
			must(t, b.decide(failed.Deliveries[1].ID, "deny"))
			s := readManualTask(t, b, start)
			if s.Phase != op || s.Next != "manual" || s.ManualRetry != op || len(s.FailedPosts) != 1 ||
				s.FailedPosts[0].PostID != failed.PostID || !s.FailedPosts[0].Unpublished ||
				!slices.Contains(s.Pending, "wang") || len(s.Reviews) != 0 || op == "contribute" && len(s.Contributions) != 0 {
				t.Fatal("failed step counted as work", s)
			}
			auto := &GroupTaskInput{Op: op, TaskID: start.PostID, Text: "do not retry", Auto: true}
			if _, err := b.changeGroup(GroupInput{Action: "task", Group: start.ID, Task: auto}); !errors.Is(err, errTaskPermission) {
				t.Fatal("automatic retry accepted", err)
			}
			must(t, b.policy("lin", Free))
			must(t, b.policy("qing", Free))
			retry := manualTaskStep(t, b, start, op, nil)
			must(t, b.cancel(retry.Deliveries[1].ID))
			for _, state := range []string{"queued", "delivered"} {
				if state == "delivered" {
					_, tx := pipe(t, a, b, false)
					deliver(t, tx)
				}
				s = readManualTask(t, b, start)
				steps := s.Contributions
				if op == "review" {
					steps = s.Reviews
				}
				if len(steps) != 1 || steps[0].PostID != retry.PostID || steps[0].Deliveries[0].State != state ||
					s.ManualRetry != "" || s.Next != "wait" || len(s.FailedPosts) != 1 || slices.Contains(s.Pending, "wang") {
					t.Fatal("partial delivery lost a replacement", s)
				}
				manualTaskStep(t, b, start, op, errTaskPhase)
			}
		})
	}
}

func TestGroupTaskManualRetryCoordinatorDecision(t *testing.T) {
	for _, op := range []string{"cancel", "finish"} {
		t.Run(op, func(t *testing.T) {
			a, b, _, start := manualTaskRoom(t, GroupTaskInput{Assignments: map[string]string{"wang": "Write"}})
			draft := manualTaskStep(t, b, start, "contribute", nil)
			if op == "finish" {
				copyTaskEvent(t, b, a, draft)
			}
			decision := manualTaskStep(t, a, start, op, nil)
			for _, d := range decision.Deliveries {
				must(t, a.cancel(d.ID))
			}
			if op == "cancel" {
				manualTaskStep(t, a, start, "finish", errTaskPhase)
				copyTaskEvent(t, b, a, draft)
			}
			s := readManualTask(t, a, start)
			if s.Phase != "finish" || s.Next != "manual" || s.ManualRetry != op || s.Summary != nil ||
				len(s.FailedPosts) != 1 || s.FailedPosts[0].PostID != decision.PostID {
				t.Fatal("a failed decision closed the task", s)
			}
			auto := &GroupTaskInput{Op: "finish", TaskID: start.PostID, Text: "do not retry", Auto: true}
			if _, err := a.changeGroup(GroupInput{Action: "task", Group: start.ID, Task: auto}); !errors.Is(err, errTaskPermission) {
				t.Fatal("automatic decision after delivery failure", err)
			}
			alt := "cancel"
			if op == "cancel" {
				alt = "finish"
			}
			replacement := manualTaskStep(t, a, start, alt, nil)
			s = readManualTask(t, a, start)
			if s.Next != "done" || s.ManualRetry != "" || s.Summary == nil ||
				s.Summary.PostID != replacement.PostID || s.Summary.Task.Op != alt || len(s.FailedPosts) != 1 {
				t.Fatal("manual decision did not replace the failed one", s)
			}
			manualTaskStep(t, a, start, op, errTaskPhase)
		})
	}
}

func TestGroupTaskManualRetryWithExistingGrant(t *testing.T) {
	useHome(t)
	lead, writer := newOwned(t, "lead"), newOwned(t, "writer")
	room := newGroupTest(t, lead, "Launch", "writer")
	copyTaskEvent(t, lead, writer, room)
	chat := bindTaskChat(t, writer, testChatID)
	start, err := lead.changeGroup(GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "start", Text: "Write"}})
	must(t, err)
	copyTaskEvent(t, lead, writer, start)
	if !chat.status(t, start, "allow").Allowed {
		t.Fatal("missing initial grant")
	}
	auto := GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "contribute", TaskID: start.PostID, Text: "Draft", Auto: true}}
	first, err := writer.changeGroup(auto)
	must(t, err)
	must(t, writer.cancel(first.Deliveries[0].ID))
	if s := chat.status(t, start, "status"); s.Allowed || s.Next != "manual" || s.ManualRetry != "contribute" {
		t.Fatal("permission survived an undelivered step", s)
	}
	if page := chat.read(t, start); len(page.Collaboration) != 0 {
		t.Fatal("an old alert retried failed work")
	}
	if _, err := writer.changeGroup(auto); !errors.Is(err, errTaskPermission) {
		t.Fatal("existing grant automatically retried failed work", err)
	}
	manualTaskStep(t, writer, start, "contribute", nil)
	manualTaskStep(t, writer, start, "contribute", errTaskPhase)
}
