package main

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Give the sender and recipient independent clocks. Keep the message and
// receipt verified, with the real body and headers from the test transfer.
func saveReportClocks(t *testing.T, p *Profile, e Entry, sent, received int64) {
	t.Helper()
	e.Message.Created, e.ReceivedAt = sent, received
	data, err := json.Marshal(e.Message)
	must(t, err)
	e.Digest = hash(data)
	must(t, writeJSON(p.file("inbox", e.Message.ID), e))
	must(t, p.indexIncoming(e))
}

func TestFollowTaskReportClocks(t *testing.T) {
	pair := handoffAuditStart(t)
	a, w := pair.leader, pair.worker
	post := privateSendTest(t, w.Profile, "wang", PrivateTaskInput{Op: "progress", TaskID: pair.task, Text: "NO_EXPORT my progress"})
	deliverPrivateStep(t, w.Profile, a.Profile, post)
	a.enter(t)
	id := post.Deliveries[0].ID
	e, ok := a.verifiedMail("inbox", id)
	if !ok {
		t.Fatal("missing transfer")
	}
	sent := e.ReceivedAt - time.Hour.Milliseconds()
	saveReportClocks(t, a.Profile, e, sent, e.ReceivedAt)
	before := taskHistoryDisk(t, a.Profile)
	cli := runFollow(t, a.Profile, "@lin", "--since", strconv.FormatInt(e.ReceivedAt, 10))
	want := followTaskReport{Op: "progress", SentAt: sent, ReceivedAt: e.ReceivedAt}
	if len(cli.Tasks) != 1 || cli.Tasks[0].State != "in_progress" || cli.Tasks[0].LastReport == nil ||
		*cli.Tasks[0].LastReport != want || cli.Tasks[0].Updated != e.ReceivedAt || cli.Tasks[0].Next != "wait" {
		t.Fatalf("wrong sender time or local cutoff: %+v", cli.Tasks)
	}
	client, err := probeClient(t.Context(), a.Profile)
	must(t, err)
	defer client.Close()
	var tool followResult
	must(t, invoke(t.Context(), client, "follow_up", map[string]any{"peer": "@lin", "since": e.ReceivedAt}, &tool))
	if !reflect.DeepEqual(tool, cli) || !reflect.DeepEqual(before, taskHistoryDisk(t, a.Profile)) {
		t.Fatal("different or stateful report read")
	}
	saveReportClocks(t, a.Profile, e, 0, e.ReceivedAt)
	r := runFollow(t, a.Profile).Tasks[0]
	body, err := json.Marshal(r)
	must(t, err)
	if r.LastReport == nil || r.LastReport.ReceivedAt != e.ReceivedAt || strings.Contains(string(body), "sent_at") {
		t.Fatal("local receipt filled in a missing sender time", string(body))
	}
	must(t, os.Remove(a.file("inbox", id)))
	if result, err := a.followUp(t.Context(), followInput{}); !errors.Is(err, errFollowTask) || result.Self != "" {
		t.Fatal("the index survived without an authenticated original", err)
	}
}

func TestFollowTaskReportOrderAndRoles(t *testing.T) {
	a, b, observer, room, _ := followRoom(t)
	root := offerChange(t, a, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "NO_EXPORT task"}})
	now := time.Now().UnixMilli()
	add := func(from *Profile, op string, seq int, at int64) {
		t.Helper()
		e := receiveDispatchPost(t, a, from, root, op, seq, at)
		saveReportClocks(t, a, e, at-1000, at)
	}
	add(observer, "accept", 1, now)
	add(b, "progress", 3, now-100)
	if r := runFollow(t, a).Tasks[0]; r.LastReport != nil || r.Next != "wait_for_missing_updates" {
		t.Fatal("observer or future update counted as work", r)
	}
	add(b, "accept", 1, now-30)
	r := runFollow(t, a).Tasks[0]
	if r.LastReport == nil || r.LastReport.Op != "accept" || r.Next != "wait_for_missing_updates" {
		t.Fatal("unlinked progress skipped the missing start", r)
	}
	add(b, "begin", 2, now-10)
	r = runFollow(t, a).Tasks[0]
	if r.Kind != "group_task" || r.GroupID != room.ID || r.GroupName != "" || r.State != "in_progress" ||
		r.LastReport == nil || *r.LastReport != (followTaskReport{"progress", now - 1100, now - 100}) || r.Updated == r.LastReport.ReceivedAt {
		t.Fatal("arrival order or a newer local event displaced the last report", r)
	}
	add(b, "complete", 4, now)
	if r := runFollow(t, a, "@worker").Tasks[0]; r.LastReport == nil || r.LastReport.Op != "complete" || r.Next != "review_result" {
		t.Fatal("linked result not shown", r)
	}
	if r := runFollow(t, a, "@helper"); len(r.Tasks) != 0 {
		t.Fatal("report leaked to observer scope")
	}
}

func TestFollowTaskReportGroupRestart(t *testing.T) {
	a, w, root := assignment(t)
	_, err := w.acceptDispatch(t.Context(), root.ID, root.TaskID, true, nil)
	must(t, err)
	syncTaskCopies(t, w.Profile, a)
	claim, err := w.claimDispatch(t.Context(), root.ID, root.TaskID)
	must(t, err)
	if !claim.Claimed {
		t.Fatal("expected the first claim")
	}
	manualTaskStep(t, w.Profile, root, "begin", nil)
	syncTaskCopies(t, w.Profile, a)
	if r := runFollow(t, w.Profile).Tasks[0]; r.Next != "report_progress_or_result" || r.LastReport != nil {
		t.Fatal("lost an authorized group task", r)
	}
	w.state.ID = randomID()
	w.save(t)
	if r := runFollow(t, w.Profile).Tasks[0]; r.Next != "check_task_status" || r.State != "in_progress" {
		t.Fatal("offered private recovery for a group task", r)
	}
}
