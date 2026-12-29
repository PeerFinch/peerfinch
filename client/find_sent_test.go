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
	"time"
)

func TestFindSentOriginalCheck(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	ctx := t.Context()
	ownName(t, a, "网站开发")
	ownName(t, b, "交互复核")
	const question = "在核对本地文件时，复制 A 后点一下自己的 Agent，再复制 B，拿到的还是同一对吗？"
	revisions := []string{hash([]byte("before")), hash([]byte("after"))}
	replies := map[string]string{}
	for i, revision := range revisions {
		q := f.ask(t, question, revision)
		r, err := b.writeCheck(ctx, f.code, "reply", q.Message.ID, checkInput{
			Text: "PRIVATE_REVIEW", Verdict: []string{"block", "pass"}[i], SHA256: revision,
		})
		must(t, err)
		deliver(t, f.y)
		replies[q.Message.ID] = r.Message.ID
	}
	// The same question can also come in from the same reviewer.
	reverse, err := b.writeCheck(ctx, "@"+a.self.Name, "ask", "", checkInput{Text: question, SHA256: revisions[1]})
	must(t, err)
	deliver(t, f.y)
	q := map[string]any{"terms": []string{"复制 a 后点一下自己的 agent"}, "peer": "交互复核"}
	received := runFind(t, a, q)
	q["text"] = "received"
	if !reflect.DeepEqual(received, runFind(t, a, q)) || len(received.Messages) != 1 || received.Messages[0].ID != reverse.Message.ID ||
		received.Messages[0].Direction != "incoming" || received.Messages[0].LinkedReplyCount != nil {
		t.Fatal("default direction changed", received)
	}
	q["text"] = "sent"
	h := runFind(t, a, q)
	if len(h.Messages) != len(replies) || !strings.Contains(h.Source, "check result") {
		t.Fatal("lost an original question", h)
	}
	changed, passed := 0, 0
	for _, v := range h.Messages {
		if v.Text != question || !v.LocalCheck || v.Verdict != "" || v.State != "delivered" || v.SenderName != "网站开发" ||
			v.DisplayName != "交互复核" || v.To != b.self.Name || v.From != a.self.Name || v.Direction != "outgoing" ||
			v.LinkedReplyCount == nil || *v.LinkedReplyCount != 1 || v.LatestReplyID != replies[v.ID] || v.ReplyTo != "" {
			t.Fatal("wrong question or reply", v)
		}
		got, err := a.checkAction(ctx, "@"+v.To, "result", v.ID, checkInput{SHA256: revisions[1]})
		must(t, err)
		result := got.(checkResult)
		switch {
		case result.State == "changed" && result.Reply == v.LatestReplyID && result.Text == "":
			changed++
		case result.State == "pass" && result.ID == v.LatestReplyID && result.ReplyTo == v.ID:
			passed++
		default:
			t.Fatal("unusable check reference", result)
		}
	}
	if changed != 1 || passed != 1 {
		t.Fatal("mixed up two revisions")
	}
}

func TestFindSentAcrossContactsAndClocks(t *testing.T) {
	f := localChecks(t)
	a, b, c := f.a, f.b, newOwned(t, "editor")
	for _, p := range []*Profile{b, c} {
		ownName(t, p, "同名")
	}
	id := func(i int) string { return fmt.Sprintf("%032x", i) }
	save := func(peer *Profile, n int, at int64, reply string) string {
		return storePageEntry(t, a, "sent", Entry{State: "delivered", PeerFingerprint: hash(peer.card().Key), Message: Message{
			ID: id(n), From: a.self.Name, To: peer.self.Name, Text: "Ship Café?", Created: at, ReplyTo: reply,
			Files: []Attachment{{Name: "PRIVATE_ATTACHMENT", Bytes: []byte("PRIVATE_CONTENT")}},
		}})
	}
	reply := func(peer *Profile, n int, parent string, written, received int64) string {
		return storePageEntry(t, a, "inbox", Entry{State: "received", ReceivedAt: received, PeerFingerprint: hash(peer.card().Key),
			Message: Message{ID: id(n), From: peer.self.Name, To: a.self.Name, Text: "PRIVATE_REPLY", Created: written, ReplyTo: parent}})
	}
	first := save(b, 3, 100, "")
	second := save(c, 2, 101, reply(c, 21, "", 20, 21))
	last := save(b, 1, 102, "")
	save(c, 4, 103, "")
	// ID order, sender time, and receipt order deliberately disagree.
	reply(b, 19, first, 600, 110)
	latest := reply(b, 12, first, 10, 120)
	reply(b, 11, first, 500, 120)
	reply(c, 13, first, 700, 130)         // same display name, different key
	other := reply(c, 14, second, 800, 0) // legacy record
	reply(b, 15, "", 500, 140)
	q := map[string]any{"text": "sent", "terms": []string{"CAFE\u0301?"}, "since": 100, "until": 103}
	h := runFind(t, a, q)
	if len(h.Messages) != 3 || !strings.Contains(h.Source, "newest message last") {
		t.Fatal("missing matches or unclear order", h)
	}
	for i, v := range h.Messages {
		if v.ID != []string{first, second, last}[i] || v.LatestReplyID != []string{latest, other, ""}[i] ||
			v.LinkedReplyCount == nil || *v.LinkedReplyCount != []int{3, 1, 0}[i] || v.Text != "Ship Café?" ||
			v.ReplyTo != []string{"", id(21), ""}[i] || v.Direction != "outgoing" || v.DisplayName != "同名" ||
			len(v.Files) != 0 || v.ReceivedAt != 0 || v.SenderCreated != 0 || v.Created != int64(100+i) {
			t.Fatal("lost time, scope, or reply metadata", v)
		}
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	var read History
	must(t, invoke(t.Context(), client, "history", map[string]any{"peer": h.Messages[0].To, "received_id": h.Messages[0].LatestReplyID}, &read))
	if len(read.Messages) != 1 || read.Messages[0].ID != latest || read.Messages[0].ReplyTo != first || read.Messages[0].Text != "PRIVATE_REPLY" {
		t.Fatal("could not recover exactly the linked reply")
	}
	q["peer"] = "@" + c.self.Name
	if got := runFind(t, a, q).Messages; len(got) != 1 || got[0].ID != second {
		t.Fatal("ignored peer filter")
	}
	q["terms"] = []string{"PRIVATE_ATTACHMENT", "PRIVATE_CONTENT", "PRIVATE_REPLY"}
	if len(runFind(t, a, q).Messages) != 0 {
		t.Fatal("searched attachment data, filenames or the other side")
	}
}

func TestFindSentInvalidOptions(t *testing.T) {
	f := localChecks(t)
	ctx := t.Context()
	client, err := probeClient(ctx, f.a)
	must(t, err)
	defer client.Close()
	for _, raw := range []string{
		`{"text":"sent"}`, `{"text":"received","terms":[]}`, `{"text":null,"terms":["a"]}`,
		`{"text":"","terms":["a"]}`, `{"text":"both","terms":["a"]}`, `{"text":true,"terms":["a"]}`,
		`{"text":"sent","files":"received","terms":["a"]}`, `{"text":"received","files":"received","terms":["a"]}`,
		`{"text":"sent","files":"sent"}`, `{"text":"sent","since":1,"time_basis":"sender","terms":["a"]}`,
		`{"text":"sent","until":1,"time_basis":"either","terms":["a"]}`, `{"TEXT":"sent","terms":["a"]}`,
		`{"text":"sent","terms":["a"],"peer":""}`, `{"text":"sent","terms":["a"],"before":""}`,
	} {
		var out bytes.Buffer
		if err := f.a.findCommand(ctx, strings.NewReader(raw), &out); err == nil || out.Len() > 0 {
			t.Fatal("accepted ambiguous CLI input", raw)
		}
		var args map[string]any
		must(t, json.Unmarshal([]byte(raw), &args))
		if invoke(ctx, client, "find", args, new(History)) == nil {
			t.Fatal("accepted ambiguous MCP input", raw)
		}
	}
	if _, err := parseFind([]byte(`{"text":"sent","text":"received","terms":["a"]}`)); !errors.Is(err, errFindInput) {
		t.Fatal("duplicate direction")
	}
}

func TestFindSentPages(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	id := func(i int) string { return fmt.Sprintf("%032x", i) }
	save := func(i int, when int64) {
		storePageEntry(t, a, "sent", Entry{State: "delivered", PeerFingerprint: hash(b.card().Key), Message: Message{
			ID: id(i), From: a.self.Name, To: b.self.Name, Text: "Release?", Created: when,
		}})
	}
	for i := 1; i <= 40; i++ {
		save(i, 100)
	}
	save(99, 99)
	q := map[string]any{"text": "sent", "terms": []string{"Release?"}}
	first := runFind(t, a, q)
	if len(first.Messages) != 20 || first.Messages[0].ID != id(21) || first.Messages[19].ID != id(40) || first.NextBefore == "" {
		t.Fatal("wrong first page")
	}
	// Make the same cursor ID a valid incoming match, then switch direction.
	storePageEntry(t, a, "inbox", Entry{State: "received", PeerFingerprint: hash(b.card().Key),
		Message: Message{ID: id(21), From: b.self.Name, To: a.self.Name, Created: 100, Text: "Release?"}})
	for _, bad := range []map[string]any{
		{"terms": []string{"Release?"}}, {"terms": []string{"Release?"}, "text": "received"},
		{"text": "sent", "terms": []string{"Release"}}, {"text": "sent", "terms": []string{"Release?"}, "peer": "@" + b.self.Name},
	} {
		bad["before"] = first.NextBefore
		data, _ := json.Marshal(bad)
		if _, err := a.findMail(t.Context(), data); !errors.Is(err, errFindCursor) {
			t.Fatal("cursor crossed a filter", err)
		}
	}
	save(42, 101)
	// A fresh reply updates metadata, but the send stays on its original page.
	latest := storePageEntry(t, a, "inbox", Entry{State: "received", ReceivedAt: 200, PeerFingerprint: hash(b.card().Key),
		Message: Message{ID: id(45), From: b.self.Name, To: a.self.Name, ReplyTo: id(1), Text: "PRIVATE_REPLY"}})
	q["before"] = first.NextBefore
	second := runFind(t, a, q)
	if len(second.Messages) != 20 || second.NextBefore == "" || second.Messages[0].LatestReplyID != latest {
		t.Fatal("wrong second page")
	}
	for i, v := range second.Messages {
		if v.ID != id(i+1) {
			t.Fatal("missing, duplicate, or reordered send", v)
		}
	}
	q["before"] = second.NextBefore
	last := runFind(t, a, q)
	if len(last.Messages) != 1 || last.NextBefore != "" || last.Messages[0].ID != id(99) {
		t.Fatal("wrong end of search", last)
	}
	must(t, a.policy(b.self.Name, Blocked))
	raw, _ := json.Marshal(q)
	if got, err := a.findMail(t.Context(), raw); err == nil || !reflect.DeepEqual(got, History{}) {
		t.Fatal("cursor exposed a blocked conversation")
	}
}

func TestFindSentReplyIntegrity(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	parent := f.ask(t, "Retry safely?", hash([]byte("content"))).Message
	pin := hash(b.card().Key)
	save := func(change func(*Entry)) string {
		e := Entry{State: "received", Route: "local", ReceivedAt: 120, PeerFingerprint: pin, Message: Message{
			ID: randomID(), From: b.self.Name, To: a.self.Name, Text: "PRIVATE_RESULT", ReplyTo: parent.ID,
			Check: &checkBinding{Pair: parent.Check.Pair, Version: parent.Check.Version, Verdict: "pass"},
		}}
		change(&e)
		return storePageEntry(t, a, "inbox", e)
	}
	save(func(e *Entry) { e.Message.Check = nil })
	save(func(e *Entry) { e.Message.Check.Pair = hash([]byte("other meeting")) })
	save(func(e *Entry) { e.Message.Check.Version = hash([]byte("other revision")) })
	save(func(e *Entry) { e.Route = "relay" })
	save(func(e *Entry) { e.State = "awaiting_owner" })
	save(func(e *Entry) { e.Historical = true })
	save(func(e *Entry) { e.PeerFingerprint = hash([]byte("old key")) })
	corrupt := save(func(e *Entry) {})
	path := a.file("inbox", corrupt)
	data, err := os.ReadFile(path)
	must(t, err)
	must(t, os.WriteFile(path, bytes.Replace(data, []byte("PRIVATE_RESULT"), []byte("altered"), 1), 0600))
	q := map[string]any{"text": "sent", "terms": []string{"retry"}}
	assert := func(n int, reply string) {
		t.Helper()
		h := runFind(t, a, q)
		if len(h.Messages) != 1 || h.Messages[0].ID != parent.ID || h.Messages[0].LinkedReplyCount == nil ||
			*h.Messages[0].LinkedReplyCount != n || h.Messages[0].LatestReplyID != reply || h.Messages[0].State != "delivered" {
			t.Fatal("misattributed a check reply", h)
		}
	}
	assert(0, "")
	unverified := save(func(e *Entry) {
		e.Message.Check.Verdict = "unverified"
		e.Message.Check.Version = ""
		e.ReceivedAt = 110
	})
	assert(1, unverified)
	history, err := a.sentPage(b.self.Name, "", false)
	must(t, err)
	if len(history.Messages) != 1 || history.Messages[0].LatestReplyID != "" || history.Messages[0].LinkedReplyCount == nil || *history.Messages[0].LinkedReplyCount != 5 {
		t.Fatal("changed legacy direct-link count or history shape")
	}
	must(t, os.WriteFile(a.file("sent", parent.ID), []byte("{"), 0600))
	var out bytes.Buffer
	if err := a.findCommand(t.Context(), strings.NewReader(`{"text":"sent","terms":["retry"]}`), &out); err == nil || out.Len() != 0 {
		t.Fatal("returned a partial search or cursor")
	}
}

func TestFindSentSearchScope(t *testing.T) {
	host := identityChat(t)
	a := newOwned(t, "author")
	b := newOwned(t, "reviewer")
	c, err := loadOwner(a.owner)
	must(t, err)
	must(t, host.saveIdentity(a))
	s := deviceSession{UID: randomID(), Device: randomID(), Local: c.ID}
	remote := onlineMember{cloudCard(t, "remote"), randomID(), true}
	friend := cloudCard(t, "friend")
	server := serverDirectory{UID: s.UID, Device: s.Device, Agents: []onlineMember{{a.card(), s.Device, true}, remote},
		Friends: []Card{friend}, Grants: []cloudGrant{{a.card().Key, friend.Key, Send}}}
	save := func(at time.Time) {
		t.Helper()
		d, err := s.snapshot(a.owner, c, server, at)
		must(t, err)
		must(t, writeJSON(filepath.Join(a.owner, directoryPath), d))
	}
	save(time.Now())
	q := map[string]any{"text": "sent", "terms": []string{"query"}}
	raw, _ := json.Marshal(q)
	if _, err := b.findMail(t.Context(), raw); !errors.Is(err, errChatConflict) {
		t.Fatal("searched another identity", err)
	}
	for _, other := range []Card{remote.Card, friend, b.card()} {
		storePageEntry(t, a, "sent", Entry{State: "delivered", PeerFingerprint: hash(other.Key),
			Message: Message{From: a.self.Name, To: other.Name, Created: 1, Text: "query", ID: randomID()}})
	}
	privateSendTest(t, a, "reviewer", PrivateTaskInput{Op: "assign", Text: "query PRIVATE_ASSIGNMENT"})
	group := newGroupTest(t, a, "group", "reviewer")
	_, err = a.changeGroup(GroupInput{Action: "send", Group: group.ID, Text: "query PRIVATE_GROUP"})
	must(t, err)
	if len(runFind(t, a, q).Messages) != 3 {
		t.Fatal("lost an authorized contact")
	}
	must(t, a.policy("reviewer", Blocked))
	server.Grants = nil
	save(time.Now())
	if got := runFind(t, a, q).Messages; len(got) != 1 || got[0].To != remote.Name {
		t.Fatal("returned a revoked contact", got)
	}
	server.Agents = server.Agents[:1]
	remote.Enabled = false
	server.Roster = &directoryRoster{Devices: []directoryDevice{{s.Device, "Linux"}, {remote.Device, "Windows"}}, Paused: []onlineMember{remote}}
	save(time.Now())
	if len(runFind(t, a, q).Messages) != 0 {
		t.Fatal("included a paused contact")
	}
	if _, err := a.findMail(t.Context(), []byte(`{"text":"sent","terms":["query"],"peer":"@remote"}`)); err == nil {
		t.Fatal("explicit handle regained access")
	}
}

func TestFindSentReadOnly(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	must(t, a.policy(b.self.Name, Send))
	draft, err := a.queue(b.self.Name, "ship later?", nil)
	must(t, err)
	query := map[string]any{"text": "sent", "terms": []string{"ship"}}
	for _, state := range []string{"awaiting_owner", "cancelled"} {
		got := runFind(t, a, query).Messages
		if len(got) != 1 || got[0].ID != draft.Message.ID || got[0].State != state || got[0].LinkedReplyCount == nil ||
			*got[0].LinkedReplyCount != 0 || got[0].LatestReplyID != "" || len(names(filepath.Join(b.path, "inbox"))) != 0 {
			t.Fatal("search approved or delivered a message", got)
		}
		if state == "awaiting_owner" {
			must(t, a.decide(draft.Message.ID, "deny"))
		}
	}
	must(t, a.policy(b.self.Name, Free))
	e, err := a.queue(b.self.Name, "ship more?", nil)
	must(t, err)
	must(t, os.Remove(a.file("outbox", e.Message.ID)))
	if got := runFind(t, a, map[string]any{"text": "sent", "terms": []string{"more?"}}).Messages; len(got) != 1 || got[0].State != "interrupted" || a.regularMessage("outbox", e.Message.ID) {
		t.Fatal("repaired or misreported an interrupted send", got)
	}
	dead, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.findMail(dead, []byte(`{"text":"sent","terms":["ship"]}`)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
