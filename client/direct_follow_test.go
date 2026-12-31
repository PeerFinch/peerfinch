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

func answeredDirect(t *testing.T) (*Profile, *Profile, string, string) {
	t.Helper()
	a, b := friends(t)
	x, y := replyPipe(t, a, b)
	q, err := a.queue("wang", "original private text", nil)
	must(t, err)
	deliver(t, x)
	r, err := b.queueDirect(t.Context(), "lin", "", "original private answer", nil, q.Message.ID)
	must(t, err)
	deliver(t, y)
	return a, b, q.Message.ID, r.Message.ID
}
func followQuestion(id string) SendInput {
	return SendInput{To: "@wang", FollowUpTo: messageRef(id), Text: "Which upload retry should we test first?"}
}

func TestDirectFollowBoundReplyOnce(t *testing.T) {
	f, chat, q, req := previewQuestion(t)
	a, b := f.a, f.b
	first, err := tryOnce(t.Context(), b, req)
	must(t, err)
	deliver(t, f.y)
	r := first.Message.ID
	in := followQuestion(r)
	in.To = "@" + b.self.Name
	if _, err = tryOnce(t.Context(), a, in); err == nil {
		t.Fatal("accepted the other chat's identity")
	}
	t.Setenv("CODEX_THREAD_ID", "")
	next, err := tryOnce(t.Context(), a, in)
	must(t, err)
	id := next.Message.ID
	h, err := a.directThread(t.Context(), b.self.Name, q, "")
	must(t, err)
	if h.ThreadCount != 3 || h.ThreadRoot != q {
		t.Fatal("missing queued question")
	}
	stored := false
	for _, m := range h.Messages {
		if m.ID == id {
			stored = m.FollowUpTo == r && m.ReplyTo == "" && m.State == "queued" && m.PendingDelivery != nil
		}
	}
	if !stored {
		t.Fatal("pending follow-up missing or mislabeled")
	}
	deliver(t, f.x)
	saved, ok := b.verifiedMail("inbox", id)
	if !ok || !reflect.DeepEqual(saved.Message, next.Message) || saved.Digest != next.Digest || saved.Message.ReplyTo != "" || saved.Message.Text != in.Text {
		t.Fatal("ordinary message changed in transit")
	}
	raw, err := os.ReadFile(b.file("inbox", id))
	must(t, err)
	for _, secret := range []string{q, r, "follow_up_to", req.Text} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("forwarded old context")
		}
	}
	page, _ := readCheckPreview(t, chat, id)
	if len(page.Messages) != 1 || !page.Messages[0].CanReplyOnce || page.Messages[0].ReplyTo != "" {
		t.Fatal("did not present a fresh question", page)
	}
	req.ReplyTo = messageRef(page.Messages[0].ReplyRef)
	req.Text = "Try a network timeout after the last byte."
	second, err := tryOnce(t.Context(), b, req)
	must(t, err)
	if _, err = tryOnce(t.Context(), b, req); !errors.Is(err, errOnceAnswered) {
		t.Fatal("allowed a duplicate", err)
	}
	deliver(t, f.y)
	for _, root := range []string{q, id} {
		h, err := b.directThread(t.Context(), a.self.Name, root, "")
		must(t, err)
		if h.ThreadRoot != root || h.ThreadCount != 2 {
			t.Fatal("leaked local edge to recipient", h)
		}
		for _, v := range h.Messages {
			if v.FollowUpTo != "" {
				t.Fatal("recipient saw a local follow-up")
			}
		}
	}
	t.Setenv("CODEX_THREAD_ID", "")
	reopened, err := namedProfile(a.self.Name)
	must(t, err)
	for _, seed := range []string{q, r, id, second.Message.ID} {
		h, err := reopened.directThread(t.Context(), b.self.Name, seed, "")
		must(t, err)
		if h.ThreadRoot != q || h.ThreadCount != 4 {
			t.Fatal("missing follow-up after restart", h)
		}
	}
	for parent, want := range map[string]string{q: r, id: second.Message.ID} {
		direct, err := a.repliesPage(t.Context(), b.self.Name, parent, "")
		must(t, err)
		if len(direct.Messages) != 1 || direct.Messages[0].ID != want || direct.Messages[0].ReplyTo != parent {
			t.Fatal("changed replies_to meaning", direct)
		}
	}
	t.Log("sender thread=4, recipient threads=2+2, queued question visible, reply_once accepted once")
}

func TestDirectFollowCLIAndMCPWait(t *testing.T) {
	a, b, q, r := answeredDirect(t)
	x, y := replyPipe(t, a, b)
	lock, err := a.endpointLock()
	must(t, err)
	defer lock.Close()
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	for n, transport := range []string{"CLI", "MCP"} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		in := followQuestion(r)
		in.WaitForReply = 2
		var out SendOutput
		done := make(chan error, 1)
		go func() {
			if transport == "MCP" {
				done <- invoke(ctx, client, "send", in, &out)
				return
			}
			var buf bytes.Buffer
			body, _ := json.Marshal(map[string]any{"text": in.Text, "follow_up_to": in.FollowUpTo, "wait_for_reply": 2})
			err := a.liveProfileCommand(ctx, []string{"send", in.To}, bytes.NewReader(body), &buf)
			if err == nil {
				err = json.Unmarshal(buf.Bytes(), &out)
			}
			done <- err
		}()
		var ids []string
		for len(ids) == 0 && ctx.Err() == nil {
			ids = names(filepath.Join(a.path, "outbox"))
			if len(ids) == 0 {
				time.Sleep(5 * time.Millisecond)
			}
		}
		if len(ids) != 1 {
			t.Fatal("not exactly one question queued", ids)
		}
		deliver(t, x)
		answer, err := b.queueDirect(ctx, "lin", "", "new answer", nil, ids[0])
		must(t, err)
		deliver(t, y)
		must(t, <-done)
		if out.ID != ids[0] || out.FollowUpTo != r || out.ReplyTo != "" || out.State != "delivered" || out.ReplyWait == nil || out.ReplyWait.State != "received" || out.ReplyWait.Reply == nil || out.ReplyWait.Reply.ID != answer.Message.ID || out.ReplyWait.Reply.ReplyTo != out.ID {
			t.Fatal("wrong receipt or answer", out)
		}
		var cli bytes.Buffer
		must(t, a.liveProfileCommand(ctx, []string{"history", "@wang", "--thread", q}, nil, &cli))
		var local, remote History
		must(t, json.Unmarshal(cli.Bytes(), &local))
		must(t, invoke(ctx, client, "history", map[string]any{"peer": "@wang", "thread": q}, &remote))
		if !reflect.DeepEqual(local, remote) || local.ThreadCount != 4+2*n || local.ThreadRoot != q || strings.Count(cli.String(), `"follow_up_to":`) != n+1 {
			t.Fatal("history disagrees", local, remote)
		}
		t.Logf("%s receipt=%s wait=%s local edge=true thread_count=%d CLI=MCP", transport, out.State, out.ReplyWait.State, local.ThreadCount)
		r = answer.Message.ID
	}
}

func TestDirectFollowStrictInputs(t *testing.T) {
	a, _, q, r := answeredDirect(t)
	client, err := probeClient(t.Context(), a)
	must(t, err)
	defer client.Close()
	reject := func(to, fields string) {
		t.Helper()
		var out bytes.Buffer
		if err := a.liveProfileCommand(t.Context(), []string{"send", to}, strings.NewReader("{"+fields+"}"), &out); err == nil || out.Len() != 0 {
			t.Fatal("CLI accepted invalid follow-up", to, fields)
		}
		args := json.RawMessage(`{"to":"` + to + `",` + fields + "}")
		if err := invoke(t.Context(), client, "send", args, &SendOutput{}); err == nil {
			t.Fatal("MCP accepted invalid follow-up", to, fields)
		}
	}
	valid := fmt.Sprintf(`"text":"New question","follow_up_to":%q`, r)
	for _, extra := range []string{`"files":[]`, `"files":null`, `"files":["missing"]`, `"reply_to":"` + r + `"`, `"reply_once":true`, `"reply_once":false`, `"wait_for_reply":0`, `"wait_for_reply":61`, `"wait_for_reply":null`, `"follow_up_to":"` + r + `"`, `"text":"duplicate"`, `"to":"@wang"`, `"unknown":1`} {
		reject("@wang", valid+","+extra)
	}
	for _, ref := range []string{`null`, `""`, `"ref:` + r + `"`, `"fake"`, `"` + randomID() + `"`, `"` + q + `"`, `3`, `[]`} {
		reject("@wang", `"text":"New","follow_up_to":`+ref)
	}
	for _, to := range []string{"wang", "@WANG", "@@wang", "@elsewhere", "@lin"} {
		reject(to, valid)
	}
	reject("@wang", `"follow_up_to":"`+r+`"`)
	reject("@wang", `"text":" ","follow_up_to":"`+r+`"`)
	reject("@wang", `"text":"New","FOLLOW_UP_TO":"`+r+`"`)
	if len(names(filepath.Join(a.path, "sent"))) != 1 || len(names(filepath.Join(a.path, "outbox"))) != 0 {
		t.Fatal("invalid request silently queued mail")
	}
}

func TestDirectFollowRejectsUnverifiedPairs(t *testing.T) {
	cases := []string{"missing question", "missing answer", "duplicate question", "duplicate answer", "question tamper", "answer tamper", "question file", "answer file", "question pending", "question cancelled", "not a question", "not an answer", "approval", "both", "blocked", "new key", "different contact", "historical", "group", "named review", "foreground", "handoff", "check", "no replies"}
	for _, kind := range cases {
		t.Run(kind, func(t *testing.T) {
			a, _, q, r := answeredDirect(t)
			question, ok := a.verifiedMail("sent", q)
			if !ok {
				t.Fatal("missing fixture")
			}
			answer, ok := a.verifiedMail("inbox", r)
			if !ok {
				t.Fatal("missing fixture")
			}
			in := followQuestion(r)
			file := []Attachment{{Name: "f.txt", Bytes: []byte("synthetic")}}
			switch kind {
			case "missing question":
				must(t, os.Remove(a.file("sent", q)))
			case "missing answer":
				must(t, os.Remove(a.file("inbox", r)))
			case "duplicate question":
				must(t, writeJSON(a.file("inbox", q), question))
			case "duplicate answer":
				must(t, writeJSON(a.file("sent", r), answer))
			case "question tamper":
				question.Message.Text = "tampered"
				must(t, writeJSON(a.file("sent", q), question))
			case "answer tamper":
				answer.Message.Text = "tampered"
				must(t, writeJSON(a.file("inbox", r), answer))
			case "question file":
				question.Message.Files = file
				storePageEntry(t, a, "sent", question)
			case "answer file":
				answer.Message.Files = file
				storePageEntry(t, a, "inbox", answer)
			case "question pending":
				question.State = "awaiting_receipt"
				storePageEntry(t, a, "sent", question)
			case "question cancelled":
				must(t, writeJSON(a.file("cancelled", q), true))
			case "not a question":
				question.Message.ReplyTo = randomID()
				storePageEntry(t, a, "sent", question)
			case "not an answer":
				answer.Message.ReplyTo = ""
				storePageEntry(t, a, "inbox", answer)
			case "approval":
				must(t, a.policy("wang", Send))
			case "both":
				must(t, a.policy("wang", Both))
			case "blocked":
				must(t, a.policy("wang", Blocked))
			case "new key":
				must(t, writeJSON(a.file("contacts", "wang"), Contact{cloudCard(t, "wang"), Free}))
			case "different contact":
				must(t, a.add(cloudCard(t, "elsewhere")))
				in.To = "@elsewhere"
			case "historical":
				answer.Historical = true
				storePageEntry(t, a, "inbox", answer)
			case "group":
				answer.Message.Text = groupPrefix + "invalid"
				storePageEntry(t, a, "inbox", answer)
			case "named review":
				question.Message.NamedReview = true
				storePageEntry(t, a, "sent", question)
			case "foreground":
				answer.Foreground = true
				storePageEntry(t, a, "inbox", answer)
			case "handoff":
				question.Handoff = &laterHeader{}
				storePageEntry(t, a, "sent", question)
			case "check":
				question.Message.Check = &checkBinding{}
				storePageEntry(t, a, "sent", question)
			case "no replies":
				answer.Replies = false
				storePageEntry(t, a, "inbox", answer)
			}
			before := len(names(filepath.Join(a.path, "sent")))
			if _, err := tryOnce(t.Context(), a, in); err == nil {
				t.Fatal("queued from untrusted record")
			}
			if len(names(filepath.Join(a.path, "sent"))) != before || len(names(filepath.Join(a.path, "outbox"))) != 0 || len(names(filepath.Join(a.path, "pending"))) != 0 {
				t.Fatal("failed validation wrote a send or approval")
			}
		})
	}
}

func TestDirectFollowWriteAndReadFailures(t *testing.T) {
	for _, kind := range []string{"edge publication", "outbox publication", "unpublished edge", "corrupt edge", "changed answer", "removed answer", "orphaned queue", "scope collision"} {
		t.Run(kind, func(t *testing.T) {
			a, b, q, r := answeredDirect(t)
			pin := hash(b.card().Key)
			dir := a.followLinkDir(pin)
			switch kind {
			case "edge publication":
				must(t, os.WriteFile(dir, []byte("not a directory"), 0600))
			case "outbox publication":
				must(t, os.Rename(filepath.Join(a.path, "outbox"), filepath.Join(a.path, "unavailable-outbox")))
			case "unpublished edge":
				must(t, os.Mkdir(dir, 0700))
				must(t, writeJSON(filepath.Join(dir, randomID()+"-"+r+"-"+q+".json"), hash([]byte("interrupted"))))
				h, err := a.directThread(t.Context(), "wang", q, "")
				must(t, err)
				if h.ThreadCount != 2 {
					t.Fatal("phantom question")
				}
				return
			}
			next, err := tryOnce(t.Context(), a, followQuestion(r))
			if kind == "edge publication" || kind == "outbox publication" {
				if err == nil || len(names(filepath.Join(a.path, "sent"))) != 1 || len(names(filepath.Join(a.path, "outbox"))) != 0 || len(names(dir)) != 0 {
					t.Fatal("failed publication left partial records", err)
				}
				return
			}
			must(t, err)
			child := next.Message.ID
			path := filepath.Join(dir, child+"-"+r+"-"+q+".json")
			raw, err := os.ReadFile(path)
			must(t, err)
			if len(raw) != 66 || bytes.Contains(raw, []byte(next.Message.Text)) {
				t.Fatal("unexpected proof")
			}
			switch kind {
			case "corrupt edge":
				must(t, os.WriteFile(path, raw[:6], 0600))
			case "changed answer":
				e, _ := a.verifiedMail("inbox", r)
				e.Message.Text = "different answer"
				storePageEntry(t, a, "inbox", e)
			case "removed answer":
				must(t, os.Remove(a.file("inbox", r)))
			case "scope collision":
				must(t, writeJSON(filepath.Join(dir, child+"-"+randomID()+"-"+q+".json"), randomID()))
			case "orphaned queue":
				must(t, os.Remove(a.file("outbox", child)))
				h, err := a.directThread(t.Context(), "wang", q, "")
				must(t, err)
				for _, m := range h.Messages {
					if m.ID == child && m.State == "interrupted" && m.FollowUpTo == r {
						return
					}
				}
				t.Fatal("lost interrupted delivery")
			}
			for _, seed := range []string{q, child} {
				h, err := a.directThread(t.Context(), "wang", seed, "")
				if !errors.Is(err, errThreadLookup) || len(h.Messages) != 0 || h.ThreadRoot != "" {
					t.Fatal("exposed an unverified chain", seed, h, err)
				}
			}
			// A damaged local edge cannot break ordinary receipt lookup.
			h, err := a.sentHistory("wang", child)
			must(t, err)
			if len(h.Messages) != 1 || h.Messages[0].ReplyTo != "" {
				t.Fatal("changed receipt shape")
			}
		})
	}
}

func TestDirectFollowApprovalAfterQueue(t *testing.T) {
	a, b, q, r := answeredDirect(t)
	x, _ := replyPipe(t, a, b)
	next, err := tryOnce(t.Context(), a, followQuestion(r))
	must(t, err)
	must(t, a.policy("wang", Send))
	deliver(t, x)
	must(t, a.policy("wang", Free))
	deliver(t, x)
	if b.regularMessage("inbox", next.Message.ID) {
		t.Fatal("pending approval bypassed")
	}
	h, err := a.directThread(t.Context(), "wang", q, "")
	must(t, err)
	waiting := false
	for _, m := range h.Messages {
		if m.ID == next.Message.ID {
			waiting = m.FollowUpTo == r && m.State == "awaiting_owner"
		}
	}
	if !waiting {
		t.Fatal("lost pending decision")
	}
	must(t, a.decide(next.Message.ID, "approve"))
	deliver(t, x)
	e, ok := a.verifiedMail("sent", next.Message.ID)
	if !ok || e.State != "delivered" || !b.regularMessage("inbox", next.Message.ID) {
		t.Fatal("did not retain normal delivery authorization")
	}
}

func TestDirectFollowPagesAndSiblings(t *testing.T) {
	a, b, q, r := answeredDirect(t)
	x, y := replyPipe(t, a, b)
	other, err := a.queue("wang", "original private text", nil)
	must(t, err)
	deliver(t, x)
	otherReply, err := b.queueDirect(t.Context(), "lin", "", "original private answer", nil, other.Message.ID)
	must(t, err)
	deliver(t, y)
	unrelated, err := tryOnce(t.Context(), a, followQuestion(otherReply.Message.ID))
	must(t, err)
	deliver(t, x)
	dir := a.followLinkDir(hash(b.card().Key))
	must(t, os.WriteFile(filepath.Join(dir, unrelated.Message.ID+"-"+otherReply.Message.ID+"-"+other.Message.ID+".json"), []byte("damaged"), 0600))
	// Equal timestamps on this page must not repeat or hide sibling questions.
	question, _ := a.verifiedMail("sent", q)
	answer, _ := a.verifiedMail("inbox", r)
	for i := 1; i <= 22; i++ {
		e := Entry{PeerFingerprint: hash(b.card().Key), State: "delivered", Replies: true, Message: Message{ID: fmt.Sprintf("%032x", i), From: "lin", To: "wang", Created: 100, Text: "same follow-up"}}
		id := storePageEntry(t, a, "sent", e)
		saved, ok := a.verifiedMail("sent", id)
		if !ok {
			t.Fatal("invalid sibling")
		}
		_, err = a.saveFollowLink(saved, followOrigin{r, q, answer.Digest, question.Digest})
		must(t, err)
	}
	first, err := a.directThread(t.Context(), "wang", q, "")
	must(t, err)
	if first.ThreadCount != 24 || len(first.Messages) != 20 || first.NextBefore == "" {
		t.Fatal("wrong first page")
	}
	if _, err = a.directThread(t.Context(), "wang", r, first.NextBefore); !errors.Is(err, errThreadCursor) {
		t.Fatal("accepted cross-seed cursor")
	}
	second, err := a.directThread(t.Context(), "wang", q, first.NextBefore)
	must(t, err)
	if second.NextBefore != "" || len(second.Messages) != 4 {
		t.Fatal("wrong last page")
	}
	seen := map[string]bool{}
	for _, v := range append(first.Messages, second.Messages...) {
		if seen[v.ID] || v.ID != q && v.ID != r && (v.FollowUpTo != r || v.ReplyTo != "") {
			t.Fatal("crossed a branch or duplicated a question")
		}
		seen[v.ID] = true
	}
	if _, err = a.directThread(t.Context(), "wang", other.Message.ID, ""); !errors.Is(err, errThreadLookup) {
		t.Fatal("accepted damaged proof")
	}
	// A broken proof outside the requested page still invalidates the count.
	stale := second.Messages[0]
	must(t, os.WriteFile(filepath.Join(dir, stale.ID+"-"+r+"-"+q+".json"), []byte("bad"), 0600))
	if _, err = a.directThread(t.Context(), "wang", q, ""); !errors.Is(err, errThreadLookup) {
		t.Fatal("reported count from damaged off-page link")
	}
}

func TestDirectFollowRevalidatesPolicyAndReview(t *testing.T) {
	a, b, _, r := answeredDirect(t)
	lock, err := a.profileLock(".contacts.lock")
	must(t, err)
	done := make(chan error, 1)
	go func() { _, err := tryOnce(t.Context(), a, followQuestion(r)); done <- err }()
	must(t, writeJSON(a.file("contacts", "wang"), Contact{b.card(), Send}))
	must(t, lock.Close())
	if err := <-done; err == nil || len(names(filepath.Join(a.path, "sent"))) != 1 {
		t.Fatal("queued after an approval change")
	}
	f, _, q, req := previewQuestion(t)
	answer, err := tryOnce(t.Context(), f.b, req)
	must(t, err)
	deliver(t, f.y)
	t.Setenv("CODEX_THREAD_ID", "")
	in := followQuestion(answer.Message.ID)
	in.To = "@" + f.b.self.Name
	dir := filepath.Join(f.a.owner, reviewMailDir)
	must(t, os.MkdirAll(dir, 0700))
	for _, id := range []string{q, answer.Message.ID} {
		path := filepath.Join(dir, id)
		must(t, os.WriteFile(path, []byte("damaged"), 0600))
		if _, err := tryOnce(t.Context(), f.a, in); err == nil {
			t.Fatal("treated a damaged review marker as ordinary mail")
		}
		must(t, os.Remove(path))
	}
}

func TestDirectFollowMissingPublishedChild(t *testing.T) {
	useHome(t)
	a, b, q, r := answeredDirect(t)
	x, y := replyPipe(t, a, b)
	next, err := tryOnce(t.Context(), a, followQuestion(r))
	must(t, err)
	deliver(t, x)
	answer, err := b.queueDirect(t.Context(), "lin", "", "second answer", nil, next.Message.ID)
	must(t, err)
	deliver(t, y)
	for _, seed := range []string{q, r, next.Message.ID, answer.Message.ID} {
		h, err := a.directThread(t.Context(), "wang", seed, "")
		must(t, err)
		if h.ThreadCount != 4 || h.ThreadRoot != q {
			t.Fatal("invalid fixture")
		}
	}
	// A surviving linked answer distinguishes this from an interrupted
	// pre-publication link that never had a message or receipt.
	must(t, os.Remove(a.file("sent", next.Message.ID)))
	for _, seed := range []string{q, r, answer.Message.ID} {
		h, err := a.directThread(t.Context(), "wang", seed, "")
		if !errors.Is(err, errThreadLookup) || len(h.Messages) != 0 || h.ThreadCount != 0 {
			t.Errorf("a missing middle question yielded %d messages from an incomplete chain (err=%v)", h.ThreadCount, err)
		}
	}
}
