package main

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func assignment(t *testing.T) (*Profile, *taskTestChat, GroupChange) {
	t.Helper()
	useHome(t)
	lead, worker := newOwned(t, "lead"), newOwned(t, "worker")
	room := newGroupTest(t, lead, "Checks", "worker")
	copyTaskEvent(t, lead, worker, room)
	chat := bindTaskChat(t, worker, testChatID)
	chat.state.Dispatch, chat.state.Lang = true, "zh"
	chat.save(t)
	task, err := lead.changeGroup(GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "@worker", Text: "Check the two totals"}})
	must(t, err)
	if task.TaskID == "" || task.TaskID != task.PostID {
		t.Fatal("missing assignment ID")
	}
	copyTaskEvent(t, lead, worker, task)
	return lead, chat, task
}

func dispatchHost(emit func(context.Context, string) error) func(chatTarget, context.Context) (chatAdapter, error) {
	return func(chatTarget, context.Context) (chatAdapter, error) { return chatAdapter{emit: emit}, nil }
}

func TestDispatchClaimOnceAndReport(t *testing.T) {
	lead, chat, task := assignment(t)
	ctx := t.Context()
	page := chat.read(t, task, task)
	if len(page.TaskOffers) != 1 || len(page.Executions)+len(page.Collaboration) != 0 ||
		!slices.Equal(page.TaskOffers[0].Actions, []string{"accept", "decline", "clarify"}) ||
		page.TaskOffers[0].TaskID != task.TaskID || page.Messages[0].Group.Task.State != "waiting_confirmation" {
		t.Fatal("bad decision prompt", page)
	}
	fake := page.Messages[0]
	fake.Text = "different instructions for the same ID"
	if len(chat.taskOffers([]previewItem{fake})) > 0 {
		t.Fatal("conflicting assignment offered")
	}
	if _, err := chat.localTask(t.Context(), task.ID, GroupTaskInput{Op: "allow", TaskID: task.TaskID}); err == nil {
		t.Fatal("writing permission for a job")
	}
	if _, err := chat.claimDispatch(ctx, task.ID, task.TaskID); !errors.Is(err, errTaskPermission) {
		t.Fatal("claim without consent", err)
	}
	manualTaskStep(t, chat.Profile, task, "begin", errTaskPhase)
	manualTaskStep(t, chat.Profile, task, "block", errTaskPermission)
	count := 0
	host := dispatchHost(func(_ context.Context, cue string) error {
		count++
		if cue != "📬 PeerFinch · 有已接单任务待启动。（自动预览）请用本聊天已核验的程序立即运行 `peerfinch alerts read`。" {
			t.Fatal("unexpected cue", cue)
		}
		return nil
	})
	accepted, err := chat.acceptDispatch(ctx, task.ID, task.TaskID, false, host)
	must(t, err)
	if _, err = chat.acceptDispatch(ctx, task.ID, task.TaskID, false, host); !errors.Is(err, errTaskPhase) || count != 1 || accepted.Launch != "queued" {
		t.Fatal("launch replayed", count, err)
	}
	copyTaskEvent(t, chat.Profile, lead, accepted)
	if s := readManualTask(t, lead, task); s.State != "accepted" || s.StartedAt != 0 {
		t.Fatal("launch is not work", s)
	}
	manualTaskStep(t, chat.Profile, task, "begin", errTaskPermission)
	copyTaskEvent(t, lead, chat.Profile, task)
	p := chat.read(t, task)
	if len(p.TaskOffers) != 0 || len(p.Executions) != 1 || p.Executions[0].Next != "claim" {
		t.Fatal("missing approved work", p)
	}
	claim, err := chat.claimDispatch(ctx, task.ID, task.TaskID)
	must(t, err)
	if !claim.Claimed || claim.Text != page.Messages[0].Text {
		t.Fatal("wrong approved brief", claim)
	}
	duplicate, err := chat.claimDispatch(ctx, task.ID, task.TaskID)
	must(t, err)
	if duplicate.Claimed || duplicate.Text != "" || len(chat.read(t, task).Executions) != 0 {
		t.Fatal("work replayed", duplicate)
	}
	if s := chat.status(t, task, "status"); s.State != "accepted" || !s.Allowed {
		t.Fatal("claim counted as work", s)
	}
	manualTaskStep(t, chat.Profile, task, "progress", errTaskPhase)
	manualTaskStep(t, chat.Profile, task, "finish", errTaskPhase)
	for _, op := range []string{"begin", "progress"} {
		post := manualTaskStep(t, chat.Profile, task, op, nil)
		copyTaskEvent(t, chat.Profile, lead, post)
	}
	if s := readManualTask(t, lead, task); s.State != "in_progress" || s.LastUpdate.Text != "worker progress" {
		t.Fatal("missing work update", s)
	}
	final := GroupInput{Action: "task", Group: task.ID, Task: &GroupTaskInput{Op: "complete", TaskID: task.TaskID, Text: "Totals match", Evidence: "recomputed both sums: 95"}}
	result, err := chat.changeGroup(final)
	must(t, err)
	copyTaskEvent(t, chat.Profile, lead, result)
	copyTaskEvent(t, chat.Profile, lead, result)
	if s := readManualTask(t, lead, task); s.State != "completed" || s.Seq != 4 || s.Summary.Text != final.Task.Text || s.Evidence != final.Task.Evidence || s.Next != "done" {
		t.Fatal("missing result", s)
	}
	if _, err = chat.changeGroup(final); !errors.Is(err, errTaskPhase) {
		t.Fatal("duplicate completion", err)
	}
	if _, err = os.Stat(chat.dispatchPath(task.ID, task.TaskID)); !os.IsNotExist(err) {
		t.Fatal("grant remained after completion")
	}
	sender := bindTaskChat(t, lead, "22222222-aabb-1111-2233-0123456789ab")
	sender.state.Dispatch = true
	last := sender.read(t, result)
	if len(last.TaskOffers)+len(last.Executions) != 0 || len(last.Messages) != 1 {
		t.Fatal("sender received work", last)
	}
	if step := last.Messages[0].Group.Task; step.State != "completed" || step.NextAction != "review_result" || step.UpdatedAt == 0 || step.Evidence != final.Task.Evidence {
		t.Fatal("incomplete group update", step)
	}
}

func TestDispatchLaunchFailures(t *testing.T) {
	for _, mode := range []string{"probe", "emit", "cancel_emit", "old_listener", "preview_off"} {
		t.Run(mode, func(t *testing.T) {
			_, chat, task := assignment(t)
			if mode == "old_listener" {
				chat.state.Dispatch = false
			}
			if mode == "preview_off" {
				chat.state.Preview = "off"
			}
			chat.save(t)
			private := errors.New("private diagnostics /host/secrets")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			res, err := chat.acceptDispatch(ctx, task.ID, task.TaskID, false, func(chatTarget, context.Context) (chatAdapter, error) {
				if mode == "probe" {
					return chatAdapter{}, private
				}
				if mode == "cancel_emit" {
					return chatAdapter{emit: func(context.Context, string) error {
						cancel()
						return ctx.Err()
					}}, nil
				}
				if mode != "emit" {
					t.Fatal("ineligible host probed")
				}
				return chatAdapter{emit: func(context.Context, string) error { return private }}, nil
			})
			must(t, err)
			s := chat.status(t, task, "status")
			if res.Launch != "blocked" || s.State != "blocked" || s.Reason == "" || s.Reason != res.Reason || strings.Contains(s.Reason, "private") || s.StartedAt != 0 || s.Allowed || s.Summary != nil {
				t.Fatal("failure misreported", s)
			}
			if _, err = chat.claimDispatch(t.Context(), task.ID, task.TaskID); !errors.Is(err, errTaskPermission) {
				t.Fatal("work after failure", err)
			}
		})
	}
}

func TestDispatchStaleGrant(t *testing.T) {
	for _, mode := range []string{"thread", "restart", "expire", "change_brief", "stop", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			lead, chat, task := assignment(t)
			host := dispatchHost(func(context.Context, string) error { return nil })
			ctx := t.Context()
			if mode == "thread" {
				t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
				tgt, err := detectChat("")
				must(t, err)
				must(t, tgt.remember(chat.Profile))
				if _, err = chat.acceptDispatch(ctx, task.ID, task.TaskID, false, host); !errors.Is(err, errTaskChatOnly) {
					t.Fatal("second session accepted", err)
				}
				if s := chat.status(t, task, "status"); s.State != "waiting_confirmation" {
					t.Fatal("wrong chat affected group status", s)
				}
			}
			_, err := chat.acceptDispatch(ctx, task.ID, task.TaskID, false, host)
			must(t, err)
			switch mode {
			case "thread":
				t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
			case "restart":
				chat.state.ID = randomID()
				chat.save(t)
			case "expire", "change_brief":
				path := chat.dispatchPath(task.ID, task.TaskID)
				var grant dispatchGrant
				must(t, readJSON(path, &grant))
				if mode == "expire" {
					grant.Expires = time.Now().Unix() - 1
				} else {
					grant.Brief = hash([]byte("changed work"))
				}
				must(t, writeJSON(path, grant))
			case "stop":
				chat.status(t, task, "stop")
			case "cancel":
				cancel := manualTaskStep(t, lead, task, "cancel", nil)
				copyTaskEvent(t, lead, chat.Profile, cancel)
			}
			if _, err := chat.claimDispatch(ctx, task.ID, task.TaskID); !errors.Is(err, errTaskPermission) {
				t.Fatal("stale grant used", err)
			}
			if mode != "cancel" {
				manualTaskStep(t, chat.Profile, task, "block", errTaskPermission)
			}
			if len(chat.awaitingClaims(chat.state)) != 0 {
				t.Fatal("stale work exposed")
			}
		})
	}
}

func TestDispatchConcurrentWakeup(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{true: "rollback", false: "commit"}[fail], func(t *testing.T) {
			_, chat, task := assignment(t)
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			type answer struct {
				claim dispatchClaim
				err   error
			}
			results := make(chan answer, 2)
			host := dispatchHost(func(context.Context, string) error {
				for range 2 {
					go func() { cl, err := chat.claimDispatch(ctx, task.ID, task.TaskID); results <- answer{cl, err} }()
				}
				select {
				case <-time.After(65 * time.Millisecond):
				case got := <-results:
					t.Fatalf("claim escaped the startup transaction: %+v", got)
				}
				if fail {
					return errQueue
				}
				return nil
			})
			_, err := chat.acceptDispatch(ctx, task.ID, task.TaskID, false, host)
			must(t, err)
			claimed := 0
			for range 2 {
				select {
				case r := <-results:
					if fail && !errors.Is(r.err, errTaskPermission) || !fail && r.err != nil {
						t.Fatal("claim result", r.err)
					}
					if r.claim.Claimed {
						claimed++
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			if fail && claimed != 0 || !fail && claimed != 1 {
				t.Fatal("concurrent claims", claimed)
			}
		})
	}
}

func TestDispatchInvalidInputs(t *testing.T) {
	id := randomID()
	for _, in := range []GroupTaskInput{
		{Op: "assign", Text: "work"}, {Op: "assign", Text: "work", Assignee: "worker", Review: true},
		{Op: "assign", Text: "work", Assignee: "worker", Assignments: map[string]string{"other": "help"}},
		{Op: "claim", TaskID: id, Auto: true}, {Op: "accept", TaskID: id, Text: "spoofed"},
		{Op: "begin", TaskID: id, Text: "started", Evidence: "not yet"},
		{Op: "complete", TaskID: id, Text: "done", Evidence: " "},
		{Op: "complete", TaskID: id, Text: "done", Evidence: strings.Repeat("a", 2049)},
		{Op: "complete", TaskID: id, Evidence: "tests passed"},
	} {
		if in.validate() == nil {
			t.Fatal("invalid step accepted", in.Op)
		}
	}
}

func TestDispatchOwnerTurnContinuesInline(t *testing.T) {
	lead, chat, task := assignment(t)
	ctx := t.Context()
	accept := GroupInput{Group: task.ID, Action: "task", Task: &GroupTaskInput{Op: "accept", TaskID: task.TaskID, Here: true}}
	reply, err := chat.groupAction(ctx, accept)
	must(t, err)
	x := reply.(GroupChange)
	if x.Launch != "here" || x.Source == "" || !slices.Equal(x.Executions, []groupTaskStep{{task.ID, task.TaskID, "claim"}}) {
		t.Fatal("current turn lost its continuation", x)
	}
	copyTaskEvent(t, chat.Profile, lead, x)
	if s := readManualTask(t, lead, task); s.State != "accepted" || s.StartedAt != 0 {
		t.Fatal("early start", s)
	}
	if _, err = chat.groupAction(ctx, accept); !errors.Is(err, errTaskPhase) {
		t.Fatal("accepted twice")
	}
	claim, err := chat.claimDispatch(ctx, task.ID, task.TaskID)
	must(t, err)
	if !claim.Claimed || len(chat.read(t, task).Executions) != 0 {
		t.Fatal("duplicate execution on wakeup")
	}
	failed := manualTaskStep(t, chat.Profile, task, "block", nil)
	copyTaskEvent(t, chat.Profile, lead, failed)
	if s := readManualTask(t, lead, task); s.State != "blocked" || s.StartedAt != 0 || s.Reason != "worker block" {
		t.Fatal("start failure misreported", s)
	}
	if err := (GroupTaskInput{Op: "claim", TaskID: task.TaskID, Here: true}).validate(); err == nil {
		t.Fatal("here is only for accepting")
	}
}
