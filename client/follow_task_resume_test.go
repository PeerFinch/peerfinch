package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFollowTaskPrivateRestart(t *testing.T) {
	pair := handoffAuditStart(t)
	w := pair.worker
	check := func(next string, allowed, resumable bool) {
		t.Helper()
		s := privateStatusTest(t, w.Profile, "wang", pair.task)
		if s.State != "in_progress" || s.Allowed != allowed || s.CanResume != resumable {
			t.Fatalf("unexpected status: %s allowed=%v resumable=%v", s.State, s.Allowed, s.CanResume)
		}
		before := taskHistoryDisk(t, w.Profile)
		cli := runFollow(t, w.Profile, "@wang")
		rows := cli.Tasks
		if len(rows) != 1 || rows[0].ID != pair.task || rows[0].State != s.State || rows[0].Next != next || rows[0].LastReport != nil {
			t.Fatalf("wanted %s for saved %s, got %+v", next, s.State, rows)
		}
		if strings.Contains(cli.Source, followTaskResumeNotice) != resumable {
			t.Fatal("approval hint does not match this chat's recovery eligibility")
		}
		if resumable {
			client, err := probeClient(t.Context(), w.Profile)
			must(t, err)
			defer client.Close()
			var tool followResult
			must(t, invoke(t.Context(), client, "follow_up", map[string]any{"peer": "@wang"}, &tool))
			if !reflect.DeepEqual(cli, tool) || !strings.Contains(cli.Source, followTaskReportNotice) {
				t.Fatal("CLI and MCP must show the same approval requirement")
			}
		}
		if !reflect.DeepEqual(before, taskHistoryDisk(t, w.Profile)) {
			t.Fatal("follow-up changed the receiver, grants or mail")
		}
	}
	check("report_progress_or_result", true, false)
	w.state.ID = randomID()
	w.save(t)
	check("ask_owner_to_resume", false, true)
	_, err := w.privateTaskAction(t.Context(), "wang", PrivateTaskInput{Op: "resume", TaskID: pair.task, Approved: true})
	must(t, err)
	check("report_progress_or_result", true, false)
	_, err = w.privateTaskAction(t.Context(), "wang", PrivateTaskInput{Op: "stop", TaskID: pair.task})
	must(t, err)
	check("check_task_status", false, false)
}

func TestFollowTaskPrivateAcceptedBeforeRestart(t *testing.T) {
	a, b, root := privateChats(t)
	g, err := b.privateChannel("@lead")
	must(t, err)
	post, err := b.acceptOn(t.Context(), g.latest.Header.ID, root.TaskID, true, nil, g)
	must(t, err)
	deliverPrivateStep(t, b.Profile, a.Profile, post)
	if r := runFollow(t, b.Profile).Tasks[0]; r.State != "accepted" || r.Next != "check_launch" {
		t.Fatal("acceptance counted as work", r)
	}
	claim, err := b.claimOn(t.Context(), g.latest.Header.ID, root.TaskID, g)
	must(t, err)
	if !claim.Claimed {
		t.Fatal("fixture did not claim the task")
	}
	b.state.ID = randomID()
	b.save(t)
	status := privateStatusTest(t, b.Profile, "lead", root.TaskID)
	if r := runFollow(t, b.Profile).Tasks[0]; status.CanResume || status.Allowed || r.LastReport != nil ||
		r.Next != "check_task_status" || r.State != "accepted" {
		t.Fatal("a claim without begin cannot be resumed", r)
	}
	a.enter(t)
	r := runFollow(t, a.Profile).Tasks[0]
	if r.State != "accepted" || r.LastReport == nil || r.LastReport.Op != "accept" || r.Next != "wait" {
		t.Fatal("a remote claim is not a start report", r)
	}
}

func TestFollowTaskPrivateRestartNeedsCurrentGrant(t *testing.T) {
	pair := handoffAuditStart(t)
	w := pair.worker
	g, err := w.privateChannel("@wang")
	must(t, err)
	path := w.dispatchPath(g.latest.Header.ID, pair.task)
	var original dispatchGrant
	must(t, readJSON(path, &original))
	w.state.ID = randomID()
	w.save(t)
	check := func() {
		t.Helper()
		if r := runFollow(t, w.Profile).Tasks[0]; r.Next != "check_task_status" || r.State != "in_progress" || r.LastReport != nil {
			t.Fatal("unsafe continuation", r)
		}
	}
	for _, edit := range []func(*dispatchGrant){
		func(x *dispatchGrant) { x.Expires = time.Now().Unix() - 1 },
		func(x *dispatchGrant) { x.Session = randomID() },
		func(x *dispatchGrant) { x.Claimed = false },
		func(x *dispatchGrant) { x.Task = randomID() },
		func(x *dispatchGrant) { x.Brief = hash([]byte("another job")) },
	} {
		x := original
		edit(&x)
		must(t, writeJSON(path, x))
		check()
	}
	must(t, writeJSON(path, original))
	must(t, w.policy("wang", Both))
	check()
	must(t, w.policy("wang", Free))
	unlock, err := w.lockGroups(t.Context())
	must(t, err)
	check()
	unlock()
	if r := runFollow(t, w.Profile).Tasks[0]; r.Next != "ask_owner_to_resume" {
		t.Fatal("lost the recovery after the concurrent write", r)
	}
	t.Setenv("CODEX_THREAD_ID", "")
	check()
	w.enter(t)
	must(t, os.Remove(filepath.Join(w.path, alertRequestFile)))
	check()
	must(t, w.policy("wang", Blocked))
	if v := runFollow(t, w.Profile); len(v.Tasks) != 0 || strings.Contains(v.Source, followTaskResumeNotice) {
		t.Fatal("blocked contact leaked through the recovery hint")
	}
}

func TestFollowTaskPrivateMissingFileAttempt(t *testing.T) {
	pair := handoffAuditStart(t)
	w := pair.worker
	_, result := handoffAuditInputs(t, pair)
	x, y := handoffAuditLink(t, pair, false)
	defer x.close()
	defer y.close()
	deliver(t, x)
	w.state.ID = randomID()
	w.save(t)
	if r := runFollow(t, w.Profile).Tasks[0]; r.Next != "ask_owner_to_resume" {
		t.Fatal("delivery is not completion", r)
	}
	must(t, os.Remove(w.file("sent", result.DeliveryID)))
	if _, err := w.privateTaskAction(t.Context(), "wang", PrivateTaskInput{Op: "status", TaskID: pair.task}); err == nil {
		t.Fatal("fixture retained a delivery receipt")
	}
	if r := runFollow(t, w.Profile).Tasks[0]; r.Next != "check_task_status" {
		t.Fatal("missing file attempt suggested continuing work", r)
	}
}

func TestFollowTaskPrivatePendingBeforeRecovery(t *testing.T) {
	pair := handoffAuditStart(t)
	w, a := pair.worker, pair.leader
	must(t, a.policy("lin", Both))
	post := privateSendTest(t, w.Profile, "wang", PrivateTaskInput{Op: "progress", TaskID: pair.task, Text: "NO_EXPORT progress"})
	w.state.ID = randomID()
	w.save(t)
	x, y := handoffAuditLink(t, pair, false)
	defer x.close()
	defer y.close()
	deliver(t, x)
	if r := runFollow(t, w.Profile).Tasks[0]; r.Next != "check_delivery" {
		t.Fatal("recovery overtook a pending receipt", r)
	}
	must(t, a.decide(post.Deliveries[0].ID, "deny"))
	deliver(t, x)
	if r := runFollow(t, w.Profile).Tasks[0]; r.Next != "check_delivery" {
		t.Fatal("recovery overtook a refused update", r)
	}
	a.enter(t)
	if r := runFollow(t, a.Profile).Tasks[0]; r.LastReport == nil || r.LastReport.Op != "begin" {
		t.Fatal("an unreceived update counted as progress", r)
	}
}
