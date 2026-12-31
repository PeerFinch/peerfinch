package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func questionIDClient(t *testing.T, p *Profile) *mcp.ClientSession {
	t.Helper()
	c, err := probeClient(t.Context(), p)
	must(t, err)
	t.Cleanup(func() { c.Close() })
	return c
}

// Use the named CLI and a long-lived MCP session. Both must consult the
// current identity, grants and outgoing records on each lookup.
func questionIDRead(t *testing.T, p *Profile, c *mcp.ClientSession, peer, id, state string) History {
	t.Helper()
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), []string{"as", p.self.Name, "history", peer, "--question-id", id}, nil, &out))
	var cli, tool History
	must(t, json.Unmarshal(out.Bytes(), &cli))
	must(t, invoke(t.Context(), c, "history", map[string]string{"peer": peer, "question_id": id}, &tool))
	if !reflect.DeepEqual(cli, tool) || cli.Question == nil || cli.Question.State != state || cli.Messages == nil || cli.Pickup != nil {
		t.Fatalf("expected the same %s question through CLI and MCP, got %v / %v", state, cli, tool)
	}
	if state == "open" {
		if cli.Question.AnswerRef == "" || cli.Question.AnswerRef == id || len(cli.Messages) != 1 ||
			cli.Messages[0].ID != id || "@"+cli.Messages[0].From != peer || cli.Messages[0].To != p.self.Name {
			t.Fatal("wrong recipient, question or answer reference", cli)
		}
	} else if cli.Question.AnswerRef != "" || len(cli.Messages) != 0 || bytes.Contains(out.Bytes(), []byte(`"answer_ref"`)) {
		t.Fatal("closed question exposed text or offered another answer", cli)
	}
	return cli
}

func questionIDRejectTool(t *testing.T, c *mcp.ClientSession, tool string, args any) {
	t.Helper()
	result, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "peerfinch_" + tool, Arguments: args})
	if err == nil && (result == nil || !result.IsError) || result != nil && result.StructuredContent != nil {
		t.Fatalf("%s accepted invalid request or returned data for %v", tool, args)
	}
}

func questionIDReject(t *testing.T, p *Profile, c *mcp.ClientSession, peer, id string) {
	t.Helper()
	var out bytes.Buffer
	if err := selectAgent(t.Context(), []string{"as", p.self.Name, "history", peer, "--question-id", id}, nil, &out); err == nil || out.Len() > 0 {
		t.Fatal("invalid CLI question returned data", peer, id)
	}
	questionIDRejectTool(t, c, "history", map[string]string{"peer": peer, "question_id": id})
}

func TestQuestionIDWithoutWaitOrAlerts(t *testing.T) {
	f := localChecks(t)
	peer := "@" + f.a.self.Name
	q, err := f.a.queue(f.b.self.Name, "Which save is safe to retry?", nil)
	must(t, err)
	deliver(t, f.x)
	id := q.Message.ID
	_, err = f.a.queue(f.b.self.Name, "Unrelated newer message", nil)
	must(t, err)
	deliver(t, f.x)
	c := questionIDClient(t, f.b)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	questionIDReject(t, f.b, c, peer, id)
	must(t, selectAgent(t.Context(), []string{"as", f.b.self.Name, "remember"}, nil, io.Discard))
	var ordinary History
	must(t, invoke(t.Context(), c, "history", map[string]string{"peer": peer, "received_id": id}, &ordinary))
	if ordinary.Question != nil || len(ordinary.Messages) != 1 || ordinary.Messages[0].Text != q.Message.Text {
		t.Fatal("plain received_id should only read the message")
	}
	h := questionIDRead(t, f.b, c, peer, id, "open")
	if h.Messages[0].Text != q.Message.Text || h.Messages[0].ReplyRef != "" || len(names(filepath.Join(f.b.path, "sent"))) != 0 {
		t.Fatal("read the wrong text, created a preview reference or sent a reply")
	}
	reply := map[string]string{"to": peer, "text": "Retry the idempotent save.", "reply_to": h.Question.AnswerRef}
	var sent SendOutput
	must(t, invoke(t.Context(), c, "send", reply, &sent))
	if sent.ReplyTo != id || sent.To != q.Message.From || sent.State != "queued" {
		t.Fatal("answer reference did not link the original incoming message", sent)
	}
	questionIDRead(t, f.b, c, peer, id, "answered")
	deliver(t, f.y)
	questionIDRead(t, f.b, c, peer, id, "answered")
	questionIDRejectTool(t, c, "send", reply)
	if len(names(filepath.Join(f.b.path, "sent"))) != 1 {
		t.Fatal("duplicate answer")
	}
	// A deliberate ordinary reply by ID is still possible.
	reply["reply_to"], reply["text"] = id, "One more detail."
	var extra SendOutput
	must(t, invoke(t.Context(), c, "send", reply, &extra))
	if extra.ID == sent.ID || extra.ReplyTo != id {
		t.Fatal("ordinary reply changed", extra)
	}
}

func TestQuestionIDMatchesCodeBeforeAlertStart(t *testing.T) {
	f, q, offer := unansweredPickup(t)
	id, peer := q.Message.ID, "@"+offer.From
	chat := bindCheckChat(t, f.b, testChatID)
	chat.state.ID, chat.state.Version = randomID(), version
	chat.state.Started = time.Now().Add(time.Second).UnixMilli()
	chat.state.Recent, chat.state.Arrivals = []string{id}, 1
	chat.save(t)
	c := questionIDClient(t, f.b)
	var byCode History
	must(t, invoke(t.Context(), c, "history", map[string]string{"peer": peer, "question_code": offer.Code}, &byCode))
	byID := questionIDRead(t, f.b, c, peer, id, "open")
	if !reflect.DeepEqual(byID.Question, byCode.Question) || !reflect.DeepEqual(byID.Messages, byCode.Messages) {
		t.Fatal("ID selected a different question or answer reference")
	}
	if page := chat.read(t); len(page.Messages) != 1 || page.Messages[0].CanReplyOnce || page.Messages[0].Text != q.Message.Text {
		t.Fatal("lookup consumed the preview or granted automatic reply permission", page)
	}
	_, err := f.b.queue(offer.From, "This might be a separate answer.", nil)
	must(t, err)
	questionIDRead(t, f.b, c, peer, id, "check_outgoing")
	questionIDRejectTool(t, c, "send", map[string]string{"to": peer, "text": "again", "reply_to": byID.Question.AnswerRef})
}

func TestQuestionIDStrictSelectors(t *testing.T) {
	f, q, offer := unansweredPickup(t)
	id, peer := q.Message.ID, "@"+offer.From
	namePeer(t, f.b, offer.From, "编辑", "校对")
	c := questionIDClient(t, f.b)
	open := questionIDRead(t, f.b, c, peer, id, "open")
	for _, invalid := range []string{"", id[:31], id + "0", "A" + id[1:], "g" + id[1:], "../" + id, id + " ", randomID(), offer.Code, open.Question.AnswerRef} {
		questionIDReject(t, f.b, c, peer, invalid)
	}
	for _, other := range []string{"", offer.From, "编辑", "@" + offer.To, "@" + peer} {
		questionIDReject(t, f.b, c, other, id)
	}
	for _, args := range [][]string{
		{"inbox", peer, "--question-id", id}, {"history", peer, "--question-id"},
		{"history", "--question-id", id}, {"history", peer, "--question-id", id, id},
		{"history", peer, "--question-id", id, "--received"}, {"history", peer, "--question-id", id, "--question", offer.Code},
		{"history", peer, "--question", id},
	} {
		var out bytes.Buffer
		if err := selectAgent(t.Context(), append([]string{"as", f.b.self.Name}, args...), nil, &out); err == nil || out.Len() > 0 {
			t.Fatal("accepted invalid CLI options", args)
		}
	}
	questionIDRejectTool(t, c, "inbox", map[string]string{"peer": peer, "question_id": id})
	questionIDRejectTool(t, c, "history", map[string]string{"question_id": id})
	for _, v := range []any{nil, false, 0, []string{id}} {
		questionIDRejectTool(t, c, "history", map[string]any{"peer": peer, "question_id": v})
	}
	for field, value := range map[string]any{
		"question_code": offer.Code, "received_id": id, "received": true, "outgoing": true, "sent_id": id,
		"thread": id, "tasks": true, "replies_to": id, "before": id, "after": id, "reply_to": id,
		"mine": false, "limit": 0, "wake": false, "wait_seconds": 0, "unknown": true,
	} {
		questionIDRejectTool(t, c, "history", map[string]any{"peer": peer, "question_id": id, field: value})
	}
	for _, extra := range []string{`"question_id":"` + randomID() + `",`, `"peer":"@other",`} {
		questionIDRejectTool(t, c, "history", json.RawMessage(fmt.Sprintf(`{%s"peer":%q,"question_id":%q}`, extra, peer, id)))
	}
}

func TestQuestionIDRechecksPeerAndChat(t *testing.T) {
	f := localChecks(t)
	// A verified contact outside the owner's local account is also eligible.
	card := cloudCard(t, "editor")
	must(t, f.b.add(card))
	id, peer := "0123456789abcdef0123456789abcdef", "@"+card.Name
	entry := Entry{PeerFingerprint: hash(card.Key), State: "received", Replies: true, ReceivedAt: 2,
		Message: Message{ID: id, From: card.Name, To: f.b.self.Name, Text: "Ready?", Created: 1}}
	storePageEntry(t, f.b, "inbox", entry)
	c := questionIDClient(t, f.b)
	h := questionIDRead(t, f.b, c, peer, id, "open")
	questionIDReject(t, f.b, c, peer, strings.ToUpper(id))
	reply := map[string]string{"to": peer, "text": "Yes.", "reply_to": h.Question.AnswerRef}
	questionIDReject(t, f.b, c, "@"+f.a.self.Name, id)
	questionIDRejectTool(t, c, "send", map[string]string{"to": "@" + f.a.self.Name, "text": "No.", "reply_to": h.Question.AnswerRef})
	must(t, f.a.add(card))
	other := questionIDClient(t, f.a)
	questionIDReject(t, f.a, other, peer, id)
	// Even matching local IDs, senders and text cannot transfer the reference.
	entry.Message.To = f.a.self.Name
	storePageEntry(t, f.a, "inbox", entry)
	if second := questionIDRead(t, f.a, other, peer, id, "open"); second.Question.AnswerRef == h.Question.AnswerRef {
		t.Fatal("the same answer reference was valid for two recipients")
	}
	questionIDRejectTool(t, other, "send", reply)
	t.Run("different bound chat", func(t *testing.T) {
		bindCheckChat(t, f.a, testChatID)
		questionIDReject(t, f.b, c, peer, id)
		questionIDRejectTool(t, c, "send", reply)
	})
	for _, policy := range []string{Send, Both, Blocked} {
		must(t, f.b.policy(card.Name, policy))
		questionIDReject(t, f.b, c, peer, id)
		questionIDRejectTool(t, c, "send", reply)
	}
	must(t, writeJSON(f.b.file("contacts", card.Name), Contact{cloudCard(t, card.Name), Free}))
	questionIDReject(t, f.b, c, peer, id)
	questionIDRejectTool(t, c, "send", reply)
	if len(names(filepath.Join(f.b.path, "sent"))) != 0 || len(names(filepath.Join(f.a.path, "sent"))) != 0 {
		t.Fatal("stale or misdirected answer was saved")
	}
}

func TestQuestionIDOnlyStandaloneText(t *testing.T) {
	f := localChecks(t)
	q, err := f.a.queue(f.b.self.Name, "Can we retry?", nil)
	must(t, err)
	deliver(t, f.x)
	id, peer := q.Message.ID, "@"+f.a.self.Name
	c := questionIDClient(t, f.b)
	questionIDReject(t, f.a, questionIDClient(t, f.a), "@"+f.b.self.Name, id)
	var original Entry
	must(t, readJSON(f.b.file("inbox", id), &original))
	questionIDRead(t, f.b, c, peer, id, "open")
	for name, change := range map[string]func(*Entry){
		"pending":         func(e *Entry) { e.State = "awaiting_owner" },
		"receipt":         func(e *Entry) { e.Replies = false },
		"unknown arrival": func(e *Entry) { e.ReceivedAt = 0 },
		"blank":           func(e *Entry) { e.Message.Text = "  " },
		"file":            func(e *Entry) { e.Message.Files = []Attachment{{Name: "note.txt", Bytes: []byte("data")}} },
		"reply":           func(e *Entry) { e.Message.ReplyTo = randomID() },
		"review":          func(e *Entry) { e.Message.NamedReview = true },
		"foreground":      func(e *Entry) { e.Foreground = true },
		"handoff":         func(e *Entry) { e.Handoff = &laterHeader{} },
		"relay":           func(e *Entry) { e.RelayReceipt = true },
		"pack":            func(e *Entry) { e.PackID = randomID() },
		"historical":      func(e *Entry) { e.Historical = true },
		"group":           func(e *Entry) { e.Message.Text = groupPrefix + "group" },
	} {
		t.Run(name, func(t *testing.T) {
			row := original
			change(&row)
			storePageEntry(t, f.b, "inbox", row)
			questionIDReject(t, f.b, c, peer, id)
		})
	}
	storePageEntry(t, f.b, "inbox", original)
	check := f.ask(t, "Please verify.", hash([]byte("snapshot")))
	questionIDReject(t, f.b, c, peer, check.Message.ID)
	must(t, os.WriteFile(f.b.file("sent", randomID()), []byte("{"), 0600))
	questionIDReject(t, f.b, c, peer, id)
}

func TestQuestionIDAnswerUsesReplyLocks(t *testing.T) {
	f, _, id, automatic := previewQuestion(t)
	c := questionIDClient(t, f.b)
	h := questionIDRead(t, f.b, c, automatic.To, id, "open")
	body := fmt.Sprintf(`{"text":"Once","reply_to":%q}`, h.Question.AnswerRef)
	for _, name := range []string{".outbox.lock", ".alerts-control.lock", ".contacts.lock"} {
		t.Run(name, func(t *testing.T) {
			lock, err := f.b.profileLock(name)
			must(t, err)
			defer lock.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			var out bytes.Buffer
			err = selectAgent(ctx, []string{"as", f.b.self.Name, "send", automatic.To}, strings.NewReader(body), &out)
			if !errors.Is(err, context.DeadlineExceeded) || out.Len() != 0 || len(names(filepath.Join(f.b.path, "sent"))) != 0 {
				t.Fatal("owner answer bypassed lock or wrote after timeout", err)
			}
		})
	}
	var sent SendOutput
	must(t, invoke(t.Context(), c, "send", automatic, &sent))
	questionIDRead(t, f.b, c, automatic.To, id, "answered")
	questionIDRejectTool(t, c, "send", map[string]string{"to": automatic.To, "text": "Again", "reply_to": h.Question.AnswerRef})
}
