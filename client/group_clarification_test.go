package main

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Deliver over the in-memory transfer pair, including the original ACK.
func clarificationRoom(t *testing.T) (*Profile, *Profile, *Profile, GroupChange, GroupChange) {
	t.Helper()
	useHome(t)
	lead, worker, observer := newOwned(t, "lead"), newOwned(t, "worker"), newOwned(t, "observer")
	room := newGroupTest(t, lead, "发布核对", "worker", "observer")
	task := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "NO_EXPORT brief"}})
	for _, p := range []*Profile{worker, observer} {
		syncTaskCopies(t, lead, p)
	}
	q := manualTaskStep(t, worker, task, "clarify", nil)
	for _, p := range []*Profile{lead, observer} {
		syncTaskCopies(t, worker, p)
	}
	return lead, worker, observer, task, q
}

func TestGroupClarificationAfterRestart(t *testing.T) {
	lead, worker, _, task, q := clarificationRoom(t)
	time.Sleep(3 * time.Millisecond)
	since := time.Now().UnixMilli()
	answer := offerChange(t, lead, GroupInput{Action: "send", Group: task.ID, ReplyTo: q.PostID, Text: "NO_EXPORT reply"})
	syncTaskCopies(t, lead, worker)
	for i, p := range []*Profile{lead, worker} {
		entryHost(t, []string{entryA, entryB}[i])
		must(t, p.rememberHere(t.Context(), io.Discard))
		fresh, err := namedProfile(p.self.Name)
		must(t, err)
		before := names(filepath.Join(p.path, "outbox"))
		progress := runFollow(t, fresh)
		if len(progress.Tasks) != 1 || progress.Tasks[0].Next != "review_clarification_reply" || progress.Tasks[0].State != "clarifying" {
			t.Fatal("missing clarification", progress.Tasks)
		}
		want := clarificationReply{q.PostID, answer.PostID, []string{"delivered", "received"}[i]}
		row := progress.Tasks[0]
		if row.Updated < since || row.ClarificationReply == nil || *row.ClarificationReply != want {
			t.Fatal("wrong reply", row)
		}
		if i == 1 && (len(progress.GroupPosts) != 1 || progress.GroupPosts[0].ReplyToSelf != q.PostID || progress.GroupPosts[0].PostID != answer.PostID) {
			t.Fatal("missed group reply")
		}
		client, err := probeClient(t.Context(), fresh)
		must(t, err)
		defer client.Close()
		var remote followResult
		must(t, invoke(t.Context(), client, "follow_up", map[string]any{"since": since}, &remote))
		if !reflect.DeepEqual(remote.Tasks, progress.Tasks) || !reflect.DeepEqual(remote.GroupPosts, progress.GroupPosts) {
			t.Fatal("new reply missing across date cutoff")
		}
		op := GroupTaskInput{Op: "status", TaskID: task.TaskID}
		raw, err := json.Marshal(op)
		must(t, err)
		var out bytes.Buffer
		must(t, fresh.groupCommand(t.Context(), []string{"task", task.ID}, bytes.NewReader(raw), &out))
		var status, tool GroupTaskStatus
		must(t, json.Unmarshal(out.Bytes(), &status))
		must(t, invoke(t.Context(), client, "group", map[string]any{"action": "task", "group": task.ID, "task": op}, &tool))
		if !reflect.DeepEqual(status, tool) || status.ClarificationReply == nil || *status.ClarificationReply != want ||
			status.NextAction != row.Next || status.State != "clarifying" || status.Next != []string{"wait", "decide"}[i] ||
			status.Seq != 1 || status.Allowed || status.AcceptedAt != 0 || status.StartedAt != 0 || status.LastUpdate == nil || status.LastUpdate.PostID != q.PostID ||
			bytes.Contains(out.Bytes(), []byte("NO_EXPORT reply")) {
			t.Fatal("status changed the decision or exposed reply text", status)
		}
		if !reflect.DeepEqual(before, names(filepath.Join(p.path, "outbox"))) || fresh.running() {
			t.Fatal("lookup started a receiver or changed the queue")
		}
	}
}

func TestGroupClarificationOnlyLatestQuestionAndAssignedPair(t *testing.T) {
	lead, worker, observer, task, q := clarificationRoom(t)
	post := func(from *Profile, parent string) GroupChange {
		t.Helper()
		return offerChange(t, from, GroupInput{Action: "send", Group: task.ID, Text: "NO_EXPORT identical", ReplyTo: parent})
	}
	noReply := func() {
		t.Helper()
		for i, p := range []*Profile{lead, worker} {
			r := followTaskRows(t, p, "", 1)[0]
			if r.Next != []string{"answer_question", "wait"}[i] || r.ClarificationReply != nil {
				t.Fatal("linked unrelated reply", r)
			}
		}
	}
	post(observer, q.PostID)
	syncTaskCopies(t, observer, lead)
	syncTaskCopies(t, observer, worker)
	post(lead, task.TaskID)
	syncTaskCopies(t, lead, worker)
	noReply()
	response := post(lead, q.PostID)
	syncTaskCopies(t, lead, observer)
	pending := followTaskRows(t, lead, "worker", 1)[0]
	if pending.Next != "check_delivery" || pending.ClarificationReply == nil || pending.ClarificationReply.State != "queued" ||
		pending.ClarificationReply.ReplyPostID != response.PostID {
		t.Fatal("observer receipt counted for worker", pending)
	}
	followTaskRows(t, observer, "", 0)
	followTaskRows(t, lead, "observer", 0)
	syncTaskCopies(t, lead, worker)
	second := manualTaskStep(t, worker, task, "clarify", nil)
	syncTaskCopies(t, worker, lead)
	post(lead, q.PostID)
	syncTaskCopies(t, lead, worker)
	noReply()
	latest := post(lead, second.PostID)
	syncTaskCopies(t, lead, worker)
	for _, p := range []*Profile{lead, worker} {
		r := followTaskRows(t, p, "", 1)[0]
		if r.Next != "review_clarification_reply" || r.ClarificationReply == nil ||
			r.ClarificationReply.QuestionPostID != second.PostID || r.ClarificationReply.ReplyPostID != latest.PostID {
			t.Fatal("wrong round", r)
		}
	}
	manualTaskStep(t, worker, task, "decline", nil)
	syncTaskCopies(t, worker, lead)
	if r := followTaskRows(t, lead, "", 1)[0]; r.State != "declined" || r.Next != "review_reason" || r.ClarificationReply != nil {
		t.Fatal("old reply outlived decision", r)
	}
}

func TestGroupClarificationMissingReceipt(t *testing.T) {
	lead, worker, _, task, q := clarificationRoom(t)
	answer := offerChange(t, lead, GroupInput{Action: "send", Group: task.ID, ReplyTo: q.PostID, Mentions: []string{"worker"}, Text: "NO_EXPORT reply"})
	deliver(t, historyLink(t, lead, worker, true))
	sender := runFollow(t, lead).Tasks[0]
	if sender.Next != "check_delivery" || sender.ClarificationReply == nil || sender.ClarificationReply.State != "awaiting_receipt" {
		t.Fatal("unconfirmed reply treated as delivered", sender)
	}
	check := func() {
		t.Helper()
		got := runFollow(t, worker, "@lead")
		if len(got.GroupPosts) != 1 || !got.GroupPosts[0].Mentioned || got.GroupPosts[0].ReplyToSelf != q.PostID ||
			got.GroupPosts[0].PostID != answer.PostID || len(got.Tasks) != 1 || got.Tasks[0].Next != "review_clarification_reply" ||
			got.Tasks[0].ClarificationReply == nil || got.Tasks[0].ClarificationReply.State != "received" {
			t.Fatal("missed or repeated a saved reply", got)
		}
	}
	check()
	syncTaskCopies(t, lead, worker)
	check()
	if row := runFollow(t, lead).Tasks[0]; row.Next != "review_clarification_reply" || row.ClarificationReply == nil || row.ClarificationReply.State != "delivered" {
		t.Fatal("receipt did not refresh next step", row)
	}
}

// A busy chat can first read the notification for an offer or clarification
// after a linked answer has already arrived. The two surfaces must agree.
func TestGroupClarificationLatePreview(t *testing.T) {
	lead, worker, _, task, q := clarificationRoom(t)
	answer := offerChange(t, lead, GroupInput{Action: "send", Group: task.ID, ReplyTo: q.PostID, Text: "answer"})
	syncTaskCopies(t, lead, worker)
	for _, pair := range []struct {
		p      *Profile
		thread string
		post   GroupChange
	}{{lead, entryA, q}, {worker, entryB, task}} {
		t.Run(pair.p.self.Name, func(t *testing.T) {
			c := bindTaskChat(t, pair.p, pair.thread)
			c.state.Dispatch = true
			c.save(t)
			current := c.status(t, task, "status")
			if current.State != "clarifying" || current.NextAction != "review_clarification_reply" || current.ClarificationReply == nil || current.ClarificationReply.ReplyPostID != answer.PostID {
				t.Fatal("missing linked answer", current.NextAction)
			}
			preview := c.read(t, pair.post)
			if len(preview.Messages) != 1 || len(preview.Executions)+len(preview.TaskOffers)+len(preview.Collaboration) != 0 {
				t.Fatal("stale preview supplied new work", preview)
			}
			g := preview.Messages[0].Group
			if g == nil || g.Task == nil || g.Task.NextAction != current.NextAction || g.Task.State != current.State || g.Task.UpdatedAt != current.UpdatedAt {
				t.Fatal("delayed preview disagrees with task status", g)
			}
		})
	}
}

func TestGroupClarificationLostQuestionReceipt(t *testing.T) {
	lead, worker, _, task, _ := clarificationRoom(t)
	q := manualTaskStep(t, worker, task, "clarify", nil)
	deliver(t, historyLink(t, worker, lead, true))
	if row := followTaskRows(t, worker, "lead", 1)[0]; row.Next != "check_delivery" || row.ClarificationReply != nil {
		t.Fatal("missing question receipt needs attention before a reply", row)
	}
	answer := offerChange(t, lead, GroupInput{Action: "send", Group: task.ID, ReplyTo: q.PostID, Text: "NO_EXPORT reply"})
	syncTaskCopies(t, lead, worker)
	chat := bindTaskChat(t, worker, entryB)
	s := chat.status(t, task, "status")
	want := clarificationReply{q.PostID, answer.PostID, "received"}
	if s.NextAction != "review_clarification_reply" || s.ClarificationReply == nil || *s.ClarificationReply != want ||
		s.State != "clarifying" || s.Next != "decide" || s.Allowed || s.AcceptedAt != 0 || s.StartedAt != 0 {
		t.Fatal("received reply changed the decision or was missed", s)
	}
	got := runFollow(t, worker, "@lead")
	if len(got.Tasks) != 1 || got.Tasks[0].Next != s.NextAction || got.Tasks[0].ClarificationReply == nil || *got.Tasks[0].ClarificationReply != want {
		t.Fatalf("status next_action=%s, follow-up=%+v", s.NextAction, got.Tasks)
	}
	if state := offeredCopy(t, worker, q, lead).State; state != "awaiting_receipt" {
		t.Fatal("answer changed original question receipt", state)
	}
}
