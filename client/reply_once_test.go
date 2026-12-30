package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func previewQuestion(t *testing.T) (checkFixture, *taskTestChat, string, SendInput) {
	t.Helper()
	f := localChecks(t)
	chat := bindCheckChat(t, f.b, testChatID)
	chat.state.Started, chat.state.Version = time.Now().UnixMilli(), version
	q, err := f.a.queue(f.b.self.Name, "How can we test two saves at once?", nil)
	must(t, err)
	deliver(t, f.x)
	page, text := readCheckPreview(t, chat, q.Message.ID)
	if len(page.Messages) != 1 || !page.Messages[0].CanReplyOnce ||
		page.Messages[0].ReplyPolicy != Free || !strings.Contains(page.Source, "reply_once=true") ||
		strings.Contains(text, q.Message.ID) {
		t.Fatal("missing or unbound question", page)
	}
	item := page.Messages[0]
	return f, chat, q.Message.ID, SendInput{To: "@" + item.From, Text: "Hold both writers at the same barrier.", ReplyTo: messageRef(item.ReplyRef), ReplyOnce: true}
}

func tryOnce(ctx context.Context, p *Profile, in SendInput) (Entry, error) {
	data, err := json.Marshal(in)
	if err != nil {
		return Entry{}, err
	}
	return p.queueSend(ctx, in, data, false)
}

func TestReplyPreviewRequiresCurrentConnector(t *testing.T) {
	f, chat, id, req := previewQuestion(t)
	room := newGroupTest(t, f.a, "Review", f.b.self.Name)
	copyTaskEvent(t, f.a, f.b, room)
	post := offerChange(t, f.a, GroupInput{Action: "send", Group: room.ID, Text: "Ready?"})
	copyTaskEvent(t, f.a, f.b, post)
	groupID := offeredCopy(t, f.a, post, f.b).Message.ID
	// A listener can be upgraded independently of a still-running receiver.
	// Keep the preview and the private link, but do not offer a blocked send.
	must(t, writeJSON(filepath.Join(f.b.path, connectorFile), "old"))
	page, _ := readCheckPreview(t, chat, id, groupID)
	if _, err := tryOnce(t.Context(), f.b, req); err != errOnceUnavailable {
		t.Fatal("old receiver accepted automatic reply", err)
	}
	groupReply := GroupInput{Action: "send", Group: room.ID, ReplyTo: post.PostID, Text: "Ready."}
	if _, err := f.b.groupAction(t.Context(), groupReply); err == nil || !strings.Contains(err.Error(), "receiver") {
		t.Fatal("group send did not reject the old receiver", err)
	}
	if len(page.Messages) != 2 || page.Messages[0].ReplyRef != string(req.ReplyTo) ||
		page.Messages[0].CanReplyOnce || page.Messages[0].ReplyPolicy != "" || page.Messages[1].Group == nil ||
		page.Messages[1].ReplyPolicy != "" || !strings.Contains(page.Source, "receiver") {
		t.Fatal("preview advertised an unavailable reply path", page.Messages)
	}
	must(t, writeJSON(filepath.Join(f.b.path, connectorFile), connectorMarker))
	page, _ = readCheckPreview(t, chat, id, groupID)
	if len(page.Messages) != 2 || !page.Messages[0].CanReplyOnce || page.Messages[1].ReplyPolicy != Free ||
		strings.Contains(page.Source, "receiver") {
		t.Fatal("current receiver lost reply options", page.Messages)
	}
	// Enabling names while a message is in flight must not add automatic
	// reply authority to that message, in private or in a group.
	chat.state.Started = time.Now().Add(time.Second).UnixMilli()
	page, _ = readCheckPreview(t, chat, id, groupID)
	if len(page.Messages) != 2 || page.Messages[0].CanReplyOnce || page.Messages[1].Group == nil || page.Messages[1].ReplyPolicy != "" {
		t.Fatal("an arrival before the active scope could trigger an answer")
	}
}

func TestReplyOnceConcurrentRestartAndManual(t *testing.T) {
	f, c, id, req := previewQuestion(t)
	const n = 16
	type result struct {
		row Entry
		err error
	}
	results := make(chan result, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		profile, err := namedProfile(f.b.self.Name)
		must(t, err)
		wg.Go(func() {
			<-start
			r := req
			r.Text = fmt.Sprintf("Race %d", i)
			e, err := tryOnce(t.Context(), profile, r)
			results <- result{e, err}
		})
	}
	close(start)
	wg.Wait()
	close(results)
	ok := 0
	for r := range results {
		if r.err == nil {
			ok++
			if r.row.Message.ReplyTo != id || r.row.State != "queued" {
				t.Fatal("wrong parent or state", r.row)
			}
		} else if r.err != errOnceAnswered {
			t.Fatal("unexpected duplicate result", r.err)
		}
	}
	if ok != 1 || len(names(filepath.Join(f.b.path, "outbox"))) != 1 || len(names(filepath.Join(f.b.path, "sent"))) != 1 {
		t.Fatal("duplicate send", ok)
	}
	deliver(t, f.y)
	again, err := namedProfile(c.self.Name)
	must(t, err)
	if _, err = tryOnce(t.Context(), again, req); err != errOnceAnswered {
		t.Fatal("lost duplicate guard", err)
	}
	// Answering or following up on purpose remains possible.
	e, err := again.queueDirect(t.Context(), f.a.self.Name, "", "One more case", nil, string(req.ReplyTo))
	must(t, err)
	if e.Message.ReplyTo != id {
		t.Fatal("manual follow-up unlinked")
	}
	deliver(t, f.y)
	if len(names(filepath.Join(f.a.path, "inbox"))) != 2 {
		t.Fatal("lost a deliberate reply")
	}
}

func TestReplyOnceRefusesStaleOrWrongContext(t *testing.T) {
	f, c, id, req := previewQuestion(t)
	reject := func(why string) {
		t.Helper()
		if _, err := tryOnce(t.Context(), f.b, req); err != errOnceUnavailable {
			t.Fatal(why, err)
		}
	}
	start := c.state
	c.state.Started = time.Now().Add(time.Minute).UnixMilli()
	c.save(t)
	reject("old arrival")
	for _, change := range []func(*alertState){
		func(s *alertState) { s.Preview = "off" },
		func(s *alertState) { s.Names = "off" },
		func(s *alertState) { s.Session = randomID() },
		func(s *alertState) { s.Version = "old" },
		func(s *alertState) { s.From = "someone" },
		func(s *alertState) { s.ID = randomID() },
		func(s *alertState) { s.Recent = nil },
	} {
		c.state = start
		change(&c.state)
		c.save(t)
		reject("changed alert")
	}
	c.state = start
	c.save(t)
	t.Setenv("CODEX_THREAD_ID", randomID())
	reject("wrong chat")
	c.enter(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "12345678-aabb-1111-2233-0123456789ab")
	reject("mixed hosts")
	c.enter(t)
	for _, policy := range []string{Send, Both, Blocked} {
		must(t, f.b.policy(f.a.self.Name, policy))
		reject(policy)
	}
	must(t, f.b.policy(f.a.self.Name, Free))
	var row Entry
	must(t, readJSON(f.b.file("inbox", id), &row))
	for _, change := range []func(*Entry){
		func(e *Entry) { e.Message.ReplyTo = randomID() },
		func(e *Entry) { e.Replies = false },
		func(e *Entry) { e.Historical = true },
		func(e *Entry) { e.Message.NamedReview = true },
		func(e *Entry) { e.Message.Files = []Attachment{{Name: "extra.txt", Bytes: []byte("contents")}} },
		func(e *Entry) { e.PeerFingerprint = hash([]byte("another identity")) },
		func(e *Entry) { e.Message.Text = groupPrefix + "task" },
	} {
		bad := row
		change(&bad)
		storePageEntry(t, f.b, "inbox", bad)
		reject("non-ordinary mail")
		page, _ := readCheckPreview(t, c, id)
		for _, item := range page.Messages {
			if item.CanReplyOnce {
				t.Fatal("suggested an automatic reply", item)
			}
		}
	}
	storePageEntry(t, f.b, "inbox", row)
	if len(names(filepath.Join(c.path, "sent"))) != 0 {
		t.Fatal("unexpected write")
	}
	_, err := tryOnce(t.Context(), f.b, req)
	must(t, err)
}

func TestReplyOnceManualRecordAndDamagedHistory(t *testing.T) {
	f, _, id, req := previewQuestion(t)
	broken := f.b.file("sent", randomID())
	must(t, os.WriteFile(broken, []byte("{"), 0600))
	if _, err := tryOnce(t.Context(), f.b, req); err != errOnceHistory {
		t.Fatal("unreadable history treated as empty", err)
	}
	must(t, os.Remove(broken))
	must(t, f.b.policy(f.a.self.Name, Send))
	manual, err := f.b.queueDirect(t.Context(), f.a.self.Name, "", "An answer to check", nil, id)
	must(t, err)
	must(t, f.b.policy(f.a.self.Name, Free))
	for i := 0; i < 25; i++ {
		_, err = f.b.queue(f.a.self.Name, "unrelated", nil)
		must(t, err)
	}
	if _, err := tryOnce(t.Context(), f.b, req); err != errOnceAnswered {
		t.Fatal("ignored pending answer", err)
	}
	must(t, f.b.decide(manual.Message.ID, "deny"))
	if _, err := tryOnce(t.Context(), f.b, req); err != errOnceAnswered {
		t.Fatal("ignored declined answer", err)
	}
}

func TestReplyOnceStrictCLIAndMCP(t *testing.T) {
	f, _, id, req := previewQuestion(t)
	body := "{\"reply_to\":\"" + string(req.ReplyTo) + "\",\"text\":\"test\""
	for _, tail := range []string{
		"\"reply_once\":false", "\"reply_once\":null", "\"reply_once\":1", "\"reply_once\":\"true\"",
		"\"REPLY_ONCE\":true", "\"reply_once\":true,\"reply_once\":true", "\"reply_once\":true,\"files\":[]",
		"\"reply_once\":true,\"files\":null", "\"reply_once\":true,\"text\":\"x\"",
		"\"reply_once\":true,\"reply_to\":\"" + id + "\"",
	} {
		var out bytes.Buffer
		if err := f.b.liveProfileCommand(t.Context(), []string{"send", req.To}, strings.NewReader(body+","+tail+"}"), &out); err == nil {
			t.Fatal("accepted", tail)
		}
	}
	for _, change := range []func(*SendInput){
		func(x *SendInput) { x.To = strings.TrimPrefix(req.To, "@") },
		func(x *SendInput) { x.To = "@other" },
		func(x *SendInput) { x.ReplyTo = messageRef(id) },
		func(x *SendInput) { x.Files = []string{"note.txt"} },
		func(x *SendInput) { x.Text = " " },
		func(x *SendInput) { x.ReplyTo = "" },
	} {
		v := req
		change(&v)
		if _, err := tryOnce(t.Context(), f.b, v); err != errOnceUnavailable {
			t.Fatal("permissive input", v, err)
		}
	}
	right, err := probeClient(t.Context(), f.b)
	must(t, err)
	defer right.Close()
	var out SendOutput
	must(t, invoke(t.Context(), right, "send", req, &out))
	if out.ReplyTo != id || out.To != f.a.self.Name || out.ID == "" {
		t.Fatal("MCP lost answer", out)
	}
	if err := f.b.liveProfileCommand(t.Context(), []string{"send", req.To}, strings.NewReader(body+",\"reply_once\":true}"), &bytes.Buffer{}); err != errOnceAnswered {
		t.Fatal("CLI missed MCP answer", err)
	}
	if len(names(filepath.Join(f.b.path, "sent"))) != 1 {
		t.Fatal("extra answer")
	}
}

func TestReplyOnceAcrossBusyUnreadPages(t *testing.T) {
	f, c, first, _ := previewQuestion(t)
	s := c.state
	s.Arrivals = 1
	s.Recent = []string{first}
	ids := make([]string, 2*alertBacklog+4)
	for i := range ids {
		ids[i] = fmt.Sprintf("%032x", i+1)
	}
	must(t, f.b.queuePreviews(&s, ids))
	path := filepath.Join(f.b.path, ".alerts-seen.json")
	cursor := func(n int64) { t.Helper(); must(t, writeJSON(path, previewCursor{Run: s.ID, Through: n})) }
	check := func(id string, read bool) {
		t.Helper()
		if f.b.readInRun(s, id) != read {
			t.Fatal(id, "expected read", read)
		}
	}
	cursor(1)
	check(first, true)
	check(ids[0], false)
	check(ids[alertBacklog-1], false)
	check(ids[2*alertBacklog+1], false)
	check("not-in-first-page", false)
	cursor(alertBacklog + 1)
	must(t, os.Remove(f.b.previewFile(s.ID, 0)))
	check(first, true)
	check(ids[alertBacklog-1], true)
	check(ids[alertBacklog], false)
	check(ids[2*alertBacklog], false)
	cursor(s.Arrivals)
	must(t, os.Remove(f.b.previewFile(s.ID, alertBacklog)))
	check(first, true)
	check(ids[alertBacklog], true)
	check(ids[2*alertBacklog], true)
}
