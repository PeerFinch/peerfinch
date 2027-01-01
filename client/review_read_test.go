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
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func callReviewRead(t *testing.T, cs *mcp.ClientSession, q reviewReadInput) reviewResult {
	t.Helper()
	var v reviewResult
	must(t, invoke(t.Context(), cs, "review_read", q, &v))
	if v.State == "" || v.Self == "" || v.Code != "" || v.Receipt != nil || v.CancelNotice != "" {
		t.Fatal("unexpected read result", q.Op)
	}
	return v
}

func TestReviewReadScope(t *testing.T) {
	f := namedReviewPair(t)
	a, b := f.a, f.b
	x, y := reviewClient(t, a, true), reviewClient(t, b, true)
	tools, err := x.ListTools(t.Context(), nil)
	must(t, err)
	found := 0
	for _, tool := range tools.Tools {
		if tool.Name != "peerfinch_review_read" {
			continue
		}
		found++
		if tool.OutputSchema == nil || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatal("missing read-only hint or output schema")
		}
		raw, err := json.Marshal(tool.InputSchema)
		must(t, err)
		var s struct{ Properties map[string]any }
		must(t, json.Unmarshal(raw, &s))
		allowed := []string{"op", "code", "peer", "question_id", "wait_seconds", "before", "topic", "previous_question_id"}
		if len(s.Properties) != len(allowed) {
			t.Fatal("unexpected input properties")
		}
		for _, k := range allowed {
			if s.Properties[k] == nil {
				t.Fatal("missing property", k)
			}
		}
	}
	if found != 1 {
		t.Fatal("read-only tool not available exactly once")
	}
	page := callReviewRead(t, x, reviewReadInput{Op: "recent"})
	if page.Reviews == nil || *page.Reviews == nil || len(*page.Reviews) != 0 {
		t.Fatal("empty page must return []")
	}
	code := callReview(t, x, reviewInput{Op: "invite"}).Code
	path := filepath.Join(a.owner, reviewFile)
	book := reviewBytes(t, path)
	if got := callReviewRead(t, y, reviewReadInput{Op: "preview", Code: code}); got.Peer != a.self.Name {
		t.Fatal("preview returned the wrong inviter")
	}
	if got := callReviewRead(t, x, reviewReadInput{Op: "status", Code: code}); got.State != "waiting" {
		t.Fatal("preview paired a reviewer")
	}
	var out reviewResult
	for _, in := range []reviewInput{
		{Op: "invite"}, {Op: "cancel", Code: code}, {Op: "accept", From: a.self.Name, Code: code},
		{Op: "request", To: a.self.Name, Text: "must not send"},
		{Op: "status", Code: code, Text: "unrelated"},
	} {
		if invoke(t.Context(), y, "review_read", in, &out) == nil {
			t.Fatal("read-only tool accepted", in.Op)
		}
	}
	if !bytes.Equal(book, reviewBytes(t, path)) {
		t.Fatal("preview or rejected operation mutated an invitation")
	}
	callReview(t, y, reviewInput{Op: "accept", Code: code, From: a.self.Name})
	book = reviewBytes(t, path)
	for _, in := range []reviewInput{
		{Op: "cancel", Code: code},
		{Op: "ask", Code: code, To: b.self.Name, Text: "must not send"},
		{Op: "request", To: b.self.Name, Text: "must not send"},
	} {
		if invoke(t.Context(), x, "review_read", in, &out) == nil {
			t.Fatal("unexpected write", in.Op)
		}
	}
	if got := callReviewRead(t, x, reviewReadInput{Op: "status", Code: code}); got.Peer != b.self.Name || got.Accepted == 0 {
		t.Fatal("wrong reviewer")
	}
	if !bytes.Equal(book, reviewBytes(t, path)) {
		t.Fatal("status mutated selected invitation")
	}
	for _, p := range []*Profile{a, b} {
		for _, folder := range []string{"pending", "outbox", "sent", "inbox"} {
			if len(names(filepath.Join(p.path, folder))) != 0 {
				t.Fatal("unexpected mail", folder)
			}
		}
	}
	q := reviewMsg(t, a, "Question with a private phrase", "ask", code, "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	if invoke(t.Context(), y, "review_read", reviewInput{Op: "answer", Code: code, ReplyTo: q, Text: "must not send"}, &out) == nil {
		t.Fatal("read-only tool accepted answer")
	}
	answer := reviewMsg(t, b, "Private answer", "answer", code, "--reply-to", q).entry.Message.ID
	deliver(t, f.y)
	book = reviewBytes(t, path)
	r := callReviewRead(t, x, reviewReadInput{Op: "read", Code: code})
	if r.Question == nil || r.Question.ID != q || r.Answer == nil || r.Answer.ID != answer || r.Answer.ReplyTo != q {
		t.Fatal("wrong exchange")
	}
	page = callReviewRead(t, x, reviewReadInput{Op: "recent"})
	raw, err := json.Marshal(page)
	must(t, err)
	if page.Reviews == nil || len(*page.Reviews) != 1 || page.State != "history" || page.Role != "asker" || page.Self != a.self.Name ||
		(*page.Reviews)[0].QuestionID != q || (*page.Reviews)[0].ReviewAnswerID != answer ||
		strings.Contains(strings.ToLower(string(raw)), "private") || bytes.Contains(raw, []byte(code)) {
		t.Fatal("history exposed content or lost its reference")
	}
	var cli bytes.Buffer
	must(t, a.reviewCommand(t.Context(), []string{"recent"}, nil, &cli))
	var check reviewRecentPage
	must(t, json.Unmarshal(cli.Bytes(), &check))
	if !reflect.DeepEqual(check, reviewRecentPage{Running: page.Running, Reviews: *page.Reviews, NextBefore: page.NextBefore, SourceNotice: page.SourceNotice}) {
		t.Fatal("CLI and MCP history disagree")
	}
	if !bytes.Equal(book, reviewBytes(t, path)) {
		t.Fatal("read or history rewrote review state")
	}
	if other := callReviewRead(t, y, reviewReadInput{Op: "recent"}); len(*other.Reviews) != 0 {
		t.Fatal("received mail became the reviewer's question")
	}
	id := reviewMsg(t, a, "Different question", "request", "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	exact := callReviewRead(t, y, reviewReadInput{Op: "read", Peer: a.self.Name, QuestionID: id})
	if exact.Role != "reviewer" || exact.Question == nil || exact.Question.ID != id || exact.Answer != nil {
		t.Fatal("named request selected another exchange")
	}
	if invoke(t.Context(), y, "review_read", reviewInput{Op: "answer", Peer: a.self.Name, QuestionID: id, Approved: true, Text: "must not send"}, &out) == nil {
		t.Fatal("read-only tool could send a named answer")
	}
}

func TestReviewReadRejectMalformedFields(t *testing.T) {
	id := randomID()
	a, _ := localReviewers(t)
	code := runReview(t, a, "invite").Code
	for _, raw := range []string{
		`{"Op":"recent"}`, `{"op":"recent","OP":"invite"}`, `{"op":"invite","op":"recent"}`, `{"op":"recent","before":null}`,
		`{"op":"recent","before":""}`, `{"op":"recent","before":"bad"}`, `{"op":"recent","code":""}`, `{"op":"recent","wait_seconds":1}`,
		`{"op":"read","code":"$","before":"#"}`, `{"op":"read","code":"$","peer":"editor","question_id":"#"}`,
		`{"op":"status","code":"$","wait_seconds":241}`, `{"op":"status","code":"$","wait_seconds":0}`,
		`{"op":"read","question_id":"#","peer":"editor","wait_seconds":121}`, `{"op":"read","code":"$","text":""}`,
		`{"op":"preview","code":"$","approved":false}`, `{"op":"preview","code":"$","wait_seconds":1}`, `{"op":"status","code":"$","code":"$"}`,
		`{"op":"read","peer":"editor","question_id":"#","approved":true}`, `{"op":"read","code":"$","op":"cancel"}`,
		`{"op":"recent"}{}`, `{"op":"recent"}` + strings.Repeat(" ", 4096),
	} {
		input := strings.NewReplacer("$", code, "#", id).Replace(raw)
		if _, err := parseReviewRead([]byte(input)); err != errReviewReadInput {
			t.Fatalf("unexpected result for %q: %v", raw, err)
		}
	}
	for _, args := range [][]string{{"recent", ""}, {"recent", "--wait", "10"}, {"recent", "--to"}, {"recent", code}, {"recent", id, id}} {
		rejectReview(t, a, errReviewRecentCursor, args...)
	}
}

func TestReviewReadBoundClientAndCanceledWait(t *testing.T) {
	a, _ := localReviewers(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "12345678-1234-5678-9012-34567890abcd")
	cs := reviewClient(t, a, true)
	var v reviewResult
	if invoke(t.Context(), cs, "review_read", reviewReadInput{Op: "recent"}, &v) == nil {
		t.Fatal("unbound chat read a review page")
	}
	must(t, a.rememberHere(t.Context(), io.Discard))
	code := callReview(t, cs, reviewInput{Op: "invite"}).Code
	ctx, cancel := context.WithTimeout(t.Context(), 125*time.Millisecond)
	defer cancel()
	if err := invoke(ctx, cs, "review_read", reviewReadInput{Op: "status", Code: code, WaitSeconds: 120}, &v); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("status ignored cancellation", err)
	}
	callReviewRead(t, cs, reviewReadInput{Op: "status", Code: code})
	t.Setenv("CODEX_THREAD_ID", "12345678-1234-5678-9012-34567890abcd")
	for _, in := range []reviewReadInput{{Op: "recent"}, {Op: "status", Code: code}, {Op: "read", Code: code}} {
		if invoke(t.Context(), cs, "review_read", in, &v) == nil {
			t.Fatal("cached tool kept its access after chat change")
		}
	}
	t.Setenv("CODEX_THREAD_ID", "")
	must(t, os.Rename(a.owner, a.owner+".moved"))
	result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "peerfinch_review_read", Arguments: reviewReadInput{Op: "recent"}})
	must(t, err)
	raw, err := json.Marshal(result)
	must(t, err)
	if !result.IsError || result.StructuredContent != nil || bytes.Contains(raw, []byte(a.owner)) || bytes.Contains(raw, []byte(".members.lock")) {
		t.Fatal("history failed to redact local paths")
	}
}

func TestSavedResultsIdentifyStoppedLocalReceiver(t *testing.T) {
	a, _ := localReviewers(t)
	ctx := t.Context()
	client := reviewClient(t, a, true)
	validate := func(want bool) {
		t.Helper()
		got := callReviewRead(t, client, reviewReadInput{Op: "recent"})
		activity, err := a.followUp(ctx, followInput{})
		must(t, err)
		found, err := a.findMail(ctx, []byte(`{"text":"sent","terms":["offline"]}`))
		must(t, err)
		for _, snap := range []struct {
			running *bool
			notice  string
		}{{got.Running, got.SourceNotice}, {activity.Running, activity.Source}, {found.Running, found.ReceiverNotice}} {
			if snap.running == nil || *snap.running != want {
				t.Fatal("missing or wrong local status")
			}
			if strings.Contains(snap.notice, "receiver stopped") == want {
				t.Fatal("stale local receiver notice")
			}
			if !want && (!strings.Contains(snap.notice, "both sides") || !strings.Contains(snap.notice, "Never resend")) {
				t.Fatal("missing safe offline recovery")
			}
		}
	}
	validate(false)
	lockPath := filepath.Join(a.path, endpointLockFile)
	if _, err := os.Lstat(lockPath); !os.IsNotExist(err) {
		t.Fatal("a lookup created the receiver lock")
	}
	lock, err := a.endpointLock()
	must(t, err)
	validate(true)
	lock.Close()
	validate(false)
}
