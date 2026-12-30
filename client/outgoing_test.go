package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Exercise tied timestamps, new sends between pages and damaged cursors
// through the same CLI/MCP assertions used for both older sent filters.
func TestOutgoingCursor(t *testing.T) {
	testSentPageCursor(t, "--outgoing", "outgoing")
}

func TestOutgoingFollowUp(t *testing.T) {
	a, b := friends(t)
	x, y := replyPipe(t, a, b)
	const name = "产品介绍.md"
	body := []byte("离线也能随手记。")
	must(t, os.WriteFile(filepath.Join(a.path, "share", name), body, 0600))
	send := func(p *Profile, link *transfer, text, parent string, files ...string) string {
		t.Helper()
		e, err := p.queueDirect(t.Context(), link.peer.Name, "", text, files, parent)
		must(t, err)
		deliver(t, link)
		return e.Message.ID
	}
	original := send(a, x, "能改一下吗？", "")
	first := send(b, y, "PRIVATE_REPLY", original)
	revised := send(a, x, "请用这一版。", first, name)
	second := send(b, y, "PRIVATE_REPLY", revised)
	open := send(a, x, "法务版今天能完成吗？", second)
	fileOnly := send(a, x, "", second, name)
	if _, err := a.sentPage("wang", open, false); !errors.Is(err, errSentCursor) {
		t.Fatal("a follow-up became a valid --sent cursor")
	}
	// A restart must not require an inbox listener, a keyword or the old ID.
	a, err := openProfile(a.path)
	must(t, err)
	var out bytes.Buffer
	must(t, a.liveProfileCommand(t.Context(), []string{"history", "@wang", "--outgoing"}, nil, &out))
	var h, remote History
	must(t, json.Unmarshal(out.Bytes(), &h))
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	must(t, invoke(t.Context(), client, "history", map[string]any{"peer": "wang", "outgoing": true}, &remote))
	if !reflect.DeepEqual(h, remote) || len(h.Messages) != 4 || h.NextBefore != "" || !strings.Contains(h.Source, "plain reply") ||
		strings.Contains(out.String(), "PRIVATE_REPLY") || strings.Contains(out.String(), string(body)) || strings.Contains(out.String(), `"bytes"`) {
		t.Fatal("wrong CLI/MCP scope or exposed attachment data", h)
	}
	parents := map[string]string{original: "", revised: first, open: second, fileOnly: second}
	replies := map[string]string{original: first, revised: second}
	counts := map[string]int{original: 1, revised: 1}
	captions := map[string]string{revised: "请用这一版。", fileOnly: ""}
	for _, v := range h.Messages {
		parent, ok := parents[v.ID]
		if !ok || v.Direction != "outgoing" || v.State != "delivered" || v.ReplyTo != parent || v.LatestReplyID != replies[v.ID] ||
			v.LinkedReplyCount == nil || *v.LinkedReplyCount != counts[v.ID] {
			t.Fatal("lost a direct link or treated a follow-up as answered", v)
		}
		if caption, hasFile := captions[v.ID]; hasFile {
			if len(v.Files) != 1 || v.Files[0] != (FileView{name, int64(len(body)), hash(body)}) || v.Text != caption {
				t.Fatal("lost file metadata or caption", v)
			}
		}
		delete(parents, v.ID)
	}
	legacy, err := a.sentPage("wang", "", false)
	must(t, err)
	files, err := a.sentFiles("wang")
	must(t, err)
	if len(legacy.Messages) != 1 || legacy.Messages[0].ID != original || legacy.Messages[0].LatestReplyID != "" ||
		len(files.Messages) != 2 || files.Messages[0].Text != "" || files.Messages[1].Text != "" ||
		len(names(filepath.Join(a.path, "outbox"))) != 0 || len(names(filepath.Join(a.path, "inbox"))) != 2 {
		t.Fatal("legacy filters or local mail changed", legacy, files)
	}
}

func TestOutgoingScope(t *testing.T) {
	a, b := friends(t)
	pin := hash(b.card().Key)
	room := newGroupTest(t, a, "Team", "wang")
	job := privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: "Other job"})
	message := Entry{State: "delivered", PeerFingerprint: pin, Message: Message{From: "lin", To: "wang", ID: randomID(), Text: "Follow-up", ReplyTo: randomID()}}
	want := storePageEntry(t, a, "sent", message)
	bad := []string{room.Deliveries[0].ID, job.Deliveries[0].ID, randomID(), "../invalid"}
	for _, alter := range []func(*Entry){
		func(e *Entry) { e.Historical = true },
		func(e *Entry) { e.PeerFingerprint = hash([]byte("old key")) },
		func(e *Entry) { e.Message.To = "other" },
		func(e *Entry) { e.Message.From = "other" },
		func(e *Entry) { e.State = "received" },
		func(e *Entry) { e.State = "" },
	} {
		e := message
		e.Message.ID = randomID()
		alter(&e)
		bad = append(bad, storePageEntry(t, a, "sent", e))
	}
	for _, id := range bad {
		if h, err := a.outgoingPage("wang", id); !errors.Is(err, errSentCursor) || !reflect.DeepEqual(h, History{}) {
			t.Fatal("unrelated cursor exposed mail", id, err)
		}
	}
	h, err := a.outgoingPage("wang", "")
	must(t, err)
	if len(h.Messages) != 1 || h.Messages[0].ID != want || h.Messages[0].ReplyTo != "" {
		t.Fatal("lost an orphaned follow-up or exposed an unverified parent", h)
	}
	must(t, a.policy("wang", Blocked))
	if h, err := a.outgoingPage("wang", ""); err == nil || !reflect.DeepEqual(h, History{}) {
		t.Fatal("listed mail to a blocked contact", h)
	}
}

func TestOutgoingChecksAndReviews(t *testing.T) {
	t.Run("file check", func(t *testing.T) {
		f := localChecks(t)
		sha := hash([]byte("revision"))
		id := f.ask(t, "核对原稿", sha).Message.ID
		_, err := f.b.queueDirect(t.Context(), f.a.self.Name, "", "通过", nil, id)
		must(t, err)
		deliver(t, f.y)
		assertCount := func(count int, latest string) {
			t.Helper()
			h, err := f.a.outgoingPage(f.b.self.Name, "")
			must(t, err)
			if len(h.Messages) != 1 || !h.Messages[0].LocalCheck || h.Messages[0].LinkedReplyCount == nil ||
				*h.Messages[0].LinkedReplyCount != count || h.Messages[0].LatestReplyID != latest || h.Messages[0].Verdict != "" {
				t.Fatal("ordinary mail masqueraded as a verdict", h)
			}
		}
		assertCount(0, "")
		r, err := f.b.writeCheck(t.Context(), f.code, "reply", id, checkInput{Text: "第 2 行缺字。", Verdict: "block", SHA256: sha})
		must(t, err)
		deliver(t, f.y)
		assertCount(1, r.Message.ID)
	})
	t.Run("formal answer", func(t *testing.T) {
		f := namedReviewPair(t)
		id := reviewMsg(t, f.a, "风险是什么？", "request", "--to", f.b.self.Name).entry.Message.ID
		deliver(t, f.x)
		reply := reviewMsg(t, f.b, "核对离线模式。", reviewByID("answer", f.a.self.Name, id)...)
		deliver(t, f.y)
		_, err := f.b.queueDirect(t.Context(), f.a.self.Name, "", "普通补充", nil, id)
		must(t, err)
		deliver(t, f.y)
		h, err := f.a.outgoingPage(f.b.self.Name, "")
		must(t, err)
		if len(h.Messages) != 1 || !h.Messages[0].ReviewQuestion || h.Messages[0].ReviewAnswerID != reply.entry.Message.ID ||
			h.Messages[0].LinkedReplyCount == nil || *h.Messages[0].LinkedReplyCount != 2 {
			t.Fatal("lost the formal review answer", h)
		}
	})
}

func TestOutgoingRequiresBoundChatAndPreservesQueue(t *testing.T) {
	target := identityChat(t)
	a, b := newOwned(t, "product"), newOwned(t, "editor")
	ownName(t, b, "编辑")
	e, err := a.queue("editor", "待发问题", nil)
	must(t, err)
	if _, err := a.outgoingPage("editor", ""); !errors.Is(err, errFollowIdentity) {
		t.Fatal("unbound chat could read outgoing mail", err)
	}
	must(t, target.saveIdentity(a))
	if _, err := b.outgoingPage("product", ""); !errors.Is(err, errChatConflict) {
		t.Fatal("conflicting chat could read outgoing mail", err)
	}
	path := a.file("outbox", e.Message.ID)
	before, err := os.ReadFile(path)
	must(t, err)
	var out bytes.Buffer
	must(t, a.liveProfileCommand(t.Context(), []string{"history", "编辑", "--outgoing"}, nil, &out))
	var h History
	must(t, json.Unmarshal(out.Bytes(), &h))
	if len(h.Messages) != 1 || h.Messages[0].State != "queued" || h.Messages[0].PendingDelivery == nil ||
		h.Messages[0].PendingDelivery.NextAction != "start_sender" || h.Messages[0].DisplayName != "编辑" || h.Messages[0].To != "editor" {
		t.Fatal("lost queued delivery or resolved the wrong alias", h)
	}
	after, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(before, after) || a.running() {
		t.Fatal("lookup changed the original queue or restarted the endpoint")
	}
	c := newOwned(t, "other")
	ownName(t, c, "编辑")
	out.Reset()
	if err := a.liveProfileCommand(t.Context(), []string{"history", "编辑", "--outgoing"}, nil, &out); !errors.Is(err, errAmbiguous) || out.Len() != 0 {
		t.Fatal("ambiguous contact disclosed a conversation", err)
	}
	if h, err := a.outgoingPage("other", e.Message.ID); !errors.Is(err, errSentCursor) || !reflect.DeepEqual(h, History{}) {
		t.Fatal("cursor crossed contacts with the same display name", h)
	}
	dir := filepath.Join(a.path, "inbox")
	must(t, os.Rename(dir, dir+".unavailable"))
	if h, err := a.outgoingPage("editor", ""); err == nil || !reflect.DeepEqual(h, History{}) {
		t.Fatal("unavailable inbox reported as zero linked replies", h)
	}
}

func TestOutgoingRejectsAmbiguousFilters(t *testing.T) {
	a, id := savedFileConversation(t)
	for _, args := range [][]string{
		{"history", "--outgoing"}, {"inbox", "wang", "--outgoing"}, {"history", "wang", "--outgoing", ""},
		{"history", "wang", "--outgoing", "--sent"}, {"history", "wang", "--outgoing", id, id},
		{"history", "wang", "--outgoing", randomID()}, {"history", "wang", "--outgoing", "../bad"},
	} {
		var out bytes.Buffer
		if err := a.liveProfileCommand(t.Context(), args, nil, &out); err == nil || out.Len() != 0 {
			t.Error("CLI accepted invalid outgoing query", args)
		}
	}
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	reject := func(tool string, args any) {
		t.Helper()
		var out History
		if err := invoke(t.Context(), client, tool, args, &out); err == nil || !reflect.DeepEqual(out, History{}) {
			t.Error("MCP accepted invalid outgoing query", tool, args)
		}
	}
	reject("inbox", map[string]any{"peer": "wang", "outgoing": true})
	reject("history", map[string]any{"outgoing": true})
	reject("history", json.RawMessage(`{"peer":"other","peer":"wang","outgoing":true}`))
	reject("history", json.RawMessage(`{"peer":"wang","outgoing":true,"outgoing":true}`))
	for _, bad := range []any{false, nil, 0, "", "true"} {
		reject("history", map[string]any{"peer": "wang", "outgoing": bad})
	}
	for _, bad := range []any{"", nil, randomID(), "../bad"} {
		reject("history", map[string]any{"peer": "wang", "outgoing": true, "before": bad})
	}
	for key, v := range map[string]any{"thread": id, "sent": true, "sent_id": id, "sent_files": true, "received": true, "received_files": true,
		"received_id": id, "replies_to": id, "reply_to": id, "after": id, "limit": 0, "wait_seconds": 0, "mine": false, "wake": false} {
		reject("history", map[string]any{"peer": "wang", "outgoing": true, key: v})
	}
}
