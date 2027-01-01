package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func replyPipe(t *testing.T, a, b *Profile) (*transfer, *transfer) {
	t.Helper()
	x, y := pipe(t, a, b, false)
	x.replies, y.replies = true, true
	return x, y
}

func TestDirectReplyLookup(t *testing.T) {
	a, b := friends(t)
	x, y := replyPipe(t, a, b)
	send := func(p *Profile, link *transfer, text, replyTo string) string {
		t.Helper()
		e, err := p.queueDirect(t.Context(), link.peer.Name, "", text, nil, replyTo)
		must(t, err)
		deliver(t, link)
		return e.Message.ID
	}
	q1 := send(a, x, "When should we retry?", "")
	q2 := send(a, x, "How long should we cache?", "")
	send(b, y, "The calendar is ready.\n[review:"+q1+"]", "")
	r2 := send(b, y, "One minute", q2)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := a.awaitInbox(ctx, "wang", false, "", q1, 3); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("accepted unrelated mail or ignored cancellation", err)
	}
	r1 := send(b, y, "In one second", q1)
	for _, row := range []struct{ q, r string }{{q2, r2}, {q1, r1}, {q2, r2}} {
		var out bytes.Buffer
		must(t, a.waitCommand(t.Context(), []string{"@wang", "1", "--reply-to", row.q}, &out))
		var h History
		must(t, json.Unmarshal(out.Bytes(), &h))
		if len(h.Messages) != 1 || h.Messages[0].ID != row.r || h.Messages[0].ReplyTo != row.q || !h.Messages[0].Replies || h.Messages[0].Notice == "" {
			t.Fatalf("incorrect result for %s: %+v", row.q, h)
		}
	}
	for _, p := range []*Profile{a, b} {
		rows := p.log("", 20, false)
		if len(rows) != 5 {
			t.Fatal("query consumed or duplicated mail", len(rows))
		}
		for _, r := range rows {
			if r.ReplyTo != map[string]string{r2: q2, r1: q1}[r.ID] {
				t.Fatal("lost reply in history", r)
			}
		}
	}
	must(t, a.policy("wang", Blocked))
	if _, err := a.awaitInbox(t.Context(), "wang", false, "", q1, 1); err == nil {
		t.Fatal("used blocked contact")
	}
}

func TestDirectReplyPreviewAndPolicy(t *testing.T) {
	a, b := friends(t)
	x, y := replyPipe(t, a, b)
	q, err := a.queue("wang", "Is it ready? ref:"+randomID(), nil)
	must(t, err)
	deliver(t, x)
	show := func(p *Profile, id, names string, bound bool) previewItem {
		t.Helper()
		page, _, err := p.previewPage(alertOptions{Names: names, Preview: "text"}, []string{id}, bound)
		must(t, err)
		if len(page.Messages) != 1 {
			t.Fatal("missing preview", page)
		}
		return page.Messages[0]
	}
	for _, item := range []previewItem{show(b, q.Message.ID, "off", true), show(b, q.Message.ID, "on", false)} {
		if item.ReplyRef != "" || item.ReplyTo != "" || item.ReplyPolicy != "" {
			t.Fatal("display-only preview created a reply", item)
		}
	}
	must(t, b.policy("lin", Send))
	item := show(b, q.Message.ID, "on", true)
	raw, err := json.Marshal(item)
	must(t, err)
	if item.ReplyPolicy != "review" || !strings.HasPrefix(item.ReplyRef, "ref:") || bytes.Contains(raw, []byte(q.Message.ID)) {
		t.Fatal("wrong preview", item)
	}
	r, err := b.queueDirect(t.Context(), "lin", "", "Ready", nil, item.ReplyRef)
	must(t, err)
	if r.State != "awaiting_owner" || r.Message.ReplyTo != q.Message.ID {
		t.Fatal("reply bypassed policy", r)
	}
	deliver(t, y)
	if len(a.log("", 10, true)) != 0 {
		t.Fatal("unapproved reply arrived")
	}
	must(t, b.decide(r.Message.ID, "approve"))
	deliver(t, y)
	if got := show(a, r.Message.ID, "on", true); got.ReplyTo != q.Message.ID || got.Text != "Ready" {
		t.Fatal("preview lost answer", got)
	}
	if show(a, r.Message.ID, "off", true).ReplyTo != "" {
		t.Fatal("anonymous preview exposed association")
	}
	must(t, os.Remove(a.file("sent", q.Message.ID)))
	if got := show(a, r.Message.ID, "on", true); got.ReplyTo != "" || got.Text != "Ready" {
		t.Fatal("orphan reply attributed or lost", got)
	}
}

func TestDirectReplyRejectsWrongContext(t *testing.T) {
	a, b := friends(t)
	c, err := initProfile(t.TempDir(), "other")
	must(t, err)
	must(t, b.add(c.card()))
	q := post(t, a, b, "Question", false)
	ref := b.previewRef(hash(a.card().Key), q.Message.ID)
	for _, tc := range []struct{ to, id string }{{"other", q.Message.ID}, {"other", ref}, {"lin", "ref:bad"}, {"lin", randomID()}, {"lin", "../invalid"}} {
		if _, err := b.queueDirect(t.Context(), tc.to, "", "no", nil, tc.id); !errors.Is(err, errReplyTarget) {
			t.Fatal("accepted wrong parent", tc, err)
		}
	}
	for _, body := range []string{"null", "4", "true", "[]", "\"\""} {
		if err := b.liveProfileCommand(t.Context(), []string{"send", "lin"}, strings.NewReader(`{"text":"no","reply_to":`+body+"}"), io.Discard); err == nil {
			t.Fatal("silently downgraded an invalid reply", body)
		}
	}
	var original Entry
	must(t, readJSON(b.file("inbox", q.Message.ID), &original))
	for _, edit := range []func(*Entry){
		func(e *Entry) { e.PeerFingerprint = hash(c.card().Key) },
		func(e *Entry) { e.Message.From = "other" },
		func(e *Entry) { e.Message.To = "other" },
		func(e *Entry) { e.Message.Text = groupPrefix + "reserved" },
		func(e *Entry) { e.State = "awaiting_owner" },
		func(e *Entry) { e.Historical = true },
	} {
		modified := original
		edit(&modified)
		must(t, writeJSON(b.file("inbox", q.Message.ID), modified))
		if _, err := b.queueDirect(t.Context(), "lin", "", "no", nil, ref); !errors.Is(err, errReplyTarget) {
			t.Fatal("accepted wrong conversation", err)
		}
	}
	if len(names(filepath.Join(b.path, "sent"))) != 0 {
		t.Fatal("rejected replies created sent records")
	}
	for _, a := range [][]string{{"--mine", "1", "--reply-to", q.Message.ID}, {"lin", "1", "--reply-to", ""}, {"lin", "1", "--reply-to", "../invalid"}, {"lin", "3", "--reply-to", q.Message.ID}} {
		if err := b.waitCommand(t.Context(), a, io.Discard); err == nil {
			t.Fatal("bad reply filter accepted", a)
		}
	}
}

func TestDirectReplyMCP(t *testing.T) {
	a, b := friends(t)
	x, y := replyPipe(t, a, b)
	left, err := probeClient(t.Context(), a)
	must(t, err)
	defer left.Close()
	right, err := probeClient(t.Context(), b)
	must(t, err)
	defer right.Close()
	var q, r SendOutput
	must(t, invoke(t.Context(), left, "send", SendInput{To: "wang", Text: "Test?"}, &q))
	deliver(t, x)
	must(t, invoke(t.Context(), right, "send", SendInput{To: "lin", Text: "Test the restart", ReplyTo: messageRef(q.ID)}, &r))
	deliver(t, y)
	var h History
	must(t, invoke(t.Context(), left, "inbox", Filter{Peer: "@wang", WaitSeconds: 1, ReplyTo: messageRef(q.ID)}, &h))
	if r.ReplyTo != q.ID || len(h.Messages) != 1 || h.Messages[0].ID != r.ID || h.Messages[0].ReplyTo != q.ID {
		t.Fatal("MCP reply mismatch", r, h)
	}
	for _, bad := range []Filter{{ReplyTo: messageRef(q.ID)}, {Peer: "wang", ReplyTo: messageRef(r.ID), WaitSeconds: 1}, {Peer: "wang", ReplyTo: messageRef(q.ID), WaitSeconds: 1, After: r.ID}, {Peer: "wang", ReplyTo: messageRef(q.ID), WaitSeconds: 1, Wake: true}} {
		if invoke(t.Context(), left, "inbox", bad, &h) == nil {
			t.Fatal("invalid MCP wait", bad)
		}
	}
	for _, arg := range []any{"", nil, false, 42} {
		if invoke(t.Context(), left, "inbox", map[string]any{"peer": "wang", "wait_seconds": 1, "reply_to": arg}, &h) == nil {
			t.Fatal("invalid reference exposed an unrelated arrival", arg)
		}
		if invoke(t.Context(), right, "send", map[string]any{"to": "lin", "text": "Duplicate", "reply_to": arg}, &r) == nil {
			t.Fatal("invalid reference queued an unlinked answer", arg)
		}
	}
	if len(b.log("lin", 20, false)) != 2 {
		t.Fatal("invalid send created a new record")
	}
	if invoke(t.Context(), left, "history", Filter{Peer: "wang", ReplyTo: messageRef(q.ID), WaitSeconds: 1}, &h) == nil {
		t.Fatal("history silently ignored a wait")
	}
}

func TestHistoryDistinguishesTheSpeakerFromTheContact(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "lin"), newOwned(t, "wang")
	ownName(t, a, "文档助手")
	ownName(t, b, "体验复核")
	namePeer(t, a, "wang", "同事", "交付复核")
	x, y := replyPipe(t, a, b)
	q, err := a.queue("wang", "Check delivery?", nil)
	must(t, err)
	deliver(t, x)
	_, err = b.queueDirect(t.Context(), "lin", "", "Done", nil, q.Message.ID)
	must(t, err)
	deliver(t, y)
	for _, tc := range []struct {
		p                    *Profile
		peer, local, contact string
	}{{a, "wang", "文档助手", "同事 · 交付复核"}, {b, "lin", "体验复核", "文档助手"}} {
		rows := tc.p.log(tc.peer, 20, false)
		if len(rows) != 2 {
			t.Fatal(rows)
		}
		for _, r := range rows {
			expected, dir := tc.contact, "incoming"
			if r.From == tc.p.self.Name {
				expected, dir = tc.local, "outgoing"
			}
			if r.SenderName != expected || r.Direction != dir || r.DisplayName != tc.contact {
				t.Fatalf("speaker confused with contact: %+v", r)
			}
		}
	}
	h, err := a.awaitInbox(t.Context(), "wang", false, "", q.Message.ID, 1)
	must(t, err)
	if len(h.Messages) != 1 || h.Messages[0].SenderName != "同事 · 交付复核" || h.Messages[0].Direction != "incoming" {
		t.Fatal(h)
	}
}

func TestSentHistoryBeyondRecentMail(t *testing.T) {
	a, b := friends(t)
	c, err := initProfile(t.TempDir(), "other")
	must(t, err)
	must(t, a.add(c.card()))
	x, _ := replyPipe(t, a, b)
	must(t, os.WriteFile(filepath.Join(a.path, "share", "brief.txt"), []byte("draft"), 0600))
	q, err := a.queue("wang", "private comment", []string{"brief.txt"})
	must(t, err)
	id := q.Message.ID
	h, err := a.sentHistory("wang", id)
	must(t, err)
	if len(h.Messages) != 1 || h.Messages[0].State != "queued" {
		t.Fatal("expected an offline copy", h)
	}
	deliver(t, x)
	for range 51 {
		_, err = a.queue("wang", "Newer", nil)
		must(t, err)
	}
	a, err = openProfile(a.path)
	must(t, err)
	recent := a.log("wang", 50, false)
	if len(recent) != 50 || recent[0].ID == id {
		t.Fatal("expected the original file outside the recent window")
	}
	check := func(h History) {
		t.Helper()
		if len(h.Messages) != 1 {
			t.Fatal("expected one matching sent message")
		}
		m := h.Messages[0]
		if m.ID != id || m.State != "delivered" || m.Direction != "outgoing" || !m.Replies || len(m.Files) != 1 ||
			m.Files[0].Name != "brief.txt" || m.Files[0].SHA256 != hash([]byte("draft")) {
			t.Fatal("wrong receipt", m)
		}
	}
	var out bytes.Buffer
	must(t, a.liveProfileCommand(t.Context(), []string{"history", "@wang", id}, nil, &out))
	must(t, json.Unmarshal(out.Bytes(), &h))
	check(h)
	left, err := probeClient(t.Context(), a)
	must(t, err)
	defer left.Close()
	out.Reset()
	must(t, a.liveProfileCommand(t.Context(), []string{"history", "wang", "--sent-files"}, nil, &out))
	must(t, json.Unmarshal(out.Bytes(), &h))
	check(h)
	if h.Messages[0].Text != "" || strings.Contains(out.String(), "private comment") {
		t.Fatal("file query exposed message text")
	}
	var files History
	must(t, invoke(t.Context(), left, "history", map[string]any{"peer": "wang", "sent_files": true}, &files))
	check(files)
	if files.Messages[0].Text != "" {
		t.Fatal("MCP file query exposed message text")
	}
	args := map[string]any{"peer": "wang", "sent_id": id}
	h = History{}
	must(t, invoke(t.Context(), left, "history", args, &h))
	if !strings.HasPrefix(h.Source, Notice) || !strings.Contains(h.Source, "--replies-to SENT_ID") || !strings.Contains(h.Source, "replies_to") {
		t.Fatal("an exact receipt must explain where to look for linked replies", h.Source)
	}
	check(h)
	for _, bad := range []map[string]any{
		{"sent_files": true}, {"peer": "wang", "sent_id": id, "sent_files": true},
		{"peer": "other", "sent_id": id}, {"sent_id": id}, {"peer": "wang", "sent_id": ""},
		{"peer": "wang", "sent_id": nil}, {"peer": "wang", "sent_id": id, "limit": 1},
		{"peer": "wang", "sent_id": id, "reply_to": id, "wait_seconds": 1},
	} {
		if invoke(t.Context(), left, "history", bad, &h) == nil {
			t.Fatal("silently ignored bad sent_id filter", bad)
		}
	}
	if invoke(t.Context(), left, "inbox", args, &h) == nil {
		t.Fatal("inbox accepted outgoing receipt")
	}
	if _, err = b.sentHistory("lin", id); !errors.Is(err, errSentLookup) {
		t.Fatal("accepted an incoming ID")
	}
	if len(names(filepath.Join(a.path, "outbox"))) != 51 || len(names(filepath.Join(b.path, "inbox"))) != 1 {
		t.Fatal("receipt changed saved mail")
	}
	must(t, a.policy("wang", Blocked))
	if _, err = a.sentHistory("wang", id); !errors.Is(err, errSentLookup) {
		t.Fatal("ignored blocked contact")
	}
}

func TestReplyRequiresCompatibleStandaloneReceiver(t *testing.T) {
	a, b := friends(t)
	q := post(t, a, b, "Review?", false)
	lock, err := b.endpointLock()
	must(t, err)
	defer lock.Close()
	if _, err = b.queueDirect(t.Context(), "lin", "", "Answer", nil, q.Message.ID); !errors.Is(err, errReplyReceiver) {
		t.Fatal("queued an unreadable reply on a legacy receiver", err)
	}
	clear := b.markVersion()
	defer clear()
	_, err = b.queueDirect(t.Context(), "lin", "", "Answer", nil, q.Message.ID)
	must(t, err)
}

func TestSentFilesScopesResultsAndPreservesRevisions(t *testing.T) {
	a, b := friends(t)
	c, err := initProfile(t.TempDir(), "other")
	must(t, err)
	must(t, a.add(c.card()))
	must(t, os.WriteFile(filepath.Join(b.path, "share", "plan.txt"), []byte("incoming"), 0600))
	_, err = b.queue("lin", "", []string{"plan.txt"})
	must(t, err)
	_, y := replyPipe(t, a, b)
	deliver(t, y)
	path := filepath.Join(a.path, "share", "plan.txt")
	seen := make(map[string]FileView)
	for count := 1; count <= 22; count++ {
		data := bytes.Repeat([]byte("p"), count*500)
		must(t, os.WriteFile(path, data, 0600))
		e, err := a.queue("wang", "internal context", []string{"plan.txt"})
		must(t, err)
		seen[e.Message.ID] = FileView{"plan.txt", int64(len(data)), hash(data)}
	}
	_, err = a.queue("other", "elsewhere", []string{"plan.txt"})
	must(t, err)
	check := func(h History, n int) {
		t.Helper()
		if len(h.Messages) != n {
			t.Fatal("wrong number of transfers", len(h.Messages))
		}
		for i, item := range h.Messages {
			if item.Text != "" || item.Direction != "outgoing" || item.State != "queued" || item.To != "wang" ||
				item.LinkedReplyCount != nil || len(item.Files) != 1 || item.Files[0] != seen[item.ID] {
				t.Fatal("merged revisions, wrong sender or invalid metadata", item)
			}
			if i > 0 && h.Messages[i-1].Created > item.Created {
				t.Fatal("file receipts out of order")
			}
			delete(seen, item.ID)
		}
	}
	h, err := a.sentFiles("wang")
	must(t, err)
	check(h, 20)
	if h.NextBefore != h.Messages[0].ID {
		t.Fatal("missing cursor for older revisions")
	}

	// Resume after restarting, even if a newer transfer arrived in between.
	a, err = openProfile(a.path)
	must(t, err)
	_, err = a.queue("wang", "new revision", []string{"plan.txt"})
	must(t, err)
	var out bytes.Buffer
	must(t, a.liveProfileCommand(t.Context(), []string{"history", "@wang", "--sent-files", h.NextBefore}, nil, &out))
	var older, remote History
	must(t, json.Unmarshal(out.Bytes(), &older))
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	must(t, invoke(t.Context(), client, "history", map[string]any{"peer": "wang", "sent_files": true, "before": h.NextBefore}, &remote))
	check(older, 2)
	if !reflect.DeepEqual(older, remote) || older.NextBefore != "" || len(seen) != 0 || strings.Contains(out.String(), "internal context") {
		t.Fatal("older revisions differ, leaked comments or retained a stale cursor")
	}
	must(t, a.policy("wang", Blocked))
	if _, err = a.sentFiles("wang"); !errors.Is(err, errSentLookup) {
		t.Fatal("ignored blocked contact")
	}
}

func TestExpiredReplyReceiptPointsBackToQuestion(t *testing.T) {
	for _, kind := range []string{"ordinary", "review"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := namedReviewPair(t)
				a, b := f.a, f.b
				must(t, b.policy(a.self.Name, Send))
				var qid, rid string
				if kind == "review" {
					qid = reviewMsg(t, a, "Original question", "request", "--to", b.self.Name).entry.Message.ID
					deliver(t, f.x)
					rid = reviewMsg(t, b, "Reply", reviewByID("answer", a.self.Name, qid)...).entry.Message.ID
				} else {
					q, err := a.queue(b.self.Name, "Original question", nil)
					must(t, err)
					deliver(t, f.x)
					qid = q.Message.ID
					r, err := b.queueDirect(t.Context(), a.self.Name, "", "Reply", nil, qid)
					must(t, err)
					rid = r.Message.ID
					must(t, b.decide(rid, "approve"))
				}
				h, err := b.sentHistory(a.self.Name, rid)
				must(t, err)
				if !strings.Contains(h.Source, "--replies-to SENT_ID") {
					t.Fatal("changed a live receipt")
				}
				time.Sleep(24 * time.Hour)
				before := taskHistoryDisk(t, b)
				h, err = b.sentHistory(a.self.Name, rid)
				must(t, err)
				if len(h.Messages) != 1 || h.Messages[0].State != "expired" || h.Messages[0].ReplyTo != qid ||
					strings.Contains(h.Source, "--replies-to") || !strings.Contains(h.Source, "--thread SENT_ID") ||
					!strings.Contains(h.Source, "Do not approve or resend") || !strings.Contains(h.Source, "formal reviews") {
					t.Errorf("wrong guidance for expired reply: %s", h.Source)
				}
				thread, err := b.directThread(t.Context(), a.self.Name, rid, "")
				must(t, err)
				if thread.ThreadRoot != qid || thread.ThreadCount != 2 || !reflect.DeepEqual(before, taskHistoryDisk(t, b)) {
					t.Fatal("lookup missed the question or changed mail")
				}
				must(t, os.Remove(b.file("inbox", qid)))
				h, err = b.sentHistory(a.self.Name, rid)
				must(t, err)
				if h.Messages[0].ReplyTo != "" || strings.Contains(h.Source, "--thread") {
					t.Fatal("unexpected thread guidance without a verified parent")
				}
			})
		})
	}
}
