package main

import (
	"errors"
	"testing"
)

// Keep the original task's acceptance and claim on real local profile state.
// The third agent is a fresh peer with no prior copy of the task.
func acceptedGrowthTask(t *testing.T) (*Profile, *taskTestChat, *Profile, GroupChange) {
	t.Helper()
	lead, chat, task := assignment(t)
	acceptance, err := chat.acceptDispatch(t.Context(), task.ID, task.TaskID, true, nil)
	must(t, err)
	copyTaskEvent(t, chat.Profile, lead, acceptance)
	if s := chat.status(t, task, "status"); s.State != "accepted" || !s.Allowed {
		t.Fatalf("fixture failed before roster change: state=%s allowed=%t", s.State, s.Allowed)
	}
	return lead, chat, newOwned(t, "helper"), task
}

func growRoster(t *testing.T, lead *Profile, chat *taskTestChat, helper *Profile, task GroupChange) GroupChange {
	t.Helper()
	add, err := lead.changeGroup(GroupInput{Action: "add", Group: task.ID, Members: []string{helper.self.Name}})
	must(t, err)
	copyTaskEvent(t, lead, chat.Profile, add)
	copyTaskEvent(t, lead, helper, add)
	return add
}

func TestGrowthAcceptedBeforeClaim(t *testing.T) {
	lead, chat, helper, task := acceptedGrowthTask(t)
	add := growRoster(t, lead, chat, helper, task)
	copyTaskEvent(t, lead, chat.Profile, add)
	if s := chat.status(t, task, "status"); s.State != "accepted" || s.Next != "begin" || s.TaskID != task.TaskID || !s.Allowed {
		t.Fatalf("after add: state=%s next=%s reason=%s allowed=%t", s.State, s.Next, s.Reason, s.Allowed)
	}
	if _, err := chat.acceptDispatch(t.Context(), task.ID, task.TaskID, true, nil); !errors.Is(err, errTaskPhase) {
		t.Fatal("roster change allowed a second acceptance", err)
	}
	claim, err := chat.claimDispatch(t.Context(), task.ID, task.TaskID)
	must(t, err)
	if !claim.Claimed || claim.Text != "Check the two totals" {
		t.Fatal("lost the original approved work", claim)
	}
	// A second join between the claim and the first action must not make
	// the task available to claim a second time.
	growRoster(t, lead, chat, newOwned(t, "extra"), task)
	again, err := chat.claimDispatch(t.Context(), task.ID, task.TaskID)
	must(t, err)
	if again.Claimed || again.Text != "" || len(chat.awaitingClaims(chat.state)) != 0 {
		t.Fatal("second join reset the claim", again)
	}
}

func TestGrowthMissingIntermediateRoster(t *testing.T) {
	for _, action := range []string{"add", "rename", "sync"} {
		t.Run(action, func(t *testing.T) {
			lead, chat, helper, task := acceptedGrowthTask(t)
			change := GroupInput{Action: action, Group: task.ID}
			switch action {
			case "add":
				change.Members = []string{newOwned(t, "extra").self.Name}
			case "rename":
				change.Name = "Updated checks"
			}
			// While offline, the worker misses this roster and sees only the
			// next addition. Only an uninterrupted series of adds may survive.
			offerChange(t, lead, change)
			growRoster(t, lead, chat, helper, task)
			s := chat.status(t, task, "status")
			claim, err := chat.claimDispatch(t.Context(), task.ID, task.TaskID)
			if action == "add" {
				must(t, err)
				if !s.Allowed || !claim.Claimed {
					t.Fatal("missed an addition and lost permission", s.State)
				}
			} else if s.Allowed || s.State != "blocked" || claim.Claimed || !errors.Is(err, errTaskPermission) {
				t.Fatal("missed a stop and regained permission", s.State, err)
			}
		})
	}
}

// Queue the first action while the leader is offline. Reconnect after adding a
// member, lose the final receipt and retry the same transport ID over a fresh
// connection. Neither the membership change nor the retry may restart work.
func TestGrowthInFlightAssignmentReconnect(t *testing.T) {
	useHome(t)
	// pipe simulates the real offer, payload, and acknowledgement path for lin
	// and wang. Its first endpoint is the sender whose ACK can be dropped.
	worker, lead := newOwned(t, "lin"), newOwned(t, "wang")
	room := newGroupTest(t, lead, "Checks", "lin")
	tx, rx := pipe(t, worker, lead, false)
	deliver(t, rx)
	task := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "lin", Text: "Check the totals"}})
	deliver(t, rx)
	chat := bindTaskChat(t, worker, testChatID)
	chat.state.Dispatch = true
	chat.save(t)
	_, err := worker.acceptDispatch(t.Context(), room.ID, task.TaskID, true, nil)
	must(t, err)
	deliver(t, tx)
	claim, err := worker.claimDispatch(t.Context(), room.ID, task.TaskID)
	must(t, err)
	if !claim.Claimed || readManualTask(t, lead, task).State != "accepted" {
		t.Fatal("job was not accepted and claimed")
	}
	begin := manualTaskStep(t, worker, task, "begin", nil)
	queued := offeredCopy(t, worker, begin, lead)
	if !worker.groupOffer(queued) {
		t.Fatal("first action was never queued")
	}

	helper := newOwned(t, "helper")
	add := growRoster(t, lead, chat, helper, task)
	if !worker.groupOffer(queued) {
		t.Fatal("add revoked an already queued update for the original leader")
	}
	if s := chat.status(t, task, "status"); !s.Allowed || s.State != "in_progress" || s.Next != "work" || s.Seq != 2 {
		t.Fatalf("worker lost the active task: %s, %s", s.State, s.Reason)
	}
	if page := chat.read(t, task, add); len(page.TaskOffers)+len(page.Executions) != 0 {
		t.Fatal("join retriggered the job")
	}
	tx, _ = pipe(t, worker, lead, false)
	deliver(t, tx)
	if s := readManualTask(t, lead, task); s.State != "in_progress" || s.LastUpdate == nil || s.LastUpdate.PostID != begin.PostID {
		t.Fatal("lost original action on reconnect", s)
	}
	progress := manualTaskStep(t, worker, task, "progress", nil)
	deliver(t, tx)
	if s := readManualTask(t, lead, task); s.LastUpdate == nil || s.LastUpdate.PostID != progress.PostID || s.Seq != 3 {
		t.Fatal("missing progress on the original job", s)
	}
	final := GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "complete", TaskID: task.TaskID, Text: "Totals match", Evidence: "sum of both columns = 95"}}
	result := offerChange(t, worker, final)
	tx, _ = pipe(t, worker, lead, true)
	deliver(t, tx)
	lost := offeredCopy(t, worker, result, lead)
	if lost.State != "awaiting_receipt" {
		t.Fatal("fixture did not lose receipt", lost.State)
	}
	tx, _ = pipe(t, worker, lead, false)
	deliver(t, tx)
	sent := offeredCopy(t, worker, result, lead)
	if sent.State != "delivered" || sent.Message.ID != lost.Message.ID {
		t.Fatal("reconnect changed the result delivery")
	}
	if _, err = worker.changeGroup(final); !errors.Is(err, errTaskPhase) {
		t.Fatal("job completed twice", err)
	}
	// Further additions must not reopen a finished assignment.
	growRoster(t, lead, chat, newOwned(t, "extra"), task)
	for _, p := range []*Profile{lead, worker} {
		s := readManualTask(t, p, task)
		if s.State != "completed" || s.Next != "done" || s.Summary == nil || s.Summary.PostID != result.PostID || s.Seq != 4 || s.Evidence != final.Task.Evidence || s.Assignee != "lin" {
			t.Fatal("incorrect completion after growth", s)
		}
		g, err := p.findGroup(room.ID)
		must(t, err)
		history, err := p.groupHistory(g, "")
		must(t, err)
		counts := map[string]int{}
		for _, m := range history.Messages {
			if m.Task != nil && m.Task.TaskID == task.TaskID {
				counts[m.Task.Op]++
			}
		}
		for _, op := range []string{"assign", "accept", "begin", "progress", "complete"} {
			if counts[op] != 1 {
				t.Fatal("task history duplicated or lost", counts)
			}
		}
	}
}

func TestGrowthDoesNotRestorePermission(t *testing.T) {
	for _, mode := range []string{"stop", "new_listener", "restricted_new_contact", "remove_rejoin", "skip_removal"} {
		t.Run(mode, func(t *testing.T) {
			lead, chat, helper, task := acceptedGrowthTask(t)
			switch mode {
			case "stop":
				chat.status(t, task, "stop")
			case "new_listener":
				chat.state.ID = randomID()
				chat.save(t)
			case "restricted_new_contact":
				must(t, chat.policy(helper.self.Name, Send))
			case "remove_rejoin", "skip_removal":
				claim, err := chat.claimDispatch(t.Context(), task.ID, task.TaskID)
				must(t, err)
				if !claim.Claimed {
					t.Fatal("fixture did not claim original task")
				}
				begin := manualTaskStep(t, chat.Profile, task, "begin", nil)
				queued := offeredCopy(t, chat.Profile, begin, lead)
				remove := offerChange(t, lead, GroupInput{Action: "remove", Group: task.ID, Members: []string{chat.self.Name}})
				if mode == "remove_rejoin" {
					copyTaskEvent(t, lead, chat.Profile, remove)
				}
				add := offerChange(t, lead, GroupInput{Action: "add", Group: task.ID, Members: []string{chat.self.Name}})
				copyTaskEvent(t, lead, chat.Profile, add)
				checkRevoked(t, chat.Profile, queued)
			}
			growRoster(t, lead, chat, helper, task)
			s := chat.status(t, task, "status")
			if s.Allowed || len(chat.awaitingClaims(chat.state)) != 0 {
				t.Fatal("addition revived a stale grant")
			}
			if mode != "remove_rejoin" && mode != "skip_removal" && s.State != "accepted" {
				t.Fatal("a local permission change altered the assignment", s.State)
			}
			if c, err := chat.claimDispatch(t.Context(), task.ID, task.TaskID); err == nil || c.Claimed {
				t.Fatal("stale claim succeeded", err)
			}
		})
	}
}

func TestGrowthWritingGrant(t *testing.T) {
	useHome(t)
	lead, writer, helper := newOwned(t, "lead"), newOwned(t, "writer"), newOwned(t, "helper")
	room := newGroupTest(t, lead, "Writing", "writer")
	copyTaskEvent(t, lead, writer, room)
	task := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "start", Text: "Write the intro"}})
	copyTaskEvent(t, lead, writer, task)
	chat := bindTaskChat(t, writer, testChatID)
	if !chat.status(t, task, "allow").Allowed {
		t.Fatal("writer permission missing")
	}
	growRoster(t, lead, chat, helper, task)
	if s := chat.status(t, task, "status"); !s.Allowed || s.Next != "contribute" || len(s.Pending) != 1 || s.Pending[0] != "writer" {
		t.Fatal("adding an optional member changed required participants", s)
	}
	draft := offerChange(t, writer, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "contribute", Text: "Intro", TaskID: task.TaskID, Auto: true}})
	copyTaskEvent(t, writer, lead, draft)
	if s := readManualTask(t, lead, task); s.Next != "finish" || len(s.Contributions) != 1 || s.Contributions[0].PostID != draft.PostID {
		t.Fatal("leader could not finish the original task", s)
	}
	result := manualTaskStep(t, lead, task, "finish", nil)
	copyTaskEvent(t, lead, writer, result)
	if s := chat.status(t, task, "status"); s.Allowed || s.Next != "done" || s.Summary == nil || s.Summary.PostID != result.PostID {
		t.Fatal("writing task was not closed", s)
	}
}

func TestGrowthHistoryWaitsForContact(t *testing.T) {
	// Both peers know the group owner, but have not verified one another yet.
	lead, writer, helper := queueFriends(t)
	room := newGroupTest(t, lead, "Writing", writer.self.Name)
	syncTaskCopies(t, lead, writer)
	task := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "start", Text: "Write the intro"}})
	syncTaskCopies(t, lead, writer)
	draft := manualTaskStep(t, writer, task, "contribute", nil)
	syncTaskCopies(t, writer, lead)
	if offeredCopy(t, writer, draft, lead).State != "delivered" {
		t.Fatal("original contribution was never delivered")
	}
	offerChange(t, lead, GroupInput{Action: "add", Group: room.ID, Members: []string{helper.self.Name}})
	syncTaskCopies(t, lead, writer)
	syncTaskCopies(t, lead, helper)
	if _, err := writer.get(helper.self.Name); err == nil {
		t.Fatal("fixture already had the missing contact")
	}
	writer.processTaskHistory()
	if s := readManualTask(t, helper, task); len(s.Contributions) != 0 {
		t.Fatal("received someone else's work through the owner")
	}

	// No second add or roster sync. The next pass should find the right pin
	// and deliver the original author's contribution exactly once.
	must(t, writer.add(helper.card()))
	must(t, helper.add(writer.card()))
	syncTaskCopies(t, writer, helper)
	syncTaskCopies(t, writer, helper)
	if s := readManualTask(t, helper, task); len(s.Contributions) != 1 || s.Contributions[0].PostID != draft.PostID || s.Contributions[0].From != writer.self.Name {
		t.Fatal("delayed contact lost the original contribution", s.Contributions)
	}
}

func TestGrowthHistoryWaitsForDelivery(t *testing.T) {
	for _, decision := range []string{"approve", "deny"} {
		t.Run(decision, func(t *testing.T) {
			lead, writer, helper := queueFriends(t)
			room := newGroupTest(t, lead, "Writing", writer.self.Name)
			syncTaskCopies(t, lead, writer)
			must(t, lead.policy(writer.self.Name, Send))
			task := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "start", Text: "Unpublished brief"}})
			offerChange(t, lead, GroupInput{Action: "add", Group: room.ID, Members: []string{helper.self.Name}})

			noHistory := func(state string) {
				t.Helper()
				if got := lead.deliveryState(offeredCopy(t, lead, task, writer)); got != state {
					t.Fatalf("expected original %s, got %s", state, got)
				}
				syncTaskCopies(t, lead, helper)
				g, err := helper.findGroup(room.ID)
				must(t, err)
				posts, err := helper.groupPosts(g)
				must(t, err)
				if len(posts) != 0 {
					t.Fatalf("published task history while original was %s", state)
				}
			}
			noHistory("awaiting_owner")
			must(t, lead.decide(task.Deliveries[0].ID, decision))
			if decision == "deny" {
				noHistory("cancelled")
				noHistory("cancelled")
				return
			}
			noHistory("queued")
			deliver(t, historyLink(t, lead, writer, true))
			noHistory("awaiting_receipt")
			syncTaskCopies(t, lead, writer)
			if got := offeredCopy(t, lead, task, writer).State; got != "delivered" {
				t.Fatal("missing original receipt", got)
			}
			syncTaskCopies(t, lead, helper)
			if s := readManualTask(t, helper, task); s.TaskID != task.TaskID || s.Text != "Unpublished brief" {
				t.Fatal("published task was not replayed", s.TaskID)
			}
		})
	}
}
