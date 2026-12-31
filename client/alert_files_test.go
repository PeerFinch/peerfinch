package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestAlertFilesSameNameExactReceipt(t *testing.T) {
	useHome(t)
	p, a, b := newOwned(t, "reader"), newOwned(t, "alpha"), newOwned(t, "beta")
	ownName(t, a, "编辑")
	ownName(t, b, "编辑")
	chat := bindTaskChat(t, p, testChatID)
	chat.state.Started = 1
	const name = "报告.txt"
	save := func(peer *Profile, text string, files ...Attachment) string {
		t.Helper()
		return storePageEntry(t, p, "inbox", Entry{State: "received", Replies: true, PeerFingerprint: hash(peer.card().Key), ReceivedAt: 10,
			Message: Message{ID: randomID(), From: peer.self.Name, To: p.self.Name, Created: 100, Text: text, Files: files}})
	}
	// Equal names, size and clocks. The two agents also share a display name.
	first := save(a, "", Attachment{Name: name, Bytes: []byte("one")})
	second := save(a, "PRIVATE caption", Attachment{Name: name, Bytes: []byte("two")})
	third := save(b, "", Attachment{Name: name, Bytes: []byte("six")})
	// Stream metadata must work even without a corresponding blob.
	large := Attachment{Name: name, Size: MaxFileBytes + 1, SHA256: hash([]byte("large")), Blocks: hash([]byte("blocks"))}
	stream := save(a, "", large, Attachment{Name: "空.txt", SHA256: hash(nil)})
	question := save(a, "Ready?")
	page, raw := readCheckPreview(t, chat, first, second, third, stream, question)
	if len(page.Messages) != 5 || !page.Messages[4].CanReplyOnce || page.Messages[4].FileRef != "" {
		t.Fatal("lost an item or changed an ordinary reply", raw)
	}
	for _, private := range []string{first, second, third, stream, question, large.Blocks, large.SHA256, hash([]byte("one")), p.path, `"files"`, `"size"`, `"sha256"`, `"bytes"`} {
		if strings.Contains(raw, private) {
			t.Fatal("preview disclosed more than names and references")
		}
	}
	refs := map[string]bool{}
	for _, m := range page.Messages[:4] {
		if !strings.HasPrefix(m.FileRef, "file:") || refs[m.FileRef] || m.CanReplyOnce || m.Filenames[0] != name || m.DisplayName != "编辑" {
			t.Fatal("missing, shared or actionable file reference", m)
		}
		refs[m.FileRef] = true
	}
	if m := page.Messages[1]; m.Text != "PRIVATE caption" || m.ReplyRef != p.previewRef(hash(a.card().Key), second) || m.ReplyPolicy != Free {
		t.Fatal("caption lost its ordinary preview metadata")
	}
	get := func(i int, want alertFileResult) {
		t.Helper()
		var out bytes.Buffer
		must(t, boundAlertCommand(t.Context(), []string{"files", page.Messages[i].FileRef}, &out))
		expected, err := json.Marshal(want)
		must(t, err)
		if !bytes.Equal(bytes.TrimSpace(out.Bytes()), expected) {
			t.Fatalf("unexpected file selection or disclosure %s", out.String())
		}
	}
	another := save(a, "", Attachment{Name: name, Bytes: []byte("new")})
	must(t, p.queuePreviews(&chat.state, []string{another}))
	chat.save(t)
	before := taskHistoryDisk(t, p)
	want := alertFileResult{"alpha", first, []FileView{{name, 3, hash([]byte("one"))}}}
	get(0, want)
	get(1, alertFileResult{"alpha", second, []FileView{{name, 3, hash([]byte("two"))}}})
	get(2, alertFileResult{"beta", third, []FileView{{name, 3, hash([]byte("six"))}}})
	get(3, alertFileResult{"alpha", stream, []FileView{{name, large.Size, large.SHA256}, {"空.txt", 0, hash(nil)}}})
	if !reflect.DeepEqual(before, taskHistoryDisk(t, p)) {
		t.Fatal("file lookup changed saved mail or alert state")
	}
	if next := chat.read(t); len(next.Messages) != 1 || refs[next.Messages[0].FileRef] || next.Messages[0].FileRef == "" {
		t.Fatal("lookup replayed or consumed a notification")
	}
	get(0, want)
	if len(chat.read(t).Messages) != 0 {
		t.Fatal("lookup replayed a notification")
	}
	// Retire the first ID page. A new batch must never redirect an old
	// reference to the newest file, even when all names match.
	ids := make([]string, alertBacklog)
	for i := range ids {
		ids[i] = randomID()
	}
	must(t, p.queuePreviews(&chat.state, ids))
	chat.save(t)
	chat.read(t)
	if slices.Contains(chat.state.Recent, first) {
		t.Fatal("first receipt still in live tail")
	}
	get(0, want)

	// A separate, explicit export of this result must save the old version.
	var out bytes.Buffer
	must(t, boundAlertCommand(t.Context(), []string{"files", page.Messages[0].FileRef}, &out))
	var original alertFileResult
	must(t, json.Unmarshal(out.Bytes(), &original))
	target := filepath.Join(t.TempDir(), "copy.txt")
	file := original.Files[0]
	must(t, selectAgent(t.Context(), []string{"as", "reader", "export", original.ID, file.Name, target, "--sha256", file.SHA256}, nil, &out))
	data, err := os.ReadFile(target)
	must(t, err)
	if string(data) != "one" {
		t.Fatal("saved a different same-name version")
	}
}

func TestAlertFilesRecheckScopeAndReceipt(t *testing.T) {
	useHome(t)
	p, a := newOwned(t, "reader"), newOwned(t, "alpha")
	chat := bindTaskChat(t, p, testChatID)
	chat.state.Started = 1
	chat.state.From, chat.state.Pin = "alpha", hash(a.card().Key)
	id := storedAlert(t, p, a, true)
	page, _ := readCheckPreview(t, chat, id)
	ref := page.Messages[0].FileRef
	if ref == "" {
		t.Fatal("no reference for filtered text preview")
	}
	reject := func(args ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := boundAlertCommand(t.Context(), args, &out); err == nil || out.Len() != 0 {
			t.Fatal("invalid lookup exposed data", args)
		}
	}
	for _, bad := range []string{"", id, "file:" + id, "ref:" + id, "file:" + strings.Repeat("a", 64), ref + "0", ref[:37] + randomID()} {
		reject("files", bad)
	}
	reject("files")
	reject("files", ref, "extra")
	reject("read", ref)
	if _, err := p.resolveReply("alpha", chat.state.Pin, ref); err == nil {
		t.Fatal("file reference accepted as a reply target")
	}
	t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
	reject("files", ref)
	var out bytes.Buffer
	if err := p.alertCommand(t.Context(), []string{"files", ref}, nil, &out); err == nil || out.Len() != 0 {
		t.Fatal("profile override selected another chat")
	}
	chat.enter(t)
	original := chat.state
	for _, change := range []func(*alertState){
		func(s *alertState) { s.Names = "off" },
		func(s *alertState) { s.Preview = "off" },
		func(s *alertState) { s.From, s.Pin = "", "" },
		func(s *alertState) { s.Pin = hash(nil) },
		func(s *alertState) { s.ID = randomID() },
		func(s *alertState) { s.Session = randomID() },
		func(s *alertState) { s.Started++ },
		func(s *alertState) { s.Recent = nil },
	} {
		chat.state = original
		change(&chat.state)
		chat.save(t)
		reject("files", ref)
	}
	chat.state = original
	chat.save(t)
	cursor := filepath.Join(p.path, ".alerts-seen.json")
	must(t, writeJSON(cursor, previewCursor{Run: original.ID}))
	reject("files", ref)
	must(t, writeJSON(cursor, previewCursor{Run: original.ID, Through: 1}))
	for _, change := range []string{Send, Both, Blocked} {
		must(t, p.policy("alpha", change))
		reject("files", ref)
	}
	must(t, p.policy("alpha", Free))
	must(t, boundAlertCommand(t.Context(), []string{"files", ref}, &out))
	var row Entry
	must(t, readJSON(p.file("inbox", id), &row))
	for _, change := range []func(*Entry){
		func(e *Entry) { e.PeerFingerprint = hash(nil) },
		func(e *Entry) { e.State = "pending" },
		func(e *Entry) { e.Historical = true },
		func(e *Entry) { e.Foreground = true },
		func(e *Entry) { e.Handoff = &laterHeader{} },
		func(e *Entry) { e.Message.Text = taskFileCaption + randomID() + "\nFile request " + randomID() },
		func(e *Entry) { e.Message.Text = groupPrefix + "unavailable" },
		func(e *Entry) {
			e.Message.Files = []Attachment{{Name: row.Message.Files[0].Name, Bytes: []byte("other file")}}
		},
	} {
		bad := row
		change(&bad)
		storePageEntry(t, p, "inbox", bad)
		reject("files", ref)
	}
	// Also refuse a damaged receipt whose recorded digest is unchanged.
	bad := row
	bad.Message.Text += "changed"
	must(t, writeJSON(p.file("inbox", id), bad))
	reject("files", ref)
	must(t, writeJSON(p.file("inbox", id), row))
	must(t, p.markReviewMail(id, hash([]byte("review"))))
	reject("files", ref)
	must(t, os.Remove(filepath.Join(p.owner, reviewMailDir, id)))
	must(t, os.Remove(filepath.Join(p.path, alertRequestFile)))
	reject("files", ref)
}

func TestAlertFilesOnlyNamedOrdinaryMail(t *testing.T) {
	useHome(t)
	p, a := newOwned(t, "reader"), newOwned(t, "alpha")
	chat := bindTaskChat(t, p, testChatID)
	chat.state.Started = 1
	id := storedAlert(t, p, a, true)
	for _, mode := range []string{"stream", "next"} {
		data, err := p.preparePreview(alertOptions{Mode: mode, Preview: "text", Names: "on"}, []string{id}, "")
		must(t, err)
		if data == "" || strings.Contains(data, "file_ref") {
			t.Fatal("unexpected stream contract", mode)
		}
	}
	chat.state.Names = "off"
	page, raw := readCheckPreview(t, chat, id)
	if len(page.Messages) != 1 || strings.Contains(raw, "file_ref") || page.Messages[0].From != "" {
		t.Fatal("hidden names exposed file reference")
	}
	chat.state.Names = "on"
	var row Entry
	must(t, readJSON(p.file("inbox", id), &row))
	for _, change := range []func(*Entry){
		func(e *Entry) { e.Historical = true },
		func(e *Entry) { e.Foreground = true },
		func(e *Entry) { e.Handoff = &laterHeader{} },
		func(e *Entry) { e.ReceivedAt = 0 },
		func(e *Entry) { e.Message.Text = taskFileCaption + randomID() + "\nFile request " + randomID() },
	} {
		bad := row
		change(&bad)
		storePageEntry(t, p, "inbox", bad)
		_, raw = readCheckPreview(t, chat, id)
		if strings.Contains(raw, "file_ref") {
			t.Fatal("special mail acquired an ordinary file reference")
		}
	}
	room := newGroupTest(t, a, "Room", p.self.Name)
	copyTaskEvent(t, a, p, room)
	must(t, os.WriteFile(filepath.Join(a.path, "share", "report.txt"), []byte("report"), 0600))
	post := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Files: []string{"report.txt"}})
	copyTaskEvent(t, a, p, post)
	page, raw = readCheckPreview(t, chat, offeredCopy(t, a, post, p).Message.ID)
	if len(page.Messages) != 1 || page.Messages[0].Group == nil || !slices.Equal(page.Messages[0].Filenames, []string{"report.txt"}) || strings.Contains(raw, "file_ref") {
		t.Fatal("group attachment exposed as a private file")
	}
}
