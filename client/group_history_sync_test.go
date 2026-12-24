package main

import (
	"errors"
	"path/filepath"
	"testing"
)

// Use the normal offer, delivery, deduplication and receipt code. A fresh
// pair represents a new connection, preserving only each peer's profile.
func historyLink(t *testing.T, from, to *Profile, loseAck bool) *transfer {
	t.Helper()
	a, err := from.get(to.self.Name)
	must(t, err)
	b, err := to.get(from.self.Name)
	must(t, err)
	tx, rx := &transfer{p: from, peer: a}, &transfer{p: to, peer: b}
	tx.send = rx.receive
	rx.send = func(f frame) error {
		if f.Type == "ack" && loseAck {
			return nil
		}
		return tx.receive(f)
	}
	return tx
}
func syncTaskCopies(t *testing.T, from, to *Profile) {
	t.Helper()
	from.processTaskHistory()
	tx := historyLink(t, from, to, false)
	for range len(names(filepath.Join(from.path, "outbox"))) {
		deliver(t, tx)
	}
}

func acceptedHistoryTask(t *testing.T) (*Profile, *taskTestChat, *Profile, GroupChange) {
	t.Helper()
	useHome(t)
	lead, worker := newOwned(t, "lead"), newOwned(t, "worker")
	room := newGroupTest(t, lead, "Checks", "worker")
	syncTaskCopies(t, lead, worker)
	task := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "Check the totals"}})
	syncTaskCopies(t, lead, worker)
	chat := bindTaskChat(t, worker, testChatID)
	chat.state.Dispatch = true
	chat.save(t)
	_, err := worker.acceptDispatch(t.Context(), task.ID, task.TaskID, true, nil)
	must(t, err)
	syncTaskCopies(t, worker, lead)
	return lead, chat, newOwned(t, "helper"), task
}

func TestHistoryJoinAfterProgress(t *testing.T) {
	lead, chat, helper, task := acceptedHistoryTask(t)
	worker := chat.Profile
	claim, err := chat.claimDispatch(t.Context(), task.ID, task.TaskID)
	must(t, err)
	if !claim.Claimed {
		t.Fatal("not claimed")
	}
	manualTaskStep(t, worker, task, "begin", nil)
	progress := manualTaskStep(t, worker, task, "progress", nil)
	syncTaskCopies(t, worker, lead)
	roster := offerChange(t, lead, GroupInput{Action: "add", Group: task.ID, Members: []string{helper.self.Name}})
	copyTaskEvent(t, lead, worker, roster)
	worker.processTaskHistory()
	// A non-owner can come online before the owner. No owner snapshot, no access.
	deliver(t, historyLink(t, worker, helper, true))
	syncTaskCopies(t, worker, helper)
	if g, err := helper.loadGroup(task.ID); err != nil || g != nil {
		t.Fatal("unverified group", err)
	}
	syncTaskCopies(t, lead, helper)
	if len(names(filepath.Join(helper.path, "inbox"))) != 5 {
		t.Fatal("expected roster and four distinct task events")
	}
	// Duplicates of the same roster must not re-queue past posts.
	copyTaskEvent(t, lead, worker, roster)
	syncTaskCopies(t, worker, helper)
	for _, p := range []*Profile{lead, worker, helper} {
		s := readManualTask(t, p, task)
		if s.State != "in_progress" || s.TaskID != task.TaskID || s.Seq != 3 || s.LastUpdate == nil || s.LastUpdate.PostID != progress.PostID || s.CanAssist != (p == helper) {
			t.Fatal(p.self.Name, "lost original progress or role", s)
		}
	}
	if len(helper.log("", 50, true)) != 1 {
		t.Fatal("history appeared in fresh mail")
	}
	for _, id := range names(filepath.Join(helper.path, "inbox")) {
		var e Entry
		must(t, readJSON(helper.file("inbox", id), &e))
		h, _, _ := parseGroup(e.Message.Text)
		if h.Kind == "roster" {
			continue
		}
		if !e.Historical {
			t.Fatal("past post lost silent flag")
		}
		if _, ok := helper.checkArrival(ownerAccount{}, alertOptions{}, id); ok {
			t.Fatal("replayed old alert")
		}
	}
	if _, err := helper.claimDispatch(t.Context(), task.ID, task.TaskID); !errors.Is(err, errTaskPermission) {
		t.Fatal("inherited original assignment", err)
	}
	for _, op := range []string{"begin", "progress", "cancel", "contribute"} {
		manualTaskStep(t, helper, task, op, errTaskPhase)
	}
	supplement := manualTaskStep(t, helper, task, "assist", nil)
	syncTaskCopies(t, helper, lead)
	syncTaskCopies(t, helper, worker)
	final := offerChange(t, worker, GroupInput{Action: "task", Group: task.ID, Task: &GroupTaskInput{TaskID: task.TaskID, Op: "complete", Text: "Checked", Evidence: "95 in both columns"}})
	syncTaskCopies(t, worker, lead)
	syncTaskCopies(t, worker, helper)
	manualTaskStep(t, helper, task, "assist", errTaskPhase)
	late := newOwned(t, "late")
	next := offerChange(t, lead, GroupInput{Action: "add", Group: task.ID, Members: []string{late.self.Name}})
	for _, p := range []*Profile{worker, helper} {
		copyTaskEvent(t, lead, p, next)
		syncTaskCopies(t, p, late)
	}
	syncTaskCopies(t, lead, late)
	for _, p := range []*Profile{lead, worker, helper, late} {
		s := readManualTask(t, p, task)
		if s.State != "completed" || s.Next != "done" || s.Summary == nil || s.Summary.PostID != final.PostID || s.CanAssist || len(s.Assists) != 1 || s.Assists[0].PostID != supplement.PostID || s.Seq != 4 || s.Assignee != "worker" {
			t.Fatal(p.self.Name, "different result", s)
		}
		g, err := p.findGroup(task.ID)
		must(t, err)
		records, err := p.groupPosts(g)
		must(t, err)
		if len(records) != 6 {
			t.Fatal(p.self.Name, "expected exactly six task records", len(records))
		}
	}
}

func TestHistoryEpochAndAuthorChecks(t *testing.T) {
	lead, chat, helper, task := acceptedHistoryTask(t)
	growRoster(t, lead, chat, helper, task)
	worker := chat.Profile
	worker.processTaskHistory()
	var past Entry
	for _, id := range names(filepath.Join(worker.path, "outbox")) {
		var e Entry
		must(t, readJSON(worker.file("sent", id), &e))
		if e.Message.To == helper.self.Name {
			past = e
		}
	}
	if past.Message.ID == "" || !worker.groupOffer(past) {
		t.Fatal("missing assistant history")
	}
	tampered := past
	tampered.Message.Text += "!"
	if worker.groupOffer(tampered) {
		t.Fatal("edited copy was offered")
	}
	tampered = past
	tampered.Message.To = lead.self.Name
	tampered.PeerFingerprint = hash(lead.card().Key)
	if worker.groupOffer(tampered) {
		t.Fatal("old member treated as new")
	}
	// The joiner must not accept a forged revision, sender or audience.
	g, err := helper.findGroup(task.ID)
	must(t, err)
	h, _, _ := parseGroup(past.Message.Text)
	h.Kind = "post"
	ev := groupEvent{Historical: true, InboxID: past.Message.ID, Author: worker.self.Name, Pin: hash(worker.card().Key), Header: h, At: past.Message.Created}
	visible := func(e groupEvent) bool { return g.visible(e, helper.self.Name, hash(helper.card().Key)) }
	if !visible(ev) {
		t.Fatal("valid authored history hidden")
	}
	wrong := ev
	wrong.Pin = hash(lead.card().Key)
	if visible(wrong) {
		t.Fatal("accepted mismatched author pin")
	}
	wrong = ev
	wrong.Header.Revision++
	if visible(wrong) {
		t.Fatal("accepted wrong revision")
	}
	wrong = ev
	wrong.Header.Task = nil
	if visible(wrong) {
		t.Fatal("ordinary chat leaked")
	}
	ev.Header.Task.Roster = hash([]byte("wrong audience"))
	if visible(ev) {
		t.Fatal("accepted wrong roster")
	}
	remove := offerChange(t, lead, GroupInput{Action: "remove", Group: task.ID, Members: []string{helper.self.Name}})
	copyTaskEvent(t, lead, worker, remove)
	checkRevoked(t, worker, past)
	growRoster(t, lead, chat, helper, task)
	worker.processTaskHistory()
	for _, id := range names(filepath.Join(worker.path, "outbox")) {
		var e Entry
		must(t, readJSON(worker.file("sent", id), &e))
		if e.Message.To == helper.self.Name {
			t.Fatal("old history revived by re-invite")
		}
	}
}

// A backlog bigger than a single peer's window must resume after restart.
// Another offline newcomer cannot block the online one, nor can a replay
// consume an ordinary message slot in the user's inbox.
func TestHistoryWindowRestart(t *testing.T) {
	useHome(t)
	lead, writer := newOwned(t, "lead"), newOwned(t, "writer")
	room := newGroupTest(t, lead, "Backlog", "writer")
	syncTaskCopies(t, lead, writer)
	const total = 13
	originals := map[string]int64{}
	for range total {
		task := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "start", Text: "Edit this title"}})
		g, err := lead.findGroup(room.ID)
		must(t, err)
		view, err := lead.groupHistory(g, task.PostID)
		must(t, err)
		originals[task.PostID] = view.Messages[0].Created
	}
	syncTaskCopies(t, lead, writer)
	slow, fast := newOwned(t, "slow"), newOwned(t, "fast")
	offerChange(t, lead, GroupInput{Action: "add", Group: room.ID, Members: []string{"slow", "fast"}})
	syncTaskCopies(t, lead, fast)
	g, err := fast.findGroup(room.ID)
	must(t, err)
	page, err := fast.groupHistory(g, "")
	must(t, err)
	if len(page.Messages) == 0 || len(page.Messages) >= total {
		t.Fatal("expected bounded first batch", len(page.Messages))
	}
	lead, err = openProfile(lead.path)
	must(t, err)
	for _, peer := range []*Profile{fast, slow} {
		for range 3 {
			syncTaskCopies(t, lead, peer)
		}
		g, err = peer.findGroup(room.ID)
		must(t, err)
		page, err = peer.groupHistory(g, "")
		must(t, err)
		if len(page.Messages) != total || len(names(filepath.Join(peer.path, "inbox"))) != total+1 {
			t.Fatal("lost or duplicate copies", peer.self.Name, len(page.Messages))
		}
		for _, row := range page.Messages {
			if row.Created != originals[row.PostID] || row.Task == nil || row.Task.Op != "start" {
				t.Fatal("changed original time or identity", row)
			}
		}
	}
	if len(names(lead.historyWorkDir())) != 0 {
		t.Fatal("history queue still marked pending")
	}
}
