package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

// Rebuild from the stored delivery so that a policy change between receipt
// and preview is exercised. An unavailable route must be absent on the wire.
func checkOrdinaryReply(t *testing.T, p *Profile, id, names, want string) {
	t.Helper()
	page, _, err := p.previewPage(alertOptions{Names: names, Preview: "text"}, []string{id}, true)
	must(t, err)
	if len(page.Messages) != 1 || page.Messages[0].ReplyPolicy != want {
		t.Fatalf("want reply policy %q, got %+v", want, page.Messages)
	}
	data, err := json.Marshal(page.Messages[0])
	must(t, err)
	if bytes.Contains(data, []byte(`"reply_policy":`)) != (want != "") {
		t.Fatalf("unexpected reply metadata: %s", data)
	}
	if want == Free {
		stream, err := p.preparePreview(alertOptions{Mode: "stream", Names: names, Preview: "text"}, []string{id}, "")
		must(t, err)
		if stream == "" || bytes.Contains([]byte(stream), []byte("reply_policy")) {
			t.Fatalf("unexpected display-only preview: %s", stream)
		}
	}
}

func TestOrdinaryReplyDirect(t *testing.T) {
	useHome(t)
	p, phone := newOwned(t, "desktop"), newOwned(t, "phone")
	id := storedAlert(t, p, phone, false)
	checkOrdinaryReply(t, p, id, "on", Free)
	checkOrdinaryReply(t, p, id, "off", "")
	file := storedAlert(t, p, phone, true)
	var row Entry
	must(t, readJSON(p.file("inbox", file), &row))
	row.Message.Text = ""
	must(t, writeJSON(p.file("inbox", file), row))
	checkOrdinaryReply(t, p, file, "on", "")

	for _, policy := range []string{Send, Both} {
		must(t, p.policy("phone", policy))
		checkOrdinaryReply(t, p, id, "on", "review")
	}
	must(t, p.policy("phone", Blocked))
	page, _, err := p.previewPage(alertOptions{Names: "on"}, []string{id}, true)
	must(t, err)
	if len(page.Messages) != 0 {
		t.Fatal("blocked sender still visible")
	}
}

func TestOrdinaryReplyGroupAudience(t *testing.T) {
	useHome(t)
	lead, reader, editor := newOwned(t, "lead"), newOwned(t, "reader"), newOwned(t, "editor")
	deliverToReader := func(from *Profile, change GroupChange) string {
		t.Helper()
		copyTaskEvent(t, from, reader, change)
		return offeredCopy(t, from, change, reader).Message.ID
	}
	room := newGroupTest(t, lead, "Review", "reader", "editor")
	copyTaskEvent(t, lead, editor, room)
	checkOrdinaryReply(t, reader, deliverToReader(lead, room), "on", "")
	post := offerChange(t, lead, GroupInput{Action: "send", Group: room.ID, Text: "Ready?", Mentions: []string{"reader"}})
	id := deliverToReader(lead, post)
	checkOrdinaryReply(t, reader, id, "on", Free)
	checkOrdinaryReply(t, reader, id, "off", "")

	// A mention doesn't remove the other recipients or their review policies.
	must(t, reader.policy("editor", Send))
	checkOrdinaryReply(t, reader, id, "on", "review")
	must(t, reader.policy("editor", Blocked))
	checkOrdinaryReply(t, reader, id, "on", "")
	must(t, reader.policy("editor", Free))

	draft := offerChange(t, lead, GroupInput{Action: "send", Group: room.ID, Text: "Ready?", Title: "Opening"})
	checkOrdinaryReply(t, reader, deliverToReader(lead, draft), "on", "")
	// A contribution can arrive before its root. Even if its task metadata
	// cannot yet be displayed, its body must not become a chat question.
	task := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "start", Text: "Write"}})
	copyTaskEvent(t, lead, editor, task)
	step := manualTaskStep(t, editor, task, "contribute", nil)
	checkOrdinaryReply(t, reader, deliverToReader(editor, step), "on", "")
	checkOrdinaryReply(t, reader, deliverToReader(lead, task), "on", "")

	newOwned(t, "another")
	add := offerChange(t, lead, GroupInput{Action: "add", Group: room.ID, Members: []string{"another"}})
	copyTaskEvent(t, lead, reader, add)
	checkOrdinaryReply(t, reader, id, "on", "")
}

func TestOrdinaryReplySenderLeft(t *testing.T) {
	useHome(t)
	lead, reader, editor := newOwned(t, "lead"), newOwned(t, "reader"), newOwned(t, "editor")
	room := newGroupTest(t, lead, "Review", "reader", "editor")
	copyTaskEvent(t, lead, editor, room)
	copyTaskEvent(t, lead, reader, room)
	post := offerChange(t, editor, GroupInput{Action: "send", Group: room.ID, Text: "Ready?"})
	copyTaskEvent(t, editor, reader, post)
	id := offeredCopy(t, editor, post, reader).Message.ID
	checkOrdinaryReply(t, reader, id, "on", Free)
	// Leaving doesn't bump the group's revision. The original question
	// remains visible but sending to the remaining members would miss its author.
	leave := offerChange(t, editor, GroupInput{Action: "leave", Group: room.ID})
	copyTaskEvent(t, editor, reader, leave)
	checkOrdinaryReply(t, reader, id, "on", "")
}

func TestOrdinaryReplyAlongsidePrivateOffer(t *testing.T) {
	lead, worker, task := privateChats(t)
	worker.state.Recent = append(worker.state.Recent, storedAlert(t, worker.Profile, lead.Profile, false))
	worker.state.Arrivals++
	page := worker.read(t, task)
	if len(page.PrivateOffers) != 1 || len(page.Messages) != 2 || len(page.PrivateExecutions) != 0 {
		t.Fatal("mixed preview lost an item or launched a task", page)
	}
	for _, item := range page.Messages {
		if item.PrivateTask != nil && item.ReplyPolicy != "" || item.PrivateTask == nil && item.ReplyPolicy != Free {
			t.Fatal("mixed preview shared a reply policy", item)
		}
	}
	if len(worker.read(t).Messages) != 0 || len(worker.log("", 0, false)) != 2 {
		t.Fatal("reading a preview repeated an item or generated a reply")
	}
}
