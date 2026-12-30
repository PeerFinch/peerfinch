package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Exercise the same saved conversation through the CLI and an MCP client.
func readGroupThread(t *testing.T, p *Profile, group, seed, before string) GroupThread {
	t.Helper()
	args := []string{"history", group, "--thread", seed}
	query := map[string]any{"action": "history", "group": group, "thread": seed}
	if before != "" {
		args = append(args, before)
		query["before"] = before
	}
	var out bytes.Buffer
	must(t, p.groupCommand(t.Context(), args, nil, &out))
	client, err := probeClient(t.Context(), p)
	must(t, err)
	defer client.Close()
	var remote json.RawMessage
	must(t, invoke(t.Context(), client, "group", query, &remote))
	var a, b GroupThread
	must(t, json.Unmarshal(out.Bytes(), &a))
	must(t, json.Unmarshal(remote, &b))
	if !reflect.DeepEqual(a, b) || len(a.Messages) == 0 || !strings.Contains(a.Source, "draft heads") {
		t.Fatal("inconsistent CLI and MCP thread", a, b)
	}
	for _, data := range [][]byte{out.Bytes(), remote} {
		for _, forbidden := range []string{`"heads":`, `"bytes":`, "Unrelated", "Private note"} {
			if bytes.Contains(data, []byte(forbidden)) {
				t.Fatalf("unexpected %s in thread", forbidden)
			}
		}
	}
	return a
}

func TestGroupThreadAcrossAuthors(t *testing.T) {
	a, b, c := queueFriends(t)
	must(t, b.add(c.card()))
	must(t, c.add(b.card()))
	room := newGroupTest(t, a, "Launch", "wang", "qing")
	members := []*Profile{a, b, c}
	share := func(p *Profile, post GroupChange) {
		t.Helper()
		for _, peer := range members {
			if peer != p {
				copyTaskEvent(t, p, peer, post)
			}
		}
	}
	share(a, room)
	post := func(p *Profile, in GroupInput) GroupChange {
		t.Helper()
		in.Action, in.Group = "send", room.ID
		sent := offerChange(t, p, in)
		share(p, sent)
		return sent
	}
	root := post(a, GroupInput{Text: "Release notes", Title: "March", Mentions: []string{"wang"}})
	question := post(b, GroupInput{Text: "Check the opening?", ReplyTo: root.PostID})
	post(c, GroupInput{Text: "Unrelated " + question.PostID, Mentions: []string{"wang"}})
	// A draft parent or a matching title alone does not establish a reply.
	edit := post(c, GroupInput{Text: "Unrelated revision", Title: "March", Parents: []string{root.PostID}})
	post(c, GroupInput{Text: "Unrelated article", Title: "Unrelated title"})
	answer := post(c, GroupInput{Text: "Use the short version.", ReplyTo: question.PostID})
	sibling := post(b, GroupInput{Text: "Check spelling too.", ReplyTo: root.PostID})
	file := []byte("Finished copy")
	must(t, os.WriteFile(filepath.Join(a.path, "share", "final.md"), file, 0600))
	final := post(a, GroupInput{Text: "Final", Files: []string{"final.md"}, Title: "March", Parents: []string{edit.PostID}, ReplyTo: answer.PostID})
	private, err := a.queue("wang", "Private note", nil)
	must(t, err)
	other := newGroupTest(t, a, "Another", "wang")
	foreign := offerChange(t, a, GroupInput{Action: "send", Group: other.ID, Text: "Unrelated"})
	linked := []string{root.PostID, question.PostID, answer.PostID, sibling.PostID, final.PostID}
	for _, p := range members {
		g, err := p.findGroup(room.ID)
		must(t, err)
		history, err := p.groupHistory(g, "")
		must(t, err)
		if len(history.Heads) != 2 || !slices.Equal(history.Heads["March"], []string{final.PostID}) {
			t.Fatal("ordinary history lost its draft heads")
		}
		var want []GroupMessage
		for _, m := range history.Messages {
			if slices.Contains(linked, m.PostID) {
				want = append(want, m)
			}
		}
		if len(want) != len(linked) {
			t.Fatal("bad fixture")
		}
		for _, seed := range []string{root.PostID, question.PostID, final.PostID} {
			thread := readGroupThread(t, p, room.Name, seed, "")
			if thread.ThreadRoot != root.PostID || thread.ThreadCount != len(linked) || thread.Group.ID != room.ID || thread.Older || thread.NextBefore != "" || !reflect.DeepEqual(thread.Messages, want) {
				t.Fatal("lost a branch, receipts, mentions or files", thread)
			}
		}
		exact, err := p.groupHistory(g, question.PostID)
		must(t, err)
		if len(exact.Messages) != 1 || exact.Messages[0].PostID != question.PostID || !reflect.DeepEqual(exact.Heads, history.Heads) {
			t.Fatal("changed exact post lookup")
		}
	}
	g, err := a.findGroup(room.ID)
	must(t, err)
	for _, seed := range []string{private.Message.ID, root.Deliveries[0].ID, foreign.PostID} {
		if _, err := a.groupThread(t.Context(), g, seed, ""); !errors.Is(err, errThreadLookup) {
			t.Fatal("accepted unrelated seed", seed, err)
		}
	}
	if _, err := a.repliesPage(t.Context(), "wang", root.Deliveries[0].ID, ""); err == nil {
		t.Fatal("group delivery used as a direct parent")
	}
}

func TestGroupThreadPages(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Launch", "wang")
	copyTaskEvent(t, a, b, room)
	send := func(text, parent string) GroupChange {
		sent := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: text, ReplyTo: parent})
		copyTaskEvent(t, a, b, sent)
		return sent
	}
	root := send("Release", "")
	seed := root.PostID
	for i := 1; i <= 40; i++ {
		if i%4 == 0 {
			send("Unrelated", "")
		}
		seed = send(fmt.Sprint(i), seed).PostID
	}
	g, err := a.findGroup(room.ID)
	must(t, err)
	events, err := a.groupPosts(g)
	must(t, err)
	// Force timestamp ties across both page boundaries. Expect the same
	// order as group history even when a child sorts ahead of its parent.
	var expected []string
	for _, e := range events {
		e.At = 100
		must(t, writeJSON(e.path(a), e))
		if e.Header.ReplyTo != "" || e.postID() == root.PostID {
			expected = append(expected, e.postID())
		}
	}
	slices.Sort(expected)
	if len(expected) != 41 {
		t.Fatal("bad fixture")
	}
	page := func(before string, lo, hi, count int) string {
		t.Helper()
		h := readGroupThread(t, a, room.ID, seed, before)
		if h.ThreadRoot != root.PostID || h.ThreadCount != count || len(h.Messages) != hi-lo || h.Older != (lo != 0) || (h.NextBefore != "") != h.Older {
			t.Fatal("wrong page", h)
		}
		for i, m := range h.Messages {
			if m.PostID != expected[lo+i] || m.Created != 100 {
				t.Fatal("gap or duplicate in page", m)
			}
		}
		return h.NextBefore
	}
	first := page("", 21, 41, 41)
	if !validID.MatchString(first) || slices.Contains(expected, first) {
		t.Fatal("cursor should be scoped")
	}
	// Newer arrivals do not move an already selected boundary.
	send("Later", seed)
	second := page(first, 1, 21, 42)
	page(second, 0, 1, 42)
	peer, err := b.findGroup(room.ID)
	must(t, err)
	for _, test := range []struct {
		p              *Profile
		state          *groupState
		anchor, cursor string
	}{
		{a, g, root.PostID, first}, {a, g, seed, expected[21]}, {a, g, seed, randomID()}, {b, peer, seed, first},
	} {
		if _, err := test.p.groupThread(t.Context(), test.state, test.anchor, test.cursor); !errors.Is(err, errThreadCursor) {
			t.Fatal("wrong thread cursor accepted", err)
		}
	}
	if _, err := a.groupPage(g, "", first); err == nil {
		t.Fatal("thread cursor accepted by whole group")
	}
	// A damaged original on an older page invalidates the full count.
	var e Entry
	oldest := slices.IndexFunc(events, func(e groupEvent) bool { return e.postID() == expected[0] })
	path := a.file("sent", events[oldest].Deliveries[0].ID)
	must(t, readJSON(path, &e))
	e.Message.Text += "changed"
	must(t, writeJSON(path, e))
	if h, err := a.groupThread(t.Context(), g, seed, ""); !errors.Is(err, errThreadLookup) || h.ThreadCount != 0 || len(h.Messages) != 0 {
		t.Fatal("returned partial history", h, err)
	}
}

func TestGroupThreadRejectsInvalidFilters(t *testing.T) {
	a, _ := friends(t)
	room := newGroupTest(t, a, "Room", "wang")
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "Question"})
	seed := root.PostID
	for _, args := range [][]string{
		{"history", room.ID, "--thread"}, {"history", room.ID, "--thread", ""},
		{"history", room.ID, "--thread", "../bad"}, {"history", room.ID, "--thread", randomID()},
		{"history", room.ID, "--thread", seed, ""}, {"history", room.ID, "--thread", seed, seed},
		{"history", room.ID, "--thread", seed, "--before", seed}, {"history", room.ID, seed, "--thread", seed},
		{"show", room.ID, "--thread", seed}, {"send", room.ID, "--thread", seed},
	} {
		var out bytes.Buffer
		if a.groupCommand(t.Context(), args, strings.NewReader(`{"text":"not sent"}`), &out) == nil || out.Len() != 0 {
			t.Fatal("invalid CLI query", args)
		}
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	reject := func(args any) {
		t.Helper()
		var out json.RawMessage
		if invoke(t.Context(), client, "group", args, &out) == nil || len(out) != 0 {
			t.Fatal("invalid MCP query", args)
		}
	}
	for _, bad := range []any{nil, "", true, 1, "../bad", randomID(), root.Deliveries[0].ID} {
		reject(map[string]any{"action": "history", "group": room.ID, "thread": bad})
		reject(map[string]any{"action": "history", "group": room.ID, "thread": seed, "before": bad})
	}
	for k, v := range map[string]any{"post_id": seed, "reply_to": "", "text": "send", "name": "", "files": []string{}, "task": nil, "members": []string{}, "parents": []string{}, "mentions": []string{}, "title": "", "peer": "wang"} {
		reject(map[string]any{"action": "history", "group": room.ID, "thread": seed, k: v})
	}
	for _, action := range []string{"list", "show", "close", "sync", "leave", "send", "task"} {
		reject(map[string]any{"action": action, "group": room.ID, "thread": seed})
	}
	for _, extra := range []string{`"action":"send"`, `"group":"other"`, `"thread":null`, `"thread":"` + randomID() + `"`} {
		reject(json.RawMessage(fmt.Sprintf(`{%s,"action":"history","group":"%s","thread":"%s"}`, extra, room.ID, seed)))
	}
	g, err := a.findGroup(room.ID)
	must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.groupThread(ctx, g, seed, ""); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored canceled read", err)
	}
	if len(names(filepath.Join(a.path, "outbox"))) != 2 || g.status != "active" {
		t.Fatal("query changed group or outbox")
	}
}

// Inject valid, independently received events to exercise ordering and
// malformed links which a compliant local sender would never generate.
func storeThreadPost(t *testing.T, to, from *Profile, h groupHeader, text string) string {
	t.Helper()
	m := Message{ID: randomID(), From: from.self.Name, To: to.self.Name, Created: 100, Text: h.encode(text)}
	e := Entry{Message: m, ReceivedAt: 100, State: "received", PeerFingerprint: hash(from.card().Key)}
	if !h.valid(m.From, e.PeerFingerprint, text, 0) {
		t.Fatal("invalid test post")
	}
	storePageEntry(t, to, "inbox", e)
	must(t, to.indexIncoming(e))
	return h.postID(e.PeerFingerprint)
}

func TestGroupThreadAncestryAndDuplicateIDs(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Launch", "wang")
	g, err := a.findGroup(room.ID)
	must(t, err)
	post := func(parent string) groupHeader {
		return groupHeader{Kind: "post", ID: room.ID, Nonce: randomID(), Revision: 1, ReplyTo: parent}
	}
	reject := func(seed string) {
		t.Helper()
		if result, err := a.groupThread(t.Context(), g, seed, ""); !errors.Is(err, errThreadLookup) || !reflect.DeepEqual(result, GroupThread{}) {
			t.Fatal("unverified thread", result, err)
		}
	}
	pin := hash(b.card().Key)
	parent := post("")
	id := parent.postID(pin)
	reply := post(id)
	child := storeThreadPost(t, a, b, reply, "Reply arrived first")
	reject(child)
	storeThreadPost(t, a, b, parent, "Original")
	if result, err := a.groupThread(t.Context(), g, child, ""); err != nil || result.ThreadRoot != id || result.ThreadCount != 2 {
		t.Fatal("late root", result, err)
	}
	// The same author and nonce with a second envelope must not detach
	// the child from this branch or duplicate it in the result.
	reply.ReplyTo = ""
	storeThreadPost(t, a, b, reply, "Duplicate")
	reject(id)
	reject(child)
	left := post("")
	right := post(left.postID(pin))
	left.ReplyTo = right.postID(pin)
	reject(storeThreadPost(t, a, b, left, "A"))
	reject(storeThreadPost(t, a, b, right, "B"))
	orphan := storeThreadPost(t, a, b, post(randomID()), "No parent")
	reject(orphan)
	ok := storeThreadPost(t, a, b, post(""), "Independent")
	if result, err := a.groupThread(t.Context(), g, ok, ""); err != nil || result.ThreadCount != 1 {
		t.Fatal("unrelated error affected independent thread", result, err)
	}
}

func TestGroupThreadPreservesTaskRoles(t *testing.T) {
	a, b, c, start := manualTaskRoom(t, GroupTaskInput{Assignments: map[string]string{"wang": "Write"}})
	draft := manualTaskStep(t, b, start, "contribute", nil)
	copyTaskEvent(t, b, a, draft)
	g, err := a.findGroup(start.ID)
	must(t, err)
	other := groupHeader{ID: start.ID, Revision: start.Revision, Kind: "post", Nonce: randomID(), Task: &groupTaskMeta{Op: "contribute", Roster: taskRoster(g)}, ReplyTo: start.PostID}
	wrongRole := storeThreadPost(t, a, c, other, "Observer comment")
	h := readGroupThread(t, a, start.ID, draft.PostID, "")
	if h.ThreadCount != 3 || h.ThreadRoot != start.PostID {
		t.Fatal("lost task branch", h)
	}
	for _, m := range h.Messages {
		if m.PostID == wrongRole {
			if m.Task != nil {
				t.Fatal("unverified contribution promoted to a task", m)
			}
		} else if m.Task == nil || m.Task.TaskID != start.PostID {
			t.Fatal("verified task metadata lost", m)
		}
	}
	if s := readManualTask(t, a, start); s.Next != "finish" || len(s.Contributions) != 1 || s.Allowed {
		t.Fatal("query changed task state", s)
	}
}

func TestGroupThreadNewMemberCannotRecoverOldQuestion(t *testing.T) {
	a, b, c := queueFriends(t)
	must(t, b.add(c.card()))
	must(t, c.add(b.card()))
	room := newGroupTest(t, a, "Room", "wang")
	original := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "Original members only"})
	add := offerChange(t, a, GroupInput{Action: "add", Group: room.ID, Members: []string{"qing"}})
	copyTaskEvent(t, a, c, add)
	reply := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, ReplyTo: original.PostID, Text: "After expansion"})
	copyTaskEvent(t, a, c, reply)
	g, err := c.findGroup(room.ID)
	must(t, err)
	h, err := c.groupHistory(g, reply.PostID)
	must(t, err)
	if len(h.Messages) != 1 || h.Messages[0].ReplyTo != original.PostID {
		t.Fatal("bad fixture")
	}
	for _, seed := range []string{original.PostID, reply.PostID} {
		if result, err := c.groupThread(t.Context(), g, seed, ""); !errors.Is(err, errThreadLookup) || len(result.Messages) != 0 {
			t.Fatal("incomplete thread disclosed", result, err)
		}
	}
}

func TestGroupRejectsClearedReferences(t *testing.T) {
	a, _ := friends(t)
	room := newGroupTest(t, a, "Launch", "wang")
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "Original"})
	badCLI := func(args []string, body string) {
		t.Helper()
		var out bytes.Buffer
		if a.groupCommand(t.Context(), args, strings.NewReader(body), &out) == nil || out.Len() != 0 {
			t.Fatal("silently widened CLI request", args, body)
		}
	}
	badCLI([]string{"history", room.ID, ""}, "")
	badCLI([]string{"history", room.ID, "--before", ""}, "")
	for _, body := range []string{`{"text":"Reply","reply_to":""}`, `{"text":"Reply","reply_to":null}`} {
		badCLI([]string{"send", room.ID}, body)
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	for _, blank := range []any{"", nil} {
		for _, query := range []map[string]any{
			{"action": "history", "group": room.ID, "post_id": blank},
			{"action": "history", "group": room.ID, "before": blank},
			{"action": "send", "group": room.ID, "text": "Reply", "reply_to": blank},
		} {
			var out json.RawMessage
			if invoke(t.Context(), client, "group", query, &out) == nil || len(out) != 0 {
				t.Fatal("silently widened MCP request", query)
			}
		}
	}
	if len(names(filepath.Join(a.path, "outbox"))) != 2 {
		t.Fatal("queued a standalone post for a malformed reply")
	}
	// Omitted optional fields remain valid, as does a real post ID.
	for _, query := range []map[string]any{{"action": "history", "group": room.ID}, {"action": "history", "group": room.ID, "post_id": root.PostID}} {
		var out GroupHistory
		must(t, invoke(t.Context(), client, "group", query, &out))
		if len(out.Messages) != 1 || out.Messages[0].PostID != root.PostID || out.Heads == nil {
			t.Fatal("changed regular history", out)
		}
	}
}

func TestGroupThreadRemovalAndRejoin(t *testing.T) {
	a, b, c := queueFriends(t)
	room := newGroupTest(t, a, "Launch", b.self.Name, c.self.Name)
	copyTaskEvent(t, a, b, room)
	original := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "Original"})
	copyTaskEvent(t, a, b, original)
	late := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "Unrelated revoked delivery", ReplyTo: original.PostID})
	remove := offerChange(t, a, GroupInput{Action: "remove", Group: room.ID, Members: []string{b.self.Name}})
	copyTaskEvent(t, a, b, remove)
	check := func(status string) {
		t.Helper()
		hits := runGroupFind(t, b, room.ID, GroupFindQuery{Terms: []string{"Original", "revoked"}})
		if len(hits.Messages) != 1 || hits.Messages[0].PostID != original.PostID {
			t.Fatal("search widened archived visibility", hits)
		}
		h := readGroupThread(t, b, room.ID, original.PostID, "")
		if h.Group.Status != status || h.ThreadCount != 1 || h.Messages[0].PostID != original.PostID {
			t.Fatal("changed archived visibility", h)
		}
	}
	check("removed")
	rejoin := offerChange(t, a, GroupInput{Action: "add", Group: room.ID, Members: []string{b.self.Name}})
	copyTaskEvent(t, a, b, rejoin)
	g, err := b.findGroup(room.ID)
	must(t, err)
	// Simulate an old copy arriving after both roster notices.
	e := offeredCopy(t, a, late, b)
	e.State, e.ReceivedAt, e.PeerFingerprint = "received", g.latest.At+1, hash(a.card().Key)
	must(t, writeJSON(b.file("inbox", e.Message.ID), e))
	must(t, b.indexIncoming(e))
	check("active")
	if _, err := b.groupThread(t.Context(), g, late.PostID, ""); !errors.Is(err, errThreadLookup) {
		t.Fatal("read an earlier membership's delayed post", err)
	}
}

func TestGroupThreadPreservesUnpublishedDraft(t *testing.T) {
	a, b := friends(t)
	room := newGroupTest(t, a, "Room", b.self.Name)
	root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Text: "Question"})
	must(t, a.policy(b.self.Name, Send))
	draft := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, ReplyTo: root.PostID, Text: "Draft", Title: "March"})
	must(t, a.decide(draft.Deliveries[0].ID, "deny"))
	h := readGroupThread(t, a, room.ID, root.PostID, "")
	i := slices.IndexFunc(h.Messages, func(m GroupMessage) bool { return m.PostID == draft.PostID })
	if i < 0 || !h.Messages[i].Unpublished || h.Messages[i].Deliveries[0].State != "cancelled" {
		t.Fatal("unpublished draft appeared delivered", h)
	}
	hits := runGroupFind(t, a, room.ID, GroupFindQuery{Terms: []string{"March"}})
	if len(hits.Messages) != 1 || !hits.Messages[0].Unpublished || hits.Messages[0].PostID != draft.PostID || hits.Messages[0].Deliveries[0].State != "cancelled" {
		t.Fatal("search misreported unpublished draft", hits)
	}
}
