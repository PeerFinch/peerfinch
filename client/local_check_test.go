package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type checkFixture struct {
	a, b *Profile
	x, y *transfer
	code string
}

func localChecks(t *testing.T) checkFixture {
	t.Helper()
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	code := randomID()
	a, err := enrollChat(t.Context(), code, "A", "")
	must(t, err)
	b, err := enrollChat(t.Context(), code, "B", "")
	must(t, err)
	for _, p := range []*Profile{a, b} {
		lock, err := p.endpointLock()
		must(t, err)
		t.Cleanup(func() { lock.Close() })
		t.Cleanup(p.markVersion())
	}
	ca, err := a.get(b.self.Name)
	must(t, err)
	cb, err := b.get(a.self.Name)
	must(t, err)
	features := linkFeatures{replies: true, checks: true}
	x := features.stream(a, ca, "local", nil)
	y := features.stream(b, cb, "local", nil)
	x.send, y.send = y.receive, x.receive
	return checkFixture{a, b, &x, &y, code}
}
func (f checkFixture) ask(t *testing.T, text, sha string) Entry {
	t.Helper()
	e, err := f.a.writeCheck(t.Context(), f.code, "ask", "", checkInput{Text: text, SHA256: sha})
	must(t, err)
	deliver(t, f.x)
	return e.Entry
}

func TestLocalCheckReviewAndCancellation(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	ctx := t.Context()
	sha := hash([]byte("sample file"))
	q := f.ask(t, "One write per order?", sha)
	id := q.Message.ID
	must(t, b.policy(a.self.Name, Send))
	in := checkInput{SHA256: sha, Verdict: "block", Text: "Retry changes the key on line 3."}
	r, err := b.writeCheck(ctx, f.code, "reply", id, in)
	must(t, err)
	if r.State != "awaiting_owner" || !r.view().LocalCheck || r.view().Verdict != "block" {
		t.Fatal("missing approval information", r.view())
	}
	check := func(want string) {
		t.Helper()
		deliver(t, f.y)
		list, err := b.checkStatus(ctx, f.code, "", 0)
		must(t, err)
		if len(list.Checks) != 1 || list.Checks[0].State != want || list.Checks[0].Reply != r.Message.ID {
			t.Fatal("unconfirmed answer", list)
		}
		got, err := a.checkAction(ctx, f.code, "result", id, checkInput{SHA256: sha})
		must(t, err)
		if got.(checkResult).State != "waiting" {
			t.Fatal("review became visible without delivery", got)
		}
	}
	check("awaiting_owner")
	path := b.file("sent", r.Message.ID)
	data, err := os.ReadFile(path)
	must(t, err)
	changed := bytes.Replace(data, []byte(`"verdict":"block"`), []byte(`"verdict":"pass"`), 1)
	must(t, os.WriteFile(path, changed, 0600))
	if err = b.decide(r.Message.ID, "approve"); err == nil {
		t.Fatal("approved a different verdict")
	}
	must(t, os.WriteFile(path, data, 0600))
	must(t, b.decide(r.Message.ID, "deny"))
	check("cancelled")
	again, err := b.writeCheck(ctx, f.code, "reply", id, in)
	must(t, err)
	if again.Message.ID != r.Message.ID || b.deliveryState(again.Entry) != "cancelled" || len(names(filepath.Join(b.path, "outbox"))) != 0 {
		t.Fatal("retried a denied reply")
	}
	in.Text = "Follow-up"
	if _, err = b.writeCheck(ctx, f.code, "reply", id, in); !errors.Is(err, errCheckRepeat) {
		t.Fatal("replaced a denied reply", err)
	}
}

func TestLocalCheckBindsBytesApprovalAndVerdict(t *testing.T) {
	f := localChecks(t)
	ctx := t.Context()
	sha := hash([]byte("private"))
	q := f.ask(t, "One write?", sha)
	id := q.Message.ID
	page, _, err := f.b.previewPage(alertOptions{Names: "on", Preview: "text"}, []string{id}, true)
	must(t, err)
	if len(page.Messages) != 1 || !page.Messages[0].LocalCheck || page.Messages[0].ReplyPolicy != "" || page.Messages[0].ReplyRef != "" {
		t.Fatal("review offered a generic reply", page)
	}
	in := checkInput{SHA256: sha, Verdict: "block", Text: "Line 3 can write twice."}
	r, err := f.b.writeCheck(ctx, f.code, "reply", id, in)
	must(t, err)
	deliver(t, f.y)
	original := func() checkResult {
		t.Helper()
		got, err := f.a.checkAction(ctx, f.code, "result", id, checkInput{SHA256: sha})
		must(t, err)
		return got.(checkResult)
	}
	if v := original(); v.State != "block" || v.Text != in.Text || v.ID != r.Message.ID || v.ReplyTo != id {
		t.Fatal("wrong result", v)
	}
	for _, tc := range []struct{ folder, id, from, to string }{
		{"sent", id, q.Message.Check.Version, hash([]byte("replaced"))},
		{"inbox", r.Message.ID, `"verdict":"block"`, `"verdict":"pass"`},
		{"inbox", r.Message.ID, `"reply_to":"` + id, `"reply_to":"` + randomID()},
	} {
		path := f.a.file(tc.folder, tc.id)
		data, err := os.ReadFile(path)
		must(t, err)
		if bytes.Contains(data, []byte(sha)) || bytes.Contains(data, []byte(f.code)) {
			t.Fatal("raw version or pairing code in message")
		}
		changed := bytes.Replace(data, []byte(tc.from), []byte(tc.to), 1)
		if bytes.Equal(changed, data) {
			t.Fatal("test did not alter record")
		}
		must(t, os.WriteFile(path, changed, 0600))
		if _, err = f.a.checkAction(ctx, f.code, "result", id, checkInput{SHA256: sha}); !errors.Is(err, errCheckData) {
			t.Fatal("tampering allowed", tc.folder, err)
		}
		must(t, os.WriteFile(path, data, 0600))
	}
	must(t, f.b.policy(f.a.self.Name, Blocked))
	if _, err := f.b.checkStatus(ctx, f.code, "", 0); err == nil {
		t.Fatal("blocked contact visible")
	}
}

func TestLocalCheckPendingBeforePages(t *testing.T) {
	f := localChecks(t)
	sha := hash([]byte("revision"))
	pending := f.ask(t, "First", sha).Message.ID
	for i := 0; i < 21; i++ {
		q := f.ask(t, fmt.Sprintf("Check %d", i), sha)
		_, err := f.b.writeCheck(t.Context(), f.code, "reply", q.Message.ID, checkInput{Text: "Line 9 uses the original value.", Verdict: "pass", SHA256: sha})
		must(t, err)
		deliver(t, f.y)
	}
	first, err := f.b.checkStatus(t.Context(), f.code, "", 1)
	must(t, err)
	if len(first.Checks) != 20 || first.NextBefore == "" || first.Checks[0].ID != pending || first.Checks[0].State != "pending" {
		t.Fatal("pending check buried", first)
	}
	last, err := f.b.checkStatus(t.Context(), f.code, first.NextBefore, 0)
	must(t, err)
	if len(last.Checks) != 2 || last.NextBefore != "" {
		t.Fatal("bad last page")
	}
	seen := map[string]bool{}
	for _, c := range append(first.Checks, last.Checks...) {
		if seen[c.ID] || c.ID != pending && (c.State != "answered" || c.Reply == "" || c.Delivery != "delivered") {
			t.Fatal("unreliable page", c)
		}
		seen[c.ID] = true
	}
	if _, err = f.b.checkStatus(t.Context(), f.code, randomID(), 0); err == nil {
		t.Fatal("unknown cursor accepted")
	}
}

func TestLocalCheckPairAndHostLimits(t *testing.T) {
	f := localChecks(t)
	sha := hash([]byte("revision"))
	q := f.ask(t, "Valid?", sha)
	id := q.Message.ID
	ca, err := f.a.get(f.b.self.Name)
	must(t, err)
	for _, via := range []string{"relay", "direct", "local"} {
		for _, capable := range []bool{true, false} {
			x := linkFeatures{checks: capable, replies: true}.stream(f.a, ca, via, nil)
			if x.supportsMessage(q.Message) != (via == "local" && capable) || !x.supportsMessage(Message{Text: "ordinary"}) {
				t.Fatal("check escaped local capability", via, capable)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	in := checkInput{Text: "Pass", SHA256: sha, Verdict: "pass"}
	if _, err := f.b.writeCheck(ctx, f.code, "reply", id, in); !errors.Is(err, errWriteCanceled) {
		t.Fatal("cancelled write", err)
	}
	for _, p := range []*Profile{f.a, f.b} {
		t.Setenv("CODEX_THREAD_ID", randomID()[:8]+"-1234-5678-9012-34567890abcd")
		must(t, p.rememberHere(t.Context(), new(bytes.Buffer)))
		if _, err = p.checkPair(f.code); err != nil {
			t.Fatal("correct chat rejected", err)
		}
	}
	if _, err = f.a.checkPair(f.code); !errors.Is(err, errChatConflict) {
		t.Fatal("B assumed A", err)
	}
	t.Setenv("CODEX_THREAD_ID", randomID()[:8]+"-1234-5678-9012-34567890abcd")
	must(t, f.a.rememberHere(t.Context(), new(bytes.Buffer)))
	if _, err = f.b.writeCheck(t.Context(), f.code, "reply", id, in); !errors.Is(err, errChatConflict) {
		t.Fatal("A answered as B", err)
	}
	target, err := detectChat("")
	must(t, err)
	must(t, os.WriteFile(filepath.Join(f.a.owner, ".chat-"+target.digest()+identitySuffix+".json"), []byte("{"), 0600))
	if _, err = f.a.checkPair(f.code); !errors.Is(err, errChatIdentity) {
		t.Fatal("damaged chat pointer accepted", err)
	}
	if len(names(filepath.Join(f.b.path, "sent"))) != 0 {
		t.Fatal("unexpected reply")
	}
}

func TestLocalCheckNoExtraInput(t *testing.T) {
	f := localChecks(t)
	sha := hash([]byte("file"))
	for _, obj := range []map[string]string{
		{"text": "Check", "sha256": sha, "path": "elsewhere"},
		{"text": "Check", "sha256": sha, "verdict": "pass"},
		{"text": groupPrefix + "fake", "sha256": sha},
		{"text": "Check", "sha256": strings.ToUpper(sha)},
	} {
		body, err := json.Marshal(obj)
		must(t, err)
		if f.a.checkCommand(t.Context(), []string{f.code, "ask"}, bytes.NewReader(body), new(bytes.Buffer)) == nil {
			t.Fatal("invalid input", obj)
		}
	}
	if len(names(filepath.Join(f.a.path, "sent"))) != 0 {
		t.Fatal("unexpected question")
	}
}

// Restoring a partial saved record must not cause a second question or
// hand the body to an automatic reply path for ordinary incoming mail.
func TestLocalCheckMissingMarkerFailsClosed(t *testing.T) {
	f := localChecks(t)
	in := checkInput{Text: "Boundary?", SHA256: hash([]byte("file snapshot"))}
	q := f.ask(t, in.Text, in.SHA256)
	id := q.Message.ID
	for _, path := range []string{f.a.file("sent", id), f.b.file("inbox", id)} {
		var saved Entry
		must(t, readJSON(path, &saved))
		saved.Message.Check = nil
		must(t, writeJSON(path, saved))
	}
	if _, err := f.a.writeCheck(t.Context(), f.code, "ask", "", in); !errors.Is(err, errCheckData) {
		t.Fatal("marker loss enabled a retry", err)
	}
	page, _, err := f.b.previewPage(alertOptions{Names: "on", Preview: "text"}, []string{id}, true)
	must(t, err)
	if len(page.Messages) != 0 {
		t.Fatal("check became a normal auto-reply", page)
	}
	if len(names(filepath.Join(f.a.path, "sent"))) != 1 {
		t.Fatal("duplicate check")
	}
}

func TestLocalCheckRejectsLeakingVersionInText(t *testing.T) {
	f := localChecks(t)
	sha := hash([]byte("secret"))
	for _, data := range []string{sha, strings.ToUpper(sha), f.code} {
		if _, err := f.a.checkAction(t.Context(), f.code, "ask", "", checkInput{Text: "Verify this " + data, SHA256: sha}); !errors.Is(err, errCheckInput) {
			t.Fatal("leaked version or pairing code", err)
		}
	}
}

func TestLocalCheckReplyDuringPaging(t *testing.T) {
	f := localChecks(t)
	sha := hash([]byte("revision"))
	all := map[string]bool{}
	for i := 0; i < 21; i++ {
		id := f.ask(t, fmt.Sprintf("Check %d", i), sha).Message.ID
		all[id] = true
	}
	page := func(p *Profile, cursor string) checkList {
		t.Helper()
		args := []string{f.code, "status"}
		if cursor != "" {
			args = append(args, "--before", cursor)
		}
		var buf bytes.Buffer
		must(t, p.checkCommand(t.Context(), args, strings.NewReader(""), &buf))
		var got checkList
		must(t, json.Unmarshal(buf.Bytes(), &got))
		return got
	}
	a, b := page(f.a, ""), page(f.b, "")
	for _, first := range []checkList{a, b} {
		if len(first.Checks) != 20 || first.NextBefore == "" {
			t.Fatal("missing page boundary")
		}
	}
	// The two sides may observe different arrival order, especially if
	// several posts are committed in the same millisecond.
	for _, id := range []string{a.Checks[19].ID, b.Checks[19].ID} {
		_, err := f.b.writeCheck(t.Context(), f.code, "reply", id, checkInput{Text: "Ok", Verdict: "pass", SHA256: sha})
		must(t, err)
		deliver(t, f.y)
	}
	for p, first := range map[*Profile]checkList{f.a: a, f.b: b} {
		last := page(p, first.NextBefore)
		if len(last.Checks) != 1 || last.NextBefore != "" {
			t.Fatal("lost last question after answering cursor", last)
		}
		seen := map[string]bool{}
		for _, item := range append(first.Checks, last.Checks...) {
			if !all[item.ID] || seen[item.ID] {
				t.Fatal("lost or duplicated a question", item.ID)
			}
			seen[item.ID] = true
		}
	}
}

func TestCheckOrderRetainsProgressAcrossReplies(t *testing.T) {
	questions := make([]Entry, 62)
	for i := range questions {
		questions[i].Message = Message{ID: fmt.Sprintf("%032x", i), Created: int64(100 - i)}
	}
	answers := map[string]Entry{}
	record := func(i int, at int64) {
		answers[questions[i].Message.ID] = Entry{Message: Message{Created: at}}
	}
	record(2, 110)
	record(40, 120)
	page, cursor, err := checkOrder(append([]Entry{}, questions...), answers, "")
	must(t, err)
	if len(page) != 20 || page[19].Message.ID != questions[20].Message.ID {
		t.Fatal("wrong pending order")
	}
	record(1, 130)
	record(20, 140)
	record(24, 150)
	seen := map[string]bool{}
	for {
		for _, q := range page {
			if seen[q.Message.ID] {
				t.Fatal("repeated question", q.Message.ID)
			}
			seen[q.Message.ID] = true
		}
		if cursor == "" {
			break
		}
		page, cursor, err = checkOrder(append([]Entry{}, questions...), answers, cursor)
		must(t, err)
	}
	if len(seen) != len(questions) {
		t.Fatal("skipped a question", len(seen))
	}
	_, cursor, err = checkOrder(append([]Entry{}, questions...), answers, "")
	must(t, err)
	record(23, 150)
	for _, bad := range []string{cursor, randomID(), cursor + ".x", randomID() + ".0.0", "wrong.0.0"} {
		if _, _, err = checkOrder(append([]Entry{}, questions...), answers, bad); !errors.Is(err, errCheckCursor) {
			t.Fatal("invalid or stale page accepted", bad, err)
		}
	}
}
