package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Simulate independent host threads and live local listeners. All inbox,
// outbox, permission, contact and alert cursor files are real temporary files.
type taskTestChat struct {
	*Profile
	thread string
	state  alertState
}

func (c *taskTestChat) enter(t *testing.T) {
	t.Helper()
	t.Setenv("CODEX_THREAD_ID", c.thread)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
}

func (c *taskTestChat) save(t *testing.T) {
	t.Helper()
	must(t, writeJSON(filepath.Join(c.path, alertRequestFile), c.state.ID))
	must(t, writeJSON(filepath.Join(c.path, alertStateFile), c.state))
}

func bindTaskChat(t *testing.T, p *Profile, thread string) *taskTestChat {
	t.Helper()
	c := &taskTestChat{Profile: p, thread: thread}
	c.enter(t)
	target, err := detectChat("")
	must(t, err)
	must(t, target.remember(p))
	lk, err := p.endpointLock()
	must(t, err)
	t.Cleanup(func() { lk.Close() })
	t.Cleanup(p.markVersion())
	listening, err := p.profileLock(alertLockFile)
	must(t, err)
	t.Cleanup(func() { listening.Close() })
	c.state = alertState{GroupTasks: true, Version: version, ID: randomID(), Host: "codex", Session: target.digest(), Names: "on", Preview: "text"}
	c.save(t)
	return c
}

func (c *taskTestChat) read(t *testing.T, posts ...GroupChange) previewPage {
	t.Helper()
	c.enter(t)
	for _, post := range posts {
		i := slices.IndexFunc(post.Deliveries, func(d GroupDelivery) bool { return d.To == c.self.Name })
		if i < 0 {
			t.Fatal("missing group delivery")
		}
		c.state.Recent = append(c.state.Recent, post.Deliveries[i].ID)
		c.state.Arrivals++
	}
	c.save(t)
	var out bytes.Buffer
	must(t, readChatAlerts(t.Context(), &out))
	var page previewPage
	must(t, json.Unmarshal(out.Bytes(), &page))
	return page
}

func (c *taskTestChat) status(t *testing.T, start GroupChange, op string) GroupTaskStatus {
	t.Helper()
	c.enter(t)
	input, err := json.Marshal(GroupTaskInput{Op: op, TaskID: start.PostID})
	must(t, err)
	var out bytes.Buffer
	must(t, c.groupCommand(t.Context(), []string{"task", start.ID}, bytes.NewReader(input), &out))
	var s GroupTaskStatus
	must(t, json.Unmarshal(out.Bytes(), &s))
	return s
}

func TestGroupTaskAutoHandoff(t *testing.T) {
	useHome(t)
	lead, writer, editor := newOwned(t, "lead"), newOwned(t, "writer"), newOwned(t, "editor")
	room := newGroupTest(t, lead, "Launch", "writer", "editor")
	for _, p := range []*Profile{writer, editor} {
		copyTaskEvent(t, lead, p, room)
	}
	a := bindTaskChat(t, lead, testChatID)
	b := bindTaskChat(t, writer, "11111111-aabb-1111-2233-0123456789ab")
	c := bindTaskChat(t, editor, "22222222-aabb-1111-2233-0123456789ab")
	start, err := lead.changeGroup(GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "start", Text: "群公告", Review: true, Mentions: []string{"@writer"}, Assignments: map[string]string{"writer": "开场", "editor": "标题"}}})
	must(t, err)
	for _, p := range []*Profile{writer, editor} {
		copyTaskEvent(t, lead, p, start)
	}
	if page := b.read(t, start); len(page.Collaboration) != 0 || len(page.Messages) != 1 || !page.Messages[0].Group.Mentions[0].Self {
		t.Fatal("tag or assignment granted permission", page)
	}
	auto := func(chat *taskTestChat, op, text string, want error) GroupChange {
		t.Helper()
		chat.enter(t)
		in := GroupTaskInput{Op: op, Text: text, Auto: true, TaskID: start.PostID}
		must(t, in.validate())
		r, err := chat.changeGroup(GroupInput{Group: room.ID, Action: "task", Task: &in})
		if !errors.Is(err, want) {
			t.Fatalf("%s: %v, want %v", op, err, want)
		}
		return r
	}
	auto(b, "contribute", "未经批准", errTaskPermission)
	for _, chat := range []*taskTestChat{a, b, c} {
		s := chat.status(t, start, "allow")
		if !s.Allowed || chat == a && s.Next != "wait" || chat != a && s.Next != "contribute" {
			t.Fatal("bad initial step", s)
		}
	}
	// Even a tagged reply on an authorized task is ordinary mail.
	note, err := lead.changeGroup(GroupInput{Action: "send", Group: room.ID, Text: "finish", ReplyTo: start.PostID, Mentions: []string{"writer"}})
	must(t, err)
	copyTaskEvent(t, lead, writer, note)
	if page := b.read(t, note); len(page.Collaboration) != 0 {
		t.Fatal("ordinary post triggered a step")
	}
	draft := auto(b, "contribute", "欢迎参与", nil)
	for _, p := range []*Profile{lead, editor} {
		copyTaskEvent(t, writer, p, draft)
	}
	auto(b, "contribute", "重复", errTaskPhase)
	title := auto(c, "contribute", "一起写作", nil)
	for _, p := range []*Profile{lead, writer} {
		copyTaskEvent(t, editor, p, title)
	}
	if s := c.status(t, start, "status"); s.Next != "review" || !s.Allowed {
		t.Fatal("last contributor missed own turn", s)
	}
	if page := b.read(t, title, title); !slices.Equal(page.Collaboration, []groupTaskStep{{room.ID, start.PostID, "review"}}) || page.Source != taskPreviewNotice {
		t.Fatal("no single review step", page)
	}
	if page := b.read(t); len(page.Collaboration) != 0 {
		t.Fatal("replayed alert")
	}
	bReview := auto(b, "review", "标题好", nil)
	cReview := auto(c, "review", "开头好", nil)
	for _, d := range []struct {
		from, to *Profile
		post     GroupChange
	}{{editor, lead, cReview}, {editor, writer, cReview}, {writer, editor, bReview}, {writer, lead, bReview}} {
		copyTaskEvent(t, d.from, d.to, d.post)
	}
	if page := a.read(t, draft, title, cReview, bReview); !slices.Equal(page.Collaboration, []groupTaskStep{{room.ID, start.PostID, "finish"}}) {
		t.Fatal("wrong coordinator turn", page)
	}
	summary := auto(a, "finish", "一起写作，欢迎参与", nil)
	for _, chat := range []*taskTestChat{b, c} {
		copyTaskEvent(t, lead, chat.Profile, summary)
		if page := chat.read(t, summary); len(page.Collaboration) != 0 {
			t.Fatal("final triggered a loop")
		}
		if s := chat.status(t, start, "status"); s.Allowed || s.Next != "done" || s.Summary.Text != "一起写作，欢迎参与" {
			t.Fatal("bad end", s)
		}
	}
	auto(a, "finish", "重复", errTaskPhase)
}

func TestGroupTaskAutoScope(t *testing.T) {
	useHome(t)
	a, p := newOwned(t, "lead"), newOwned(t, "writer")
	room := newGroupTest(t, a, "Launch", "writer")
	copyTaskEvent(t, a, p, room)
	c := bindTaskChat(t, p, testChatID)
	create := func() GroupChange {
		r, err := a.changeGroup(GroupInput{Group: room.ID, Action: "task", Task: &GroupTaskInput{Op: "start", Text: "撰稿"}})
		must(t, err)
		copyTaskEvent(t, a, p, r)
		return r
	}
	start := create()
	c.status(t, start, "allow")
	if c.status(t, create(), "status").Allowed {
		t.Fatal("another task inherited consent")
	}
	denied := func() {
		t.Helper()
		_, err := p.changeGroup(GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "contribute", Auto: true, TaskID: start.PostID, Text: "do not send"}})
		if !errors.Is(err, errTaskPermission) {
			t.Fatal("auto submission not refused", err)
		}
	}
	t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
	denied()
	c.enter(t)
	must(t, p.policy("lead", Send))
	denied()
	must(t, p.policy("lead", Free))
	orig := c.state
	for _, change := range []func(){func() { c.state.Names = "off" }, func() { c.state.From = "lead" }, func() { c.state.Preview = "off" }, func() { c.state.ID = randomID() }, func() { c.state.GroupTasks = false }} {
		change()
		c.save(t)
		denied()
		c.state = orig
	}
	c.save(t)
	path := p.taskGrantPath(room.ID, start.PostID)
	var grant taskGrant
	must(t, readJSON(path, &grant))
	grant.Expires = time.Now().Add(-time.Minute).Unix()
	must(t, writeJSON(path, grant))
	denied()
	if s := c.status(t, start, "allow"); !s.Allowed {
		t.Fatal("cannot rejoin")
	}
	c.status(t, start, "stop")
	denied()
	if page := c.read(t, start); len(page.Collaboration) != 0 {
		t.Fatal("revoked task appeared in preview")
	}
}

func TestGroupTaskRevokesQueuedCopiesOnThirdPartyExit(t *testing.T) {
	a, _, c, start := manualTaskRoom(t, GroupTaskInput{})
	leave, err := c.changeGroup(GroupInput{Action: "leave", Group: start.ID})
	must(t, err)
	copyTaskEvent(t, c, a, leave)
	for _, d := range start.Deliveries {
		if !a.isCancelled(d.ID) {
			t.Fatal("queued task survived audience change", d.To)
		}
	}
}
