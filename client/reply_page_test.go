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
	"strings"
	"testing"
)

func TestRepliesPageCLIAndMCP(t *testing.T) {
	a, b := friends(t)
	pin := hash(b.card().Key)
	sent := func() string {
		return storePageEntry(t, a, "sent", Entry{State: "delivered", PeerFingerprint: pin,
			Message: Message{ID: randomID(), From: "lin", To: "wang", Text: "Same question"}})
	}
	parent, second, empty := sent(), sent(), sent()
	id := func(i int) string { return fmt.Sprintf("%032x", i) }
	save := func(i int, when int64, ref string) {
		t.Helper()
		msg := Message{ID: id(i), From: "wang", To: "lin", Text: "Answer", Created: int64(1000 - i), ReplyTo: ref}
		if ref != parent {
			msg.Text = "Unrelated [review:" + parent + "]"
		}
		if i == 99 {
			msg.Files = []Attachment{{Name: "plan.txt", Bytes: bytes.Repeat([]byte("x"), 8192)}}
		}
		storePageEntry(t, a, "inbox", Entry{State: "received", PeerFingerprint: pin, ReceivedAt: when, Message: msg})
	}
	// Receipt time ties across a page boundary. Sender time is reversed.
	for i := 1; i <= 40; i++ {
		save(i, 100, parent)
	}
	save(99, 90, parent)
	save(100, 110, second)
	save(101, 111, "")
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	read := func(ref, before string) History {
		t.Helper()
		args := []string{"history", "@wang", "--replies-to", ref}
		query := map[string]any{"peer": "wang", "replies_to": ref}
		if before != "" {
			args = append(args, before)
			query["before"] = before
		}
		var out bytes.Buffer
		must(t, a.liveProfileCommand(t.Context(), args, nil, &out))
		var cli, remote History
		must(t, json.Unmarshal(out.Bytes(), &cli))
		must(t, invoke(t.Context(), client, "history", query, &remote))
		if !reflect.DeepEqual(cli, remote) || cli.Messages == nil || !strings.Contains(cli.Source, "review_answer_id") || strings.Contains(out.String(), "Unrelated") || strings.Contains(out.String(), "Same question") || strings.Contains(out.String(), "\"bytes\"") {
			t.Fatal("CLI/MCP mismatch or unrelated content", cli, remote)
		}
		for _, v := range cli.Messages {
			if v.From != "wang" || v.To != "lin" || v.Direction != "incoming" || v.State != "received" || v.ReplyTo != ref || v.Text != "Answer" || v.Notice != Notice || v.ReviewAnswerID != "" {
				t.Fatal("mismatched reply", v)
			}
		}
		return cli
	}
	if h := read(empty, ""); len(h.Messages) != 0 || h.NextBefore != "" {
		t.Fatal("invented a link", h)
	}
	page := func(before string, start int, next string) {
		t.Helper()
		h := read(parent, before)
		if len(h.Messages) != 20 || h.NextBefore != next {
			t.Fatal("wrong page", h)
		}
		for j, v := range h.Messages {
			if v.ID != id(start+j) || v.Created != 100 {
				t.Fatal("wrong order or time", v)
			}
		}
	}
	page("", 21, id(21))
	save(41, 120, parent)
	page(id(21), 1, id(1))
	last := read(parent, id(1))
	if len(last.Messages) != 1 || last.NextBefore != "" || last.Messages[0].ID != id(99) || len(last.Messages[0].Files) != 1 || last.Messages[0].Files[0].Size != 8192 {
		t.Fatal("lost original file metadata", last)
	}
	// A plausible header cannot establish a valid cursor or another page.
	path := a.file("inbox", id(99))
	var damaged Entry
	must(t, readJSON(path, &damaged))
	damaged.Message.Files[0].Bytes[4096] ^= 1
	must(t, writeJSON(path, damaged))
	page(id(21), 1, "")
	for _, bad := range []string{id(99), id(100), id(101), parent, randomID()} {
		if _, err := a.repliesPage(t.Context(), "wang", parent, bad); !errors.Is(err, errRepliesCursor) {
			t.Fatal("accepted unrelated cursor", bad, err)
		}
	}
}

func TestRepliesPageInvalidFilters(t *testing.T) {
	a, b := friends(t)
	parent := storePageEntry(t, a, "sent", Entry{State: "delivered", PeerFingerprint: hash(b.card().Key), Message: Message{ID: randomID(), From: "lin", To: "wang", Text: "Question"}})
	other := storePageEntry(t, a, "inbox", Entry{State: "received", PeerFingerprint: hash(b.card().Key), Message: Message{ID: randomID(), From: "wang", To: "lin", Text: "Unrelated"}})
	for _, args := range [][]string{
		{"history", "--replies-to", parent}, {"inbox", "wang", "--replies-to", parent}, {"history", "wang", "--replies-to"},
		{"history", "wang", "--replies-to", ""}, {"history", "wang", "--replies-to", "../invalid"}, {"history", "wang", "--replies-to", other},
		{"history", "wang", "--replies-to", parent, ""}, {"history", "wang", "--replies-to", parent, other},
		{"history", "wang", "--replies-to", parent, "--sent"}, {"history", "wang", "--received", parent, other},
		{"history", "wang", "--replies-to", parent, other, other},
		{"inbox", "wang", "--reply-files", parent}, {"history", "wang", "--reply-files"},
		{"history", "wang", "--reply-files", ""}, {"history", "wang", "--reply-files", other},
		{"history", "wang", "--reply-files", parent, ""}, {"history", "wang", "--reply-files", parent, other, other},
	} {
		var out bytes.Buffer
		if err := a.liveProfileCommand(t.Context(), args, nil, &out); err == nil || out.Len() != 0 {
			t.Error("accepted invalid CLI query", args)
		}
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	reject := func(name string, args map[string]any) {
		t.Helper()
		var out History
		if err := invoke(t.Context(), client, name, args, &out); err == nil || !reflect.DeepEqual(out, History{}) {
			t.Error("accepted invalid MCP query", name, args)
		}
	}
	reject("inbox", map[string]any{"peer": "wang", "replies_to": parent})
	reject("inbox", map[string]any{"peer": "wang", "replies_to": parent, "received_files": true})
	reject("history", map[string]any{"peer": "wang", "replies_to": parent, "received_files": true, "received": true})
	reject("history", map[string]any{"peer": "wang", "replies_to": "", "received_files": true})
	reject("history", map[string]any{"replies_to": parent})
	reject("history", map[string]any{"peer": "wang", "repliesTo": parent})
	for _, raw := range []string{
		fmt.Sprintf(`{"peer":"other","peer":"wang","replies_to":"%s"}`, parent),
		fmt.Sprintf(`{"peer":"wang","replies_to":"%s","replies_to":"%s"}`, randomID(), parent),
		fmt.Sprintf(`{"peer":"wang","replies_to":null,"replies_to":"%s"}`, parent),
		fmt.Sprintf(`{"peer":"wang","replies_to":"%s","received_files":true,"received_files":true}`, parent),
	} {
		if invoke(t.Context(), client, "history", json.RawMessage(raw), new(History)) == nil {
			t.Fatal("accepted duplicate query fields")
		}
	}
	for _, bad := range []any{nil, "", true, 1, "../bad", other, randomID()} {
		reject("history", map[string]any{"peer": "wang", "replies_to": bad})
		reject("history", map[string]any{"peer": "wang", "replies_to": parent, "before": bad})
	}
	for field, v := range map[string]any{"sent": true, "received": true, "sent_id": parent, "received_id": other, "received_files": false, "sent_files": true,
		"reply_to": parent, "after": other, "limit": 0, "wait_seconds": 0, "mine": false, "wake": false} {
		reject("history", map[string]any{"peer": "wang", "replies_to": parent, field: v})
	}
}

func TestRepliesPageScope(t *testing.T) {
	a, b := friends(t)
	pin := hash(b.card().Key)
	q := Entry{State: "delivered", PeerFingerprint: pin, Message: Message{ID: randomID(), From: "lin", To: "wang", Text: "Only this question"}}
	parent := storePageEntry(t, a, "sent", q)
	reply := Entry{State: "received", PeerFingerprint: pin, Message: Message{ID: randomID(), From: "wang", To: "lin", Text: "Answer", ReplyTo: parent}}
	want := storePageEntry(t, a, "inbox", reply)
	reject := func(id string) {
		t.Helper()
		h, err := a.repliesPage(t.Context(), "wang", id, "")
		if err == nil || !reflect.DeepEqual(h, History{}) || strings.Contains(err.Error(), a.path) {
			t.Fatal("invalid target disclosed mail or local path", h, err)
		}
	}
	reject(randomID())
	reject(want)
	group := newGroupTest(t, a, "Team", "wang")
	reject(group.Deliveries[0].ID)
	task := privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: "Separate job"})
	reject(task.Deliveries[0].ID)
	for _, change := range []func(*Entry){
		func(e *Entry) { e.Message.To = "other" },
		func(e *Entry) { e.Message.From = "other" },
		func(e *Entry) { e.PeerFingerprint = hash([]byte("old key")) },
		func(e *Entry) { e.Historical = true },
		func(e *Entry) { e.Message.Text = groupPrefix + "hidden" },
		func(e *Entry) { e.State = "" },
	} {
		item := q
		item.Message.ID = randomID()
		change(&item)
		reject(storePageEntry(t, a, "sent", item))
		item = reply
		item.Message.ID = randomID()
		change(&item)
		storePageEntry(t, a, "inbox", item)
	}
	// Valid file-check metadata cannot make an ordinary question a file check.
	mixed := reply
	mixed.Message.ID = randomID()
	mixed.Route = "local"
	mixed.Message.Check = &checkBinding{Pair: hash([]byte("pair")), Version: hash([]byte("version")), Verdict: "pass"}
	storePageEntry(t, a, "inbox", mixed)
	all, err := a.repliesPage(t.Context(), "wang", parent, "")
	must(t, err)
	if len(all.Messages) != 1 || all.Messages[0].ID != want {
		t.Fatal("leaked another conversation", all)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = a.repliesPage(ctx, "wang", parent, ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	must(t, writeJSON(a.file("sent", parent), q)) // no digest
	reject(parent)
	storePageEntry(t, a, "sent", q)
	folder := filepath.Join(a.path, "sent")
	must(t, os.Rename(folder, folder+".away"))
	reject(parent)
	if os.Symlink(folder+".away", folder) == nil {
		reject(parent)
		must(t, os.Remove(folder))
	}
	must(t, os.Rename(folder+".away", folder))
	must(t, a.policy("wang", Blocked))
	reject(parent)
	replacement, err := initProfile(t.TempDir(), "wang")
	must(t, err)
	must(t, writeJSON(a.file("contacts", "wang"), Contact{replacement.card(), Free}))
	reject(parent)
}

func TestRepliesPageNamedChat(t *testing.T) {
	host := identityChat(t)
	a, b, c := newOwned(t, "builder"), newOwned(t, "review"), newOwned(t, "second")
	for _, p := range []*Profile{b, c} {
		ownName(t, p, "同名")
	}
	q := storePageEntry(t, a, "sent", Entry{State: "delivered", PeerFingerprint: hash(b.card().Key),
		Message: Message{ID: randomID(), From: a.self.Name, To: b.self.Name, Text: "What could break?"}})
	save := func(p *Profile) string {
		t.Helper()
		return storePageEntry(t, a, "inbox", Entry{State: "received", PeerFingerprint: hash(p.card().Key),
			Message: Message{ID: randomID(), From: p.self.Name, To: a.self.Name, Text: "A cache", ReplyTo: q}})
	}
	want, wrong := save(b), save(c)
	ctx := t.Context()
	mcp, err := probeClient(ctx, a)
	must(t, err)
	defer mcp.Close()
	query := map[string]any{"peer": "@review", "replies_to": q}
	if _, err := a.repliesPage(ctx, "review", q, ""); !errors.Is(err, errFollowIdentity) || invoke(ctx, mcp, "history", query, new(History)) == nil {
		t.Fatal("unbound chat read a profile", err)
	}
	must(t, host.saveIdentity(a))
	if _, err := b.repliesPage(ctx, "builder", q, ""); !errors.Is(err, errChatConflict) {
		t.Fatal("used a different agent in this chat", err)
	}
	for _, bad := range []map[string]any{
		{"peer": "同名", "replies_to": q}, {"peer": "@second", "replies_to": q}, {"peer": "@review", "replies_to": q, "before": wrong},
	} {
		if invoke(ctx, mcp, "history", bad, new(History)) == nil {
			t.Fatal("mixed contacts with the same display name", bad)
		}
	}
	var h History
	must(t, invoke(ctx, mcp, "history", query, &h))
	if len(h.Messages) != 1 || h.Messages[0].ID != want || h.Messages[0].DisplayName != "同名" {
		t.Fatal("lost peer or exposed wrong key", h)
	}
}

func TestRepliesPageCheckScope(t *testing.T) {
	f := localChecks(t)
	version := hash([]byte("approved version"))
	q := f.ask(t, "Does it retry?", version)
	sent, err := f.b.writeCheck(t.Context(), f.code, "reply", q.Message.ID, checkInput{Text: "Only once.", SHA256: version, Verdict: "pass"})
	must(t, err)
	deliver(t, f.y)
	// A plain comment and a different revision must not become a check result.
	var stored Entry
	must(t, readJSON(f.a.file("inbox", sent.Message.ID), &stored))
	for _, change := range []func(*Entry){
		func(e *Entry) { e.Message.Check.Version = hash([]byte("other version")) },
		func(e *Entry) { e.Message.Check.Pair = hash([]byte("other pair")) },
		func(e *Entry) { e.Route = "direct" },
	} {
		e := stored
		c := *stored.Message.Check
		e.Message.Check = &c
		e.Message.ID = randomID()
		change(&e)
		bad := storePageEntry(t, f.a, "inbox", e)
		if _, err := f.a.repliesPage(t.Context(), f.b.self.Name, q.Message.ID, bad); !errors.Is(err, errRepliesCursor) {
			t.Fatal(err)
		}
	}
	comment := stored
	comment.Message.ID = randomID()
	comment.Message.Check = nil
	comment.Message.Text = "Could we try a reconnect too?"
	comment.ReceivedAt++
	commentID := storePageEntry(t, f.a, "inbox", comment)
	h, err := f.a.repliesPage(t.Context(), f.b.self.Name, q.Message.ID, "")
	must(t, err)
	if len(h.Messages) != 2 || h.Messages[0].ID != sent.Message.ID || !h.Messages[0].LocalCheck || h.Messages[0].Verdict != "pass" {
		t.Fatal("failed to isolate check evidence", h)
	}
	if v := h.Messages[1]; v.ID != commentID || v.LocalCheck || v.Verdict != "" || v.Text != comment.Message.Text {
		t.Fatal("lost a comment or presented it as a check", v)
	}
}

func TestRepliesPageParentDelivery(t *testing.T) {
	a, b := friends(t)
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	must(t, os.WriteFile(filepath.Join(a.path, "share", "private.txt"), []byte("private bytes"), 0600))
	q, err := a.queue("wang", "private question", []string{"private.txt"})
	must(t, err)
	id := q.Message.ID
	check := func(state, action, answer string) {
		t.Helper()
		before := taskHistoryDisk(t, a)
		var body bytes.Buffer
		must(t, a.liveProfileCommand(t.Context(), []string{"history", "@wang", "--replies-to", id}, nil, &body))
		var cli, remote History
		must(t, json.Unmarshal(body.Bytes(), &cli))
		must(t, invoke(t.Context(), client, "history", map[string]any{"peer": "wang", "replies_to": id}, &remote))
		if !reflect.DeepEqual(cli, remote) || !reflect.DeepEqual(before, taskHistoryDisk(t, a)) || strings.Contains(body.String(), "private") || strings.Contains(body.String(), a.path) {
			t.Fatal("different responses, writes or unrelated parent data")
		}
		p := cli.ParentDelivery
		if p == nil || p.ID != id || p.To != "wang" || p.State != state {
			t.Fatalf("wrong parent receipt, want %s, got %+v", state, p)
		}
		if action == "" && p.PendingDelivery != nil || action != "" && (p.PendingDelivery == nil || p.PendingDelivery.NextAction != action) {
			t.Fatal("incorrect delivery guidance", p.PendingDelivery)
		}
		if answer == "" && len(cli.Messages) != 0 || answer != "" && (len(cli.Messages) != 1 || cli.Messages[0].ID != answer || cli.Messages[0].ReplyTo != id) {
			t.Fatal("receipt changed the linked replies")
		}
	}
	check("queued", "start_sender", "")
	lock, err := a.endpointLock()
	must(t, err)
	check("queued", "keep_both_online", "")
	must(t, lock.Close())
	lost, back := pipe(t, a, b, true)
	lost.replies, back.replies = true, true
	deliver(t, lost)
	check("awaiting_receipt", "start_sender", "")
	// The reply can arrive before the original ACK is recovered.
	reply, err := b.queueDirect(t.Context(), "lin", "", "Use one order ID.", nil, id)
	must(t, err)
	x, y := replyPipe(t, a, b)
	deliver(t, y)
	check("awaiting_receipt", "start_sender", reply.Message.ID)
	// A damaged status record cannot suppress an independently verified answer.
	badStatus := a.file("decisions", id)
	must(t, os.Mkdir(badStatus, 0700))
	page, err := a.repliesPage(t.Context(), "wang", id, "")
	must(t, err)
	if page.ParentDelivery != nil || len(page.Messages) != 1 || page.Messages[0].ID != reply.Message.ID || !strings.Contains(page.Source, "Do not resend") {
		t.Fatal("invented a receipt or hid the answer")
	}
	must(t, os.Remove(badStatus))
	deliver(t, x)
	check("delivered", "", reply.Message.ID)
	h, err := a.receivedPage("wang", "", false)
	must(t, err)
	if h.ParentDelivery != nil {
		t.Fatal("unfiltered mail gained an unrelated delivery")
	}
	stopped, err := a.queue("wang", "private unsent question", nil)
	must(t, err)
	id = stopped.Message.ID
	must(t, os.Remove(a.file("outbox", id)))
	check("interrupted", "", "")
	must(t, a.policy("wang", Send))
	held, err := a.queue("wang", "private second question", nil)
	must(t, err)
	id = held.Message.ID
	check("awaiting_owner", "", "")
	must(t, a.decide(id, "deny"))
	check("cancelled", "", "")
}
