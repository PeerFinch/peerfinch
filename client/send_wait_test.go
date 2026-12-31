package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSendWaitMCPOptIn(t *testing.T) {
	a, _ := friends(t)
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	list, err := client.ListTools(t.Context(), nil)
	must(t, err)
	var description string
	for _, tool := range list.Tools {
		if tool.Name == "peerfinch_send" {
			description = tool.Description
			break
		}
	}
	for _, part := range []string{"first question or follow-up", "wait_for_reply in this send", "only when asked to wait", "follow_up_to", "resume waiting", "peerfinch_inbox", "sent ID"} {
		if !strings.Contains(description, part) {
			t.Fatalf("peerfinch_send guidance missing %q: %s", part, description)
		}
	}

	// A question alone must not opt the owner into waiting.
	var receipt map[string]any
	must(t, invoke(t.Context(), client, "send", SendInput{To: "@wang", Text: "Which case?"}, &receipt))
	if _, waiting := receipt["reply_wait"]; waiting || receipt["state"] != "queued" {
		t.Fatal("unexpected ordinary send receipt", receipt)
	}
}

func TestSendWaitStrictInputs(t *testing.T) {
	a, _ := friends(t)
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	reject := func(to, fields string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		var out bytes.Buffer
		if err := a.liveProfileCommand(ctx, []string{"send", to}, strings.NewReader("{"+fields+"}"), &out); err == nil || out.Len() != 0 {
			t.Fatal("CLI accepted", to, fields)
		}
		data := json.RawMessage(`{"to":"` + to + `",` + fields + "}")
		if err := invoke(ctx, client, "send", data, &SendOutput{}); err == nil {
			t.Fatal("MCP accepted", to, fields)
		}
	}
	for _, value := range []string{"null", "false", "true", "0", "-1", "61", "1.0", "1e1", `"4"`, "[]", "{}"} {
		reject("@wang", `"text":"Which?", "wait_for_reply":`+value)
	}
	const valid = `"text":"Which?","wait_for_reply":2`
	for _, extra := range []string{
		`"text":"Other"`, `"to":"@wang"`, `"files":[]`, `"files":null`, `"files":["a.txt"]`, `"reply_once":true`,
		`"reply_to":"ref:abc"`, `"wait_for_reply":2`, `"WAIT_FOR_REPLY":1`, `"extra":3`,
	} {
		reject("@wang", valid+","+extra)
	}
	for _, fields := range []string{`"wait_for_reply":1`, `"text":" ","wait_for_reply":1`, `"text":"Q","WAIT_FOR_REPLY":1`, `"text":"Q","reply_once":true,"reply_to":"ref:abc","wait_for_reply":1`} {
		reject("@wang", fields)
	}
	reserved, err := json.Marshal(groupPrefix + "synthetic")
	must(t, err)
	reject("@wang", `"wait_for_reply":1,"text":`+string(reserved))
	reject("wang", valid)
	reject("@@wang", valid)
	if rows := names(filepath.Join(a.path, "sent")); len(rows) != 0 {
		t.Fatal("invalid input wrote", len(rows))
	}
	for _, n := range []waitSeconds{1, 60} {
		var out SendOutput
		must(t, invoke(t.Context(), client, "send", SendInput{To: "@wang", Text: "Which?", WaitForReply: n}, &out))
		if out.State != "queued" || out.ID == "" || out.ReplyWait == nil || out.ReplyWait.State != "delivery_unconfirmed" || out.ReplyWait.Reply != nil {
			t.Fatal("queued receipt lost", out)
		}
	}
}

func waitQuestionPair(t *testing.T) (*Profile, *Profile, *transfer, Entry) {
	t.Helper()
	a, b := friends(t)
	x, y := replyPipe(t, a, b)
	q, err := a.queueSend(t.Context(), SendInput{To: "@wang", Text: "When?", WaitForReply: 1}, []byte(`{"text":"When?","wait_for_reply":1}`), true)
	must(t, err)
	deliver(t, x)
	sent, ok := a.verifiedMail("sent", q.Message.ID)
	if !ok || sent.State != "delivered" || !sent.Replies {
		t.Fatal("missing direct receipt")
	}
	return a, b, y, sent
}

func TestSendWaitScopedRead(t *testing.T) {
	a, b, y, q := waitQuestionPair(t)
	old := a.sendResult(t.Context(), q, 0)
	if !reflect.DeepEqual(old, a.sendOutput(q)) || old.ReplyWait != nil {
		t.Fatal("ordinary receipt changed")
	}
	data, err := json.Marshal(old)
	must(t, err)
	if bytes.Contains(data, []byte("reply_wait")) {
		t.Fatal("new field on ordinary send")
	}
	x, _ := replyPipe(t, a, b)
	other, err := a.queue("wang", "Another?", nil)
	must(t, err)
	deliver(t, x)
	for _, parent := range []string{"", other.Message.ID} {
		_, err := b.queueDirect(t.Context(), "lin", "", "Unrelated "+q.Message.ID, nil, parent)
		must(t, err)
		deliver(t, y)
	}
	must(t, os.WriteFile(filepath.Join(b.path, "share", "report.txt"), []byte("private fixture"), 0600))
	r, err := b.queueDirect(t.Context(), "lin", "", "Wednesday", []string{"report.txt"}, q.Message.ID)
	must(t, err)
	deliver(t, y)
	lock, err := a.endpointLock()
	must(t, err)
	defer lock.Close()
	got := a.sendResult(t.Context(), q, 1)
	want := questionReply{Source: Notice + " A chat alert may carry this answer too. Show it once per reply_ref, even when two answers have the same text.", ID: r.Message.ID, ReplyRef: a.previewRef(q.PeerFingerprint, r.Message.ID), From: "wang", ReplyTo: q.Message.ID, Text: "Wednesday", Filenames: []string{"report.txt"}}
	if !reflect.DeepEqual(got.ReplyWait, &replyWait{State: "received", Reply: &want}) {
		t.Fatal("wrong reply", got.ReplyWait)
	}
	page, _, err := a.previewPage(alertOptions{Mode: "on", Names: "on", Preview: "text"}, []string{r.Message.ID}, true)
	must(t, err)
	if len(page.Messages) != 1 || page.Messages[0].ReplyRef != got.ReplyWait.Reply.ReplyRef || page.Messages[0].ReplyTo != got.ID || page.Messages[0].CanReplyOnce {
		t.Fatal("same answer must have the same local reference in both paths and never retrigger")
	}
	data, err = json.Marshal(got)
	must(t, err)
	for _, hidden := range []string{"Unrelated", "private fixture", other.Message.ID, "sha256", b.path, a.path} {
		if bytes.Contains(data, []byte(hidden)) {
			t.Fatal("unrelated or private data in response")
		}
	}
	got.ReplyWait = nil
	if !reflect.DeepEqual(got, old) || len(names(filepath.Join(a.path, "sent"))) != 2 {
		t.Fatal("changed or resent question")
	}
}

func TestSendWaitPreservesReceipt(t *testing.T) {
	a, b, y, q := waitQuestionPair(t)
	check := func(ctx context.Context, e Entry, state string) {
		t.Helper()
		out := a.sendResult(ctx, e, 1)
		if !reflect.DeepEqual(out.ReplyWait, &replyWait{State: state}) {
			t.Fatal(state, out.ReplyWait)
		}
		out.ReplyWait = nil
		if !reflect.DeepEqual(out, a.sendOutput(e)) || out.ID != q.Message.ID {
			t.Fatal("missing receipt")
		}
	}
	check(t.Context(), q, "receiver_offline")
	unsupported := q
	unsupported.Replies = false
	check(t.Context(), unsupported, "unsupported")
	lock, err := a.endpointLock()
	must(t, err)
	defer lock.Close()
	bad := q
	bad.PeerFingerprint = hash([]byte("another peer"))
	check(t.Context(), bad, "unavailable")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	timer := time.AfterFunc(30*time.Millisecond, cancel)
	defer timer.Stop()
	check(ctx, q, "cancelled")
	check(t.Context(), q, "timeout")
	_, err = b.queueDirect(t.Context(), "lin", "", "Later", nil, q.Message.ID)
	must(t, err)
	deliver(t, y)
	saved, err := a.awaitInbox(t.Context(), "wang", false, "", q.Message.ID, 1)
	must(t, err)
	if len(saved.Messages) != 1 || saved.Messages[0].Text != "Later" {
		t.Fatal("resume failed")
	}
	must(t, a.policy("wang", Send))
	check(t.Context(), q, "unavailable")
	must(t, a.policy("wang", Blocked))
	check(t.Context(), q, "unavailable")
	if len(names(filepath.Join(a.path, "sent"))) != 1 {
		t.Fatal("resent on wait failure")
	}
}

func TestSendWaitStandaloneMCP(t *testing.T) {
	a, b := friends(t)
	x, y := replyPipe(t, a, b)
	lock, err := a.endpointLock()
	must(t, err)
	defer lock.Close()
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var out SendOutput
	done := make(chan error, 1)
	go func() {
		done <- invoke(ctx, client, "send", SendInput{To: "@wang", Text: "Which?", WaitForReply: 2}, &out)
	}()
	var ids []string
	for len(ids) == 0 && ctx.Err() == nil {
		ids = names(filepath.Join(a.path, "outbox"))
		if len(ids) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if len(ids) != 1 {
		t.Fatal("missing queued question")
	}
	deliver(t, x)
	r, err := b.queueDirect(ctx, "lin", "", "The second", nil, ids[0])
	must(t, err)
	deliver(t, y)
	must(t, <-done)
	if out.ID != ids[0] || out.State != "delivered" || out.ReplyWait == nil || out.ReplyWait.State != "received" ||
		out.ReplyWait.Reply == nil || out.ReplyWait.Reply.ID != r.Message.ID {
		t.Fatal("active standalone profile did not await this question", out)
	}
}
