package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func followTaskRows(t *testing.T, p *Profile, peer string, n int) []followTask {
	t.Helper()
	rows, err := p.followTasks(t.Context(), peer)
	must(t, err)
	if len(rows) != n {
		t.Fatalf("wanted %d follow-up tasks, got %+v", n, rows)
	}
	data, err := json.Marshal(rows)
	must(t, err)
	if strings.Contains(string(data), "PRIVATE_") {
		t.Fatal("message, reason, evidence or group name in task overview")
	}
	return rows
}

func TestFollowTasksPrivateRolesAndScope(t *testing.T) {
	useHome(t)
	a, b, c := newOwned(t, "lead"), newOwned(t, "worker"), newOwned(t, "helper")
	root := privateSendTest(t, a, "@worker", PrivateTaskInput{Op: "assign", Text: "PRIVATE_BRIEF"})
	copyTaskEvent(t, a, b, root)
	if s := followTaskRows(t, b, "lead", 1)[0]; s.Kind != "private_task" || s.Role != "assignee" || s.Peer != "lead" || s.ID != root.TaskID || s.GroupID != "" || s.Next != "review_assignment" || s.Updated <= 0 {
		t.Fatal("missing decision", s)
	}
	if s := followTaskRows(t, a, "", 1)[0]; s.Next != "check_delivery" {
		t.Fatal("local queue is not delivery", s)
	}
	ask := privateSendTest(t, b, "@lead", PrivateTaskInput{Op: "clarify", Text: "PRIVATE_REASON", TaskID: root.TaskID})
	copyTaskEvent(t, b, a, ask)
	if s := followTaskRows(t, a, "worker", 1)[0]; s.State != "clarifying" || s.Next != "answer_question" || s.Role != "leader" {
		t.Fatal("not the leader's clarification", s)
	}
	followTaskRows(t, a, "helper", 0)
	followTaskRows(t, c, "", 0)
	other := privateSendTest(t, c, "@lead", PrivateTaskInput{Op: "assign", Text: "PRIVATE_BRIEF"})
	copyTaskEvent(t, c, a, other)
	followTaskRows(t, a, "", 2)
	followTaskRows(t, a, "worker", 1)
	must(t, a.policy("worker", Blocked))
	if s := followTaskRows(t, a, "", 1)[0]; s.ID != other.TaskID {
		t.Fatal("blocked contact retained", s)
	}
}

func TestFollowTasksRemoteAndRevoked(t *testing.T) {
	useHome(t)
	a := newOwned(t, "lead")
	b, err := initProfile(t.TempDir(), "travel")
	must(t, err)
	c := b.card()
	must(t, editAccount(t.Context(), []string{"link", cardPrefix + c.encode(), hash(c.Key)[:24]}, io.Discard))
	must(t, b.add(a.card()))
	root := privateSendTest(t, b, "@lead", PrivateTaskInput{Op: "assign", Text: "PRIVATE_REMOTE"})
	copyTaskEvent(t, b, a, root)
	if s := followTaskRows(t, a, "travel", 1)[0]; s.ID != root.TaskID || s.Peer != "travel" || s.Next != "review_assignment" {
		t.Fatal("remote member not recognized", s)
	}
	must(t, editAccount(t.Context(), []string{"remove", "travel", hash(c.Key)[:24]}, io.Discard))
	followTaskRows(t, a, "", 0)
}

func TestFollowTasksGroupParticipantOnly(t *testing.T) {
	useHome(t)
	a, b, c := newOwned(t, "lead"), newOwned(t, "worker"), newOwned(t, "helper")
	g := newGroupTest(t, a, "PRIVATE_GROUP", "worker", "helper")
	post, err := a.changeGroup(GroupInput{Action: "task", Group: g.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "PRIVATE_BRIEF"}})
	must(t, err)
	for _, p := range []*Profile{b, c} {
		copyTaskEvent(t, a, p, g)
		copyTaskEvent(t, a, p, post)
	}
	if s := followTaskRows(t, b, "", 1)[0]; s.Kind != "group_task" || s.GroupID != g.ID || s.Next != "review_assignment" || s.Peer != "lead" {
		t.Fatal("wrong group assignment", s)
	}
	followTaskRows(t, a, "helper", 0)
	followTaskRows(t, b, "helper", 0)
	followTaskRows(t, c, "", 0)
	step, err := b.changeGroup(GroupInput{Action: "task", Group: g.ID, Task: &GroupTaskInput{Op: "decline", TaskID: post.TaskID, Text: "PRIVATE_REASON"}})
	must(t, err)
	copyTaskEvent(t, b, a, step)
	if s := followTaskRows(t, a, "worker", 1)[0]; s.State != "declined" || s.Next != "review_reason" {
		t.Fatal("missing leader review", s)
	}
	_, err = b.changeGroup(GroupInput{Action: "leave", Group: g.ID})
	must(t, err)
	followTaskRows(t, b, "", 0)
	_, err = a.changeGroup(GroupInput{Action: "remove", Group: g.ID, Members: []string{"worker"}})
	must(t, err)
	followTaskRows(t, a, "", 0)
}

func TestFollowTasksRejectChangedMail(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "lead"), newOwned(t, "worker")
	root := privateSendTest(t, a, "@worker", PrivateTaskInput{Op: "assign", Text: "PRIVATE_BRIEF"})
	copyTaskEvent(t, a, b, root)
	ask := privateSendTest(t, b, "@lead", PrivateTaskInput{Op: "clarify", TaskID: root.TaskID, Text: "PRIVATE_QUESTION"})
	copyTaskEvent(t, b, a, ask)
	path := a.file("inbox", ask.Deliveries[0].ID)
	var e Entry
	must(t, readJSON(path, &e))
	e.Message.Text = strings.Replace(e.Message.Text, "PRIVATE_QUESTION", "PRIVATE_CORRUPT", 1)
	must(t, writeJSON(path, e))
	if rows, err := a.followTasks(t.Context(), ""); err == nil || len(rows) != 0 || strings.Contains(err.Error(), "PRIVATE_") {
		t.Fatal("changed clarification accepted", rows, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if rows, err := a.followTasks(ctx, ""); !errors.Is(err, context.Canceled) || len(rows) != 0 {
		t.Fatal("should stop cancelled scan before reading", rows, err)
	}
}

func TestFollowTasksRejectRedirectedPosts(t *testing.T) {
	useHome(t)
	a := newOwned(t, "lead")
	newOwned(t, "worker")
	privateSendTest(t, a, "@worker", PrivateTaskInput{Op: "assign", Text: "PRIVATE_BRIEF"})
	g, err := a.privateChannel("@worker")
	must(t, err)
	dir := filepath.Join(a.privateDir(g.latest.Header.ID), "posts")
	must(t, os.Rename(dir, dir+"-old"))
	if err := os.Symlink(dir+"-old", dir); err != nil {
		t.Skip("symlinks unavailable")
	}
	if rows, err := a.followTasks(t.Context(), ""); err == nil || len(rows) != 0 {
		t.Fatal("followed redirected task directory", rows, err)
	}
}

func TestFollowTasksJointRolesAndEnd(t *testing.T) {
	useHome(t)
	a, b, c := newOwned(t, "lead"), newOwned(t, "worker"), newOwned(t, "helper")
	g := newGroupTest(t, a, "PRIVATE_GROUP", "worker", "helper")
	start, err := a.changeGroup(GroupInput{Action: "task", Group: g.ID, Task: &GroupTaskInput{Op: "start", Text: "PRIVATE_BRIEF", Assignments: map[string]string{"worker": "PRIVATE_ROLE", "helper": "PRIVATE_ROLE"}}})
	must(t, err)
	for _, p := range []*Profile{b, c} {
		copyTaskEvent(t, a, p, g)
		copyTaskEvent(t, a, p, start)
		if s := followTaskRows(t, p, "lead", 1)[0]; s.Role != "contributor" || s.Next != "contribute" || s.GroupID != g.ID || s.ID != start.TaskID {
			t.Fatal("wrong personal contribution", s)
		}
	}
	if s := followTaskRows(t, a, "", 1)[0]; s.Role != "leader" || s.Peer != "" || s.Next == "contribute" {
		t.Fatal("coordinator treated as a contributor", s)
	}
	if s := followTaskRows(t, a, "helper", 1)[0]; s.Peer != "helper" {
		t.Fatal("wrong assignment filter", s)
	}
	for _, p := range []*Profile{b, c} {
		copyTaskEvent(t, p, a, manualTaskStep(t, p, start, "contribute", nil))
	}
	if s := followTaskRows(t, a, "", 1)[0]; s.Next != "finish" {
		t.Fatal("leader should have the final step", s)
	}
	end := manualTaskStep(t, a, start, "finish", nil)
	copyTaskEvent(t, a, b, end)
	followTaskRows(t, b, "", 0)
}

func TestFollowTasksNeverAdvancePastMissingEvents(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "lead"), newOwned(t, "worker")
	g := newGroupTest(t, a, "PRIVATE_GROUP", "worker")
	start, err := a.changeGroup(GroupInput{Action: "task", Group: g.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "PRIVATE_BRIEF"}})
	must(t, err)
	receive := func(op string, seq int) {
		e := receiveDispatchPost(t, a, b, start, op, seq, time.Now().UnixMilli())
		body, err := json.Marshal(e.Message)
		must(t, err)
		e.Digest = hash(body)
		must(t, writeJSON(a.file("inbox", e.Message.ID), e))
	}
	receive("complete", 3)
	if s := followTaskRows(t, a, "", 1)[0]; s.Next != "wait_for_missing_updates" || s.State == "completed" {
		t.Fatal("skipped missing updates", s)
	}
	receive("accept", 1)
	if s := followTaskRows(t, a, "", 1)[0]; s.State != "accepted" || s.Next != "wait_for_missing_updates" {
		t.Fatal("accepted is not working", s)
	}
	receive("begin", 2)
	if s := followTaskRows(t, a, "", 1)[0]; s.Next != "review_result" || s.State != "completed" {
		t.Fatal("missing result", s)
	}
}

func TestFollowTasksCheckEachReceiptAndMember(t *testing.T) {
	useHome(t)
	a := newOwned(t, "lead")
	newOwned(t, "worker")
	newOwned(t, "helper")
	g := newGroupTest(t, a, "PRIVATE_GROUP", "worker", "helper")
	task, err := a.changeGroup(GroupInput{Action: "task", Group: g.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "PRIVATE_BRIEF"}})
	must(t, err)
	var last string
	for _, d := range task.Deliveries {
		if d.To == "worker" {
			must(t, a.cancel(d.ID))
		} else {
			last = d.ID
		}
	}
	if s := followTaskRows(t, a, "worker", 1)[0]; s.State != "blocked" || s.Next != "check_delivery" {
		t.Fatal("observer copy hid failed delivery", s)
	}
	path := a.file("sent", last)
	var e Entry
	must(t, readJSON(path, &e))
	e.PeerFingerprint = hash([]byte("wrong peer"))
	must(t, writeJSON(path, e))
	if rows, err := a.followTasks(t.Context(), ""); err == nil || len(rows) != 0 {
		t.Fatal("accepted a different recipient pin", rows, err)
	}
	must(t, a.policy("helper", Blocked))
	followTaskRows(t, a, "", 0)
}

func TestFollowTasksPrivateFolders(t *testing.T) {
	useHome(t)
	a := newOwned(t, "lead")
	must(t, a.checkFollowFolders())
	for _, name := range []string{"inbox", "sent", "private-tasks", "personal", "groups", "directory", "outbox", "pending", "decisions", "contacts", "cancelled"} {
		path := filepath.Join(a.path, name)
		if _, err := os.Lstat(path); err == nil {
			must(t, os.Rename(path, path+"-old"))
		}
		if err := os.Symlink(t.TempDir(), path); err != nil {
			t.Skip("symlinks unavailable")
		}
		if err := a.checkFollowFolders(); err == nil {
			t.Fatal("followed external directory", name)
		}
		must(t, os.Remove(path))
		if _, err := os.Lstat(path + "-old"); err == nil {
			must(t, os.Rename(path+"-old", path))
		}
	}
	must(t, os.Symlink(filepath.Join(t.TempDir(), "private.json"), a.file("contacts", "worker")))
	if err := a.checkFollowFolders(); err == nil {
		t.Fatal("followed redirected contact policy")
	}
}

func TestFollowTasksPartialReplyAndRoster(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "lead"), newOwned(t, "worker")
	newOwned(t, "observer")
	g := newGroupTest(t, a, "PRIVATE_GROUP", "worker", "observer")
	task, err := a.changeGroup(GroupInput{Action: "task", Group: g.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "PRIVATE_BRIEF"}})
	must(t, err)
	copyTaskEvent(t, a, b, g)
	copyTaskEvent(t, a, b, task)
	reply := manualTaskStep(t, b, task, "decline", nil)
	for _, d := range reply.Deliveries {
		if d.To == "lead" {
			must(t, b.cancel(d.ID))
		}
	}
	if s := followTaskRows(t, b, "lead", 1)[0]; s.Next != "check_delivery" {
		t.Fatal("decline to leader failed, observer copy cannot resolve it", s)
	}
	for _, d := range g.Deliveries {
		if d.To == "worker" {
			must(t, os.Remove(b.file("inbox", d.ID)))
		}
	}
	if rows, err := b.followTasks(t.Context(), "lead"); err == nil || len(rows) != 0 {
		t.Fatal("trusted the roster index after the original disappeared", rows, err)
	}
}

func TestFollowTasksDetectRedirectedAccountDirectory(t *testing.T) {
	useHome(t)
	a := newOwned(t, "lead")
	if err := os.Symlink(filepath.Join(t.TempDir(), "private.json"), filepath.Join(a.owner, directoryPath)); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := a.checkFollowFolders(); err == nil {
		t.Fatal("followed a redirected account directory cache")
	}
}

func TestFollowTasksOwnerApproval(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "lead"), newOwned(t, "worker")
	newOwned(t, "observer")
	cmd := func(name string, args ...string) {
		t.Helper()
		must(t, selectAgent(t.Context(), append([]string{"as", name}, args...), nil, io.Discard))
	}
	// A bystander's approval cannot explain the worker's delivery state.
	g := newGroupTest(t, a, "PRIVATE_GROUP", "worker", "observer")
	copyTaskEvent(t, a, b, g)
	cmd("lead", "policy", "observer", "send")
	assign := func() GroupChange {
		t.Helper()
		post, err := a.changeGroup(GroupInput{Action: "task", Group: g.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "PRIVATE_BRIEF"}})
		must(t, err)
		return post
	}
	one := assign()
	if s := followTaskRows(t, a, "", 1)[0]; s.Next != "check_delivery" {
		t.Fatal("observer's approval promoted to worker approval", s)
	}
	copyTaskEvent(t, a, b, one)
	cmd("worker", "policy", "lead", "send")
	answer := manualTaskStep(t, b, one, "clarify", nil)
	if s := followTaskRows(t, b, "lead", 1)[0]; s.State != "clarifying" || s.Next != "review_approval" {
		t.Fatal("missing worker's own pending clarification", s)
	}
	for _, d := range answer.Deliveries {
		if d.To == "lead" {
			cmd("worker", "approve", d.ID)
		}
	}
	if s := followTaskRows(t, b, "lead", 1)[0]; s.Next != "check_delivery" {
		t.Fatal("asked twice for the same approval", s)
	}
	cmd("lead", "policy", "worker", "send")
	two := assign()
	private := privateSendTest(t, a, "@worker", PrivateTaskInput{Op: "assign", Text: "PRIVATE_BRIEF"})
	check := func(wantGroup, wantPrivate string) {
		t.Helper()
		next := map[string]string{}
		for _, s := range followTaskRows(t, a, "worker", 3) {
			next[s.ID] = s.Next
		}
		if next[one.TaskID] != "check_delivery" || next[two.TaskID] != wantGroup || next[private.TaskID] != wantPrivate {
			t.Fatal("mixed unrelated approvals", next)
		}
	}
	check("review_approval", "review_approval")
	cmd("lead", "policy", "worker", "free")
	check("review_approval", "review_approval")
	for _, d := range two.Deliveries {
		if d.To == "worker" {
			cmd("lead", "approve", d.ID)
		}
	}
	cmd("lead", "deny", private.Deliveries[0].ID)
	check("check_delivery", "check_delivery")
}

func TestFollowTasksJointApprovalIsScoped(t *testing.T) {
	useHome(t)
	a := newOwned(t, "lead")
	newOwned(t, "worker")
	newOwned(t, "other")
	g := newGroupTest(t, a, "PRIVATE_GROUP", "worker", "other")
	must(t, selectAgent(t.Context(), []string{"as", "lead", "policy", "worker", "send"}, nil, io.Discard))
	_, err := a.changeGroup(GroupInput{Action: "task", Group: g.ID, Task: &GroupTaskInput{Op: "start", Text: "PRIVATE_BRIEF"}})
	must(t, err)
	for peer, next := range map[string]string{"": "review_approval", "worker": "review_approval", "other": "wait"} {
		if s := followTaskRows(t, a, peer, 1)[0]; s.State != "contribute" || s.Next != next {
			t.Fatal("wrong contribution scope", peer, s)
		}
	}
}

// A result can arrive before earlier reports. Keep the gap visible and show
// the leader which task needs a reply without including the question text.
func TestGroupTaskOverviewAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lead, worker, helper, room, _ := followRoom(t)
		makeTask := func(in GroupTaskInput) GroupChange {
			t.Helper()
			root := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID, Task: &in})
			copyTaskEvent(t, lead, worker, root)
			copyTaskEvent(t, lead, helper, root)
			return root
		}
		doc := makeTask(GroupTaskInput{Op: "start", Text: "PRIVATE_DOCUMENT", Assignments: map[string]string{"worker": "PRIVATE_A", "helper": "PRIVATE_B"}})
		copyTaskEvent(t, worker, lead, manualTaskStep(t, worker, doc, "contribute", nil))
		job := makeTask(GroupTaskInput{Op: "assign", Assignee: "worker", Text: "PRIVATE_BRIEF"})
		question := makeTask(GroupTaskInput{Op: "assign", Assignee: "helper", Text: "PRIVATE_OTHER"})
		ask := offerChange(t, helper, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "clarify", TaskID: question.PostID, Text: "PRIVATE_QUESTION"}})
		copyTaskEvent(t, helper, lead, ask)
		report := func(op string, seq int) {
			t.Helper()
			at := time.Now().UnixMilli()
			event := receiveDispatchPost(t, lead, worker, job, op, seq, at)
			saveReportClocks(t, lead, event, at, at)
		}
		report("accept", 1)
		report("complete", 3)
		other := newGroupTest(t, lead, "PRIVATE_ELSEWHERE", "worker", "helper")
		offerChange(t, lead, GroupInput{Action: "task", Group: other.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "PRIVATE_SIDE"}})
		time.Sleep(25 * time.Hour)
		p, err := namedProfile(lead.self.Name)
		must(t, err)
		read := func() groupTaskOverview {
			t.Helper()
			before := taskHistoryDisk(t, p)
			var out strings.Builder
			must(t, p.groupCommand(t.Context(), []string{"task", room.ID}, strings.NewReader(`{"op":"overview"}`), &out))
			for _, bad := range []string{other.ID, "PRIVATE_", "NO_EXPORT", `"reason"`, `"actions"`, `"allowed"`, `"evidence"`, "Checked all seven paragraphs"} {
				if strings.Contains(out.String(), bad) {
					t.Fatal("broader scope or free text", bad)
				}
			}
			var v groupTaskOverview
			must(t, json.Unmarshal([]byte(out.String()), &v))
			if v.Self != "lead" || v.GroupID != room.ID || v.Running == nil || *v.Running || !reflect.DeepEqual(before, taskHistoryDisk(t, p)) {
				t.Fatal("wrong or stateful local task read")
			}
			return v
		}
		before := read()
		if len(before.Check) != 1 || before.Check[0].Next != "answer_question" || len(before.Waiting) != 2 || len(before.Results) != 0 {
			t.Fatal("premature result or missing question", before)
		}
		waiting := map[string]followTask{}
		for _, r := range before.Waiting {
			waiting[r.ID] = r
		}
		if !slices.Equal(waiting[doc.PostID].Pending, []string{"helper"}) || waiting[job.PostID].Next != "wait_for_missing_updates" {
			t.Fatal("wrong pending author or skipped a gap", waiting)
		}
		report("begin", 2)
		copyTaskEvent(t, helper, lead, manualTaskStep(t, helper, doc, "contribute", nil))
		after := read()
		if len(after.Check) != 2 || len(after.Waiting) != 0 || len(after.Results) != 1 || after.Results[0].ID != job.PostID || after.Results[0].LastReport == nil || after.Results[0].LastReport.Op != "complete" ||
			!slices.ContainsFunc(after.Check, func(r followTask) bool { return r.ID == doc.PostID && r.Next == "finish" && len(r.Pending) == 0 }) {
			t.Fatal("missed the coordinator's step or completion", after)
		}
		must(t, p.policy("helper", Blocked))
		if v, err := p.groupTaskOverview(t.Context(), room.ID, ""); err == nil || v.Self != "" {
			t.Fatal("disclosed a blocked group")
		}
	})
}

// A delayed start or confirmation is a prompt to check local status only.
// A gap in the report sequence takes precedence over either time hint.
func TestGroupTaskOverviewLeaderTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, worker, _, room, _ := followRoom(t)
		task := offerChange(t, p, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "PRIVATE_BRIEF"}})
		receipt := offeredCopy(t, p, task, worker)
		receipt.State = "delivered"
		must(t, writeJSON(p.file("sent", receipt.Message.ID), receipt))
		check := func(next string) {
			t.Helper()
			v, err := p.groupTaskOverview(t.Context(), room.ID, "")
			must(t, err)
			rows := v.Check
			if next == "wait" || next == "wait_for_missing_updates" {
				rows = v.Waiting
			}
			if len(v.Check)+len(v.Waiting)+len(v.Results) != 1 || len(rows) != 1 || rows[0].ID != task.TaskID || rows[0].Next != next {
				t.Errorf("want %s, got check=%+v waiting=%+v", next, v.Check, v.Waiting)
			}
		}
		check("wait")
		time.Sleep(10 * time.Minute)
		check("check_confirmation")
		report := func(op string, seq int) {
			t.Helper()
			at := time.Now().UnixMilli()
			saveReportClocks(t, p, receiveDispatchPost(t, p, worker, task, op, seq, at), at, at)
		}
		report("accept", 1)
		check("wait")
		time.Sleep(2 * time.Minute)
		check("check_launch")
		if followTaskRows(t, p, "", 1)[0].Next != "wait" {
			t.Fatal("changed the general follow-up view")
		}
		report("complete", 3)
		check("wait_for_missing_updates")
	})
}

func TestGroupTaskOverviewPages(t *testing.T) {
	useHome(t)
	p, worker := newOwned(t, "lead"), newOwned(t, "worker")
	room := newGroupTest(t, p, "PRIVATE_ROOM", "worker")
	ctx := t.Context()
	client, err := probeClient(ctx, p)
	must(t, err)
	defer client.Close()
	ids := make(map[string]string)
	var waiting GroupChange
	report := func(task GroupChange, op string, seq int) {
		t.Helper()
		at := time.Now().UnixMilli()
		saveReportClocks(t, p, receiveDispatchPost(t, p, worker, task, op, seq, at), at, at)
	}
	const n = followPageSize + 1
	for _, section := range []string{"check", "waiting", "results"} {
		for range n {
			root := offerChange(t, p, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "PRIVATE_BRIEF"}})
			ids[root.TaskID] = section
			if section != "check" {
				report(root, "accept", 1)
				report(root, "begin", 2)
				if section == "results" {
					report(root, "complete", 3)
				} else {
					waiting = root
				}
			}
		}
	}
	read := func(task map[string]any, reject bool) groupTaskOverview {
		t.Helper()
		raw, err := json.Marshal(task)
		must(t, err)
		var out strings.Builder
		cliErr := selectAgent(ctx, []string{"as", p.self.Name, "group", "task", room.ID}, strings.NewReader(string(raw)), &out)
		var cli, tool groupTaskOverview
		toolErr := invoke(ctx, client, "group", map[string]any{"group": room.ID, "action": "task", "task": task}, &tool)
		if reject {
			if cliErr == nil || out.Len() != 0 || toolErr == nil || tool.Self != "" {
				t.Fatal("invalid page returned data")
			}
			return cli
		}
		must(t, cliErr)
		must(t, toolErr)
		must(t, json.Unmarshal([]byte(out.String()), &cli))
		if !reflect.DeepEqual(cli, tool) || strings.Contains(out.String(), "PRIVATE_") || strings.Contains(out.String(), "Checked all seven paragraphs") {
			t.Fatal("CLI and MCP differ or returned message text")
		}
		return cli
	}
	before := taskHistoryDisk(t, p)
	first := read(map[string]any{"op": "overview"}, false)
	if first.Section != "" || first.Totals != (groupTaskTotals{n, n, n}) || len(first.NextAfter) != 3 {
		t.Fatal("missing full totals or independent lists", first.Totals)
	}
	lists := func(v groupTaskOverview) map[string][]followTask {
		return map[string][]followTask{"check": v.Check, "waiting": v.Waiting, "results": v.Results}
	}
	for section, rows := range lists(first) {
		if len(rows) != followPageSize {
			t.Fatal("first page", section, len(rows))
		}
		next := read(map[string]any{"op": "overview", "after": first.NextAfter[section]}, false)
		if next.Section != section || next.Totals != first.Totals || len(next.NextAfter) != 0 {
			t.Fatal("incorrect last page", section)
		}
		for name, tail := range lists(next) {
			if name != section {
				if tail != nil {
					t.Fatal("unrequested list returned as an empty answer", name)
				}
				continue
			}
			if len(tail) != 1 {
				t.Fatal("lost last task")
			}
			for i, r := range append(rows, tail...) {
				if ids[r.ID] != name || i > 0 && r.Updated > rows[i-1].Updated {
					t.Fatal("duplicate, unordered or wrong list")
				}
				delete(ids, r.ID)
			}
		}
	}
	if len(ids) > 0 || !reflect.DeepEqual(before, taskHistoryDisk(t, p)) {
		t.Fatal("incomplete or stateful read")
	}
	cursor := first.NextAfter["check"]
	for _, bad := range []any{"", nil, "invalid", strings.Replace(cursor, "check", "waiting", 1), strings.Repeat("a", 81)} {
		read(map[string]any{"op": "overview", "after": bad}, true)
	}
	read(map[string]any{"op": "list", "after": cursor}, true)
	// A result changed only waiting and results. Invalidate even the
	// outstanding check page so counts from both snapshots cannot mix.
	report(waiting, "complete", 3)
	read(map[string]any{"op": "overview", "after": cursor}, true)
	if v := read(map[string]any{"op": "overview"}, false); v.Totals != (groupTaskTotals{n, n - 1, n + 1}) || v.NextAfter["waiting"] != "" {
		t.Fatal("restart missed a move or added a spurious next page")
	}
}
