package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
)

// Deliver the real queued envelopes into three isolated profile directories.
// The coordinator receives both contributions and both reviews before finish.
func draftTaskRoom(t *testing.T) (a, b, c *Profile, start, finish GroupChange) {
	t.Helper()
	a, b, c, start = manualTaskRoom(t, GroupTaskInput{Review: true})
	for _, op := range []string{"contribute", "review"} {
		for _, peer := range []*Profile{b, c} {
			post := manualTaskStep(t, peer, start, op, nil)
			copyTaskEvent(t, peer, a, post)
			if peer == b {
				copyTaskEvent(t, peer, c, post)
			} else {
				copyTaskEvent(t, peer, b, post)
			}
		}
	}
	finish = manualTaskStep(t, a, start, "finish", nil)
	copyTaskEvent(t, a, b, finish)
	copyTaskEvent(t, a, c, finish)
	return
}

func TestGroupDraftTaskSourceProtocol(t *testing.T) {
	// Disable foreground connections and advance only the test clock while
	// the unmodified send command waits for its local delivery receipts.
	t.Setenv("PEERFINCH_ROUTE", "offline-test")
	synctest.Test(t, func(t *testing.T) {
		a, b, c, start, finish := draftTaskRoom(t)
		const title = "新生见面会"
		read := func(p *Profile) GroupDraftResult {
			t.Helper()
			var out bytes.Buffer
			must(t, p.groupCommand(t.Context(), []string{"draft", start.ID}, strings.NewReader(`{"title":"新生见面会"}`), &out))
			var draft GroupDraftResult
			must(t, json.Unmarshal(out.Bytes(), &draft))
			return draft
		}
		if got := read(a); got.State != "not_found" || got.VersionCount != 0 {
			t.Fatal("finish published an implicit draft", got)
		}
		s := readManualTask(t, a, start)
		if s.Phase != "finished" || len(s.Contributions) != 2 || len(s.Reviews) != 2 || s.Summary == nil || s.Summary.PostID != finish.PostID {
			t.Fatal("wrong summary", s)
		}
		body, err := json.Marshal(groupBody{Title: title, Text: s.Summary.Text, ReplyTo: messageRef(s.Summary.PostID)})
		must(t, err)
		var out bytes.Buffer
		send := func() error {
			out.Reset()
			return a.groupCommand(t.Context(), []string{"send", start.ID}, bytes.NewReader(body), &out)
		}
		must(t, send())
		var first GroupChange
		must(t, json.Unmarshal(out.Bytes(), &first))
		if first.PostID == "" || first.PostID == finish.PostID || len(first.Deliveries) != 2 {
			t.Fatal("expected one new version", first)
		}
		copyTaskEvent(t, a, b, first)
		copyTaskEvent(t, a, c, first)
		if err := send(); err == nil {
			t.Fatal("allowed duplicate first version")
		}
		for _, p := range []*Profile{a, b, c} {
			got := read(p)
			if got.State != "single" || got.HeadCount != 1 || got.VersionCount != 1 || len(got.Versions) != 1 ||
				got.Versions[0].PostID != first.PostID || len(got.Versions[0].Parents) != 0 || got.Versions[0].Text != s.Summary.Text {
				t.Fatal("wrong first version", got)
			}
			g, err := p.findGroup(start.ID)
			must(t, err)
			history, err := p.groupHistory(g, first.PostID)
			must(t, err)
			before := mergeRecords(t, p)
			want := &draftTaskSource{TaskID: start.PostID, FirstPostID: first.PostID, FinishPostID: finish.PostID}
			checkDraftSource(t, p, g, title, first.PostID, want, nil)
			if !reflect.DeepEqual(before, mergeRecords(t, p)) {
				t.Fatal("lookup changed mail, approvals or outbox")
			}
			if len(history.Messages) != 1 || history.Messages[0].ReplyTo != finish.PostID || history.Messages[0].Task != nil {
				t.Fatal("reply link lost", history)
			}
		}
	})
}

func checkDraftSource(t *testing.T, p *Profile, g *groupState, title, id string, want *draftTaskSource, wantErr error) {
	t.Helper()
	got, err := p.readDraftTaskSource(t.Context(), g, GroupDraftQuery{Title: title, PostID: messageRef(id)})
	if !errors.Is(err, wantErr) || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, %v, want %#v, %v", got, err, want, wantErr)
	}
	if got != nil {
		raw, err := json.Marshal(got)
		must(t, err)
		var keys map[string]string
		must(t, json.Unmarshal(raw, &keys))
		if len(keys) != 3 || keys["first_post_id"] != want.FirstPostID || keys["finish_post_id"] != want.FinishPostID || keys["task_id"] != want.TaskID {
			t.Fatal("unexpected task data", string(raw))
		}
	}
}

func TestGroupDraftTaskSourceLineage(t *testing.T) {
	a, b, c, start, finish := draftTaskRoom(t)
	g, err := a.findGroup(start.ID)
	must(t, err)
	const title = "Issue"
	text := readManualTask(t, a, start).Summary.Text
	post := func(author *Profile, reply, text string, parents ...string) string {
		t.Helper()
		h := groupHeader{Kind: "post", ID: start.ID, Revision: 1, Nonce: randomID(), Title: title, ReplyTo: reply, Parents: parents}
		return storeThreadPost(t, a, author, h, text)
	}
	first := post(b, finish.PostID, text)
	left := post(b, "", "Shorter", first)
	right := post(c, "", "Clearer", first)
	both := post(c, "", "Merged", left, right)
	independent := post(c, "", text)
	later := post(c, finish.PostID, text, independent)
	mixed := post(c, "", "Merged", both, later)
	second := post(c, finish.PostID, text)
	otherMerge := post(b, "", "Merged", first, second)
	want := &draftTaskSource{TaskID: start.PostID, FirstPostID: first, FinishPostID: finish.PostID}
	for _, id := range []string{first, left, right, both} {
		checkDraftSource(t, a, g, title, id, want, nil)
	}
	checkDraftSource(t, a, g, title, second, &draftTaskSource{TaskID: start.PostID, FirstPostID: second, FinishPostID: finish.PostID}, nil)
	// Neither the same title, same body, a later reply nor a root in a
	// parallel branch may lend a source to an independent first version.
	for _, id := range []string{independent, later, mixed, otherMerge, post(b, start.PostID, text),
		post(b, finish.PostID, "different"), post(b, finish.Deliveries[0].ID, text), post(b, "", finish.PostID)} {
		checkDraftSource(t, a, g, title, id, nil, nil)
	}
	checkDraftSource(t, a, g, "Other", first, nil, errDraftCommentsHistory)
	checkDraftSource(t, a, g, title, post(b, "", "Broken", randomID()), nil, errDraftCommentsHistory)
	foreign := newGroupTest(t, a, "Another", b.self.Name)
	other, err := a.findGroup(foreign.ID)
	must(t, err)
	external := storeThreadPost(t, a, b, groupHeader{Kind: "post", ID: foreign.ID, Revision: 1, Nonce: randomID(), Title: title, ReplyTo: finish.PostID}, text)
	checkDraftSource(t, a, other, title, external, nil, nil)
	checkDraftSource(t, a, other, title, first, nil, errDraftCommentsHistory)
}

func TestGroupDraftTaskSourceUnverified(t *testing.T) {
	a, b, c, start, finish := draftTaskRoom(t)
	g, err := b.findGroup(start.ID)
	must(t, err)
	const title = "Issue"
	text := readManualTask(t, b, start).Summary.Text
	draft := func(reply string) string {
		t.Helper()
		return storeThreadPost(t, b, a, groupHeader{Kind: "post", ID: start.ID, Revision: 1, Nonce: randomID(), Title: title, ReplyTo: reply}, text)
	}
	first := draft(finish.PostID)
	events, err := b.visibleGroupEvents(g)
	must(t, err)
	decision, ok := uniqueGroupPost(events, finish.PostID)
	if !ok {
		t.Fatal("missing summary")
	}
	h := decision.Header
	fake := storeThreadPost(t, b, c, h, text)
	checkDraftSource(t, b, g, title, draft(fake), nil, nil)
	note := storeThreadPost(t, b, a, groupHeader{Kind: "post", ID: start.ID, Revision: 1, Nonce: randomID(), ReplyTo: start.PostID}, text)
	checkDraftSource(t, b, g, title, draft(note), nil, nil)
	// A member impersonating the coordinator cannot suppress the real link.
	checkDraftSource(t, b, g, title, first, &draftTaskSource{TaskID: start.PostID, FirstPostID: first, FinishPostID: finish.PostID}, nil)
	h.Nonce = randomID()
	h.Task = &groupTaskMeta{Op: "cancel", Roster: taskRoster(g)}
	cancelled := storeThreadPost(t, b, a, h, text)
	checkDraftSource(t, b, g, title, draft(cancelled), nil, nil)
	checkDraftSource(t, b, g, title, first, nil, nil)
	// A second authenticated copy with the same shared ID is ambiguous.
	sibling, err := c.findGroup(start.ID)
	must(t, err)
	version := storeThreadPost(t, c, a, groupHeader{Kind: "post", ID: start.ID, Revision: 1, Nonce: randomID(), Title: title, ReplyTo: finish.PostID}, text)
	storeThreadPost(t, c, a, decision.Header, text)
	checkDraftSource(t, c, sibling, title, version, nil, nil)
}

func TestGroupDraftTaskSourcePublicationAndScope(t *testing.T) {
	a, b, c, start, finish := draftTaskRoom(t)
	g, err := a.findGroup(start.ID)
	must(t, err)
	const title = "Issue"
	first := offerChange(t, a, GroupInput{Action: "send", Group: start.ID, Title: title, ReplyTo: finish.PostID, Text: readManualTask(t, a, start).Summary.Text})
	q := GroupDraftQuery{Title: title, PostID: messageRef(first.PostID)}
	for _, bad := range []GroupDraftQuery{
		{Title: title}, {Title: title, PostID: q.PostID, ListFiles: true},
		{Title: title, PostID: q.PostID, Before: messageRef(randomID())}, {Title: title, PostID: q.PostID, ForMerge: true},
	} {
		if got, err := a.readDraftTaskSource(t.Context(), g, bad); got != nil || !errors.Is(err, errGroupDraftInput) {
			t.Fatal("accepted widened query", got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := a.readDraftTaskSource(ctx, g, q); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation", got, err)
	}
	copyTaskEvent(t, a, b, first)
	copyTaskEvent(t, a, c, first)
	for _, d := range finish.Deliveries {
		must(t, a.cancel(d.ID))
	}
	checkDraftSource(t, a, g, title, first.PostID, nil, nil)
	for _, d := range first.Deliveries {
		must(t, a.cancel(d.ID))
	}
	checkDraftSource(t, a, g, title, first.PostID, nil, errDraftCommentsHistory)
	for _, p := range []*Profile{b, c} {
		state, err := p.findGroup(start.ID)
		must(t, err)
		original := offeredCopy(t, a, finish, p)
		if p == b {
			original.Message.Text += "tampered"
			must(t, writeJSON(p.file("inbox", original.Message.ID), original))
		} else {
			must(t, os.Remove(p.file("inbox", original.Message.ID)))
		}
		checkDraftSource(t, p, state, title, first.PostID, nil, nil)
		// Even missing task originals cannot change ordinary comment reads.
		page, err := p.draftComments(t.Context(), state, q)
		must(t, err)
		if page.CommentCount != 0 {
			t.Fatal("task material leaked into direct comments", page)
		}
	}
}

func TestGroupDraftTaskSourceIsolation(t *testing.T) {
	a, b, _, start, finish := draftTaskRoom(t)
	g, err := a.findGroup(start.ID)
	must(t, err)
	const title = "Issue"
	first := offerChange(t, a, GroupInput{Action: "send", Group: start.ID, Title: title, ReplyTo: finish.PostID, Text: readManualTask(t, a, start).Summary.Text})
	// Missing bodies from other tasks, replies and parallel drafts are
	// outside the selected lineage and the single explicitly linked task.
	unrelated := offerChange(t, a, GroupInput{Action: "task", Group: start.ID, Task: &GroupTaskInput{Op: "start", Text: "Issue"}})
	reply := offerChange(t, a, GroupInput{Action: "send", Group: start.ID, ReplyTo: first.PostID, Text: "Ignore this reply"})
	parallel := storeThreadPost(t, a, b, groupHeader{Kind: "post", ID: start.ID, Revision: 1, Title: title, Nonce: randomID()}, "Independent")
	events, err := a.visibleGroupEvents(g)
	must(t, err)
	sibling, ok := uniqueGroupPost(events, parallel)
	if !ok {
		t.Fatal("missing parallel draft")
	}
	must(t, os.Remove(a.file("inbox", sibling.InboxID)))
	for _, post := range []GroupChange{unrelated, reply} {
		must(t, os.Remove(a.file("sent", post.Deliveries[0].ID)))
	}
	checkDraftSource(t, a, g, title, first.PostID, &draftTaskSource{TaskID: start.PostID, FirstPostID: first.PostID, FinishPostID: finish.PostID}, nil)
	checkDraftSource(t, a, g, title, parallel, nil, errDraftCommentsHistory)
	private := *g
	private.privatePeer = b.self.Name
	checkDraftSource(t, a, &private, title, first.PostID, nil, errGroupDraftInput)
	offerChange(t, a, GroupInput{Action: "rename", Group: start.ID, Name: "Changed"})
	checkDraftSource(t, a, g, title, first.PostID, nil, errGroupState)
}

func TestGroupDraftTaskSourceCommand(t *testing.T) {
	a, b, _, start, finish := draftTaskRoom(t)
	text := readManualTask(t, a, start).Summary.Text
	post := func(name, reply string, parents ...string) string {
		h := groupHeader{Kind: "post", ID: start.ID, Revision: 1, Nonce: randomID(), Title: name, ReplyTo: reply, Parents: parents}
		return storeThreadPost(t, a, b, h, text)
	}
	root := post("First", finish.PostID)
	edit := post("First", "", root)
	another := post("Parallel", "")
	args := []string{"draft", start.ID, "--task-source"}
	lookup := func(name, id string, expected *draftTaskSource) {
		t.Helper()
		b, err := json.Marshal(GroupDraftQuery{Title: name, PostID: messageRef(id)})
		must(t, err)
		var buf bytes.Buffer
		must(t, a.groupCommand(t.Context(), args, bytes.NewReader(b), &buf))
		var out struct {
			GroupID string           `json:"group_id"`
			Title   string           `json:"title"`
			PostID  string           `json:"post_id"`
			Source  *draftTaskSource `json:"task_source"`
			Notice  string           `json:"source_notice"`
		}
		d := json.NewDecoder(&buf)
		d.DisallowUnknownFields()
		must(t, d.Decode(&out))
		if out.GroupID != start.ID || out.Title != name || out.PostID != id || !reflect.DeepEqual(out.Source, expected) || out.Notice == "" {
			t.Fatal(out)
		}
	}
	lookup("First", edit, &draftTaskSource{TaskID: start.PostID, FinishPostID: finish.PostID, FirstPostID: root})
	lookup("Parallel", another, nil)
	for _, in := range []string{"", `{"title":"First"}`, `{"title":"Parallel","post_id":"` + edit + `"}`, `{"title":"First","post_id":"` + edit + `","list_files":true}`, `{"title":"First","post_id":"` + edit + `","before":"` + root + `"}`, `{"title":"First","post_id":"` + finish.PostID + `"}`} {
		var buf bytes.Buffer
		if err := a.groupCommand(t.Context(), args, strings.NewReader(in), &buf); err == nil || buf.Len() != 0 {
			t.Fatal("expanded caller scope", in)
		}
	}
}
