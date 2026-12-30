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

func reviewClient(t *testing.T, p *Profile, enabled bool) *mcp.ClientSession {
	t.Helper()
	cs, err := probeClient(t.Context(), p)
	must(t, err)
	t.Cleanup(func() { cs.Close() })
	list, err := cs.ListTools(t.Context(), nil)
	must(t, err)
	var found bool
	for _, tool := range list.Tools {
		if tool.Name == "peerfinch_review" {
			found = true
			if tool.OutputSchema == nil || tool.Annotations != nil && tool.Annotations.ReadOnlyHint {
				t.Fatal("missing result schema or incorrect read-only hint")
			}
		}
	}
	if found != enabled || p.owner == "" && len(list.Tools) != 8 {
		t.Fatal("wrong tool set for this profile")
	}
	if !enabled {
		var out reviewResult
		if invoke(t.Context(), cs, "review", reviewInput{Op: "invite"}, &out) == nil {
			t.Fatal("unavailable tool could still issue an invitation")
		}
	}
	return cs
}

func callReview(t *testing.T, cs *mcp.ClientSession, in reviewInput) reviewResult {
	t.Helper()
	var v reviewResult
	must(t, invoke(t.Context(), cs, "review", in, &v))
	if v.State == "" || v.Self == "" || (v.Code != "") != (in.Op == "invite") {
		t.Fatal("missing review state, identity or incorrect code disclosure", in.Op)
	}
	return v
}

func rejectReviewTool(t *testing.T, cs *mcp.ClientSession, input any) {
	t.Helper()
	v, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "peerfinch_review", Arguments: input})
	must(t, err)
	if !v.IsError || v.StructuredContent != nil {
		t.Fatal("unexpected review success or content on failure")
	}
}

func TestReviewToolIdentityAndCancellation(t *testing.T) {
	a, b := localReviewers(t)
	legacy, err := initProfile(t.TempDir(), "legacy")
	must(t, err)
	anonymous, err := myProfile(true, "default")
	must(t, err)
	for _, p := range []*Profile{legacy, anonymous} {
		reviewClient(t, p, false)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "12345678-1234-5678-9012-34567890abcd")
	// An MCP client can cache tools/list for the session. The same server
	// must reject an unbound call and work immediately after confirmation.
	cs := reviewClient(t, a, true)
	rejectReviewTool(t, cs, reviewInput{Op: "invite"})
	must(t, a.rememberHere(t.Context(), io.Discard))
	reviewClient(t, b, false)
	account := filepath.Join(a.owner, "account.json")
	membership := reviewBytes(t, account)
	if cs.InitializeResult().ServerInfo.Version != version {
		t.Fatal("MCP initialization did not identify this release")
	}
	v := callReview(t, cs, reviewInput{Op: "invite"})
	if v.Self != a.self.Name || v.Running == nil || *v.Running || v.Expires-v.Created != reviewTTL {
		t.Fatal("incorrect identity, endpoint state or expiry")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	var out reviewResult
	status := reviewInput{Op: "status", Code: v.Code, WaitSeconds: 120}
	if err := invoke(ctx, cs, "review", status, &out); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("wait ignored cancellation", err)
	}
	if callReview(t, cs, reviewInput{Op: "status", Code: v.Code}).State != "waiting" {
		t.Fatal("waiting changed the invitation")
	}
	// A long-lived server must repeat verification on each call.
	t.Setenv("CODEX_THREAD_ID", "12345678-1234-5678-9012-34567890abcd")
	rejectReviewTool(t, cs, reviewInput{Op: "cancel", Code: v.Code})
	t.Setenv("CODEX_THREAD_ID", "")
	if !bytes.Equal(membership, reviewBytes(t, account)) {
		t.Fatal("review changed membership")
	}
	for _, p := range []*Profile{a, b} {
		for _, name := range []string{endpointLockFile, connectorFile, startFile} {
			if _, err := os.Lstat(filepath.Join(p.path, name)); !os.IsNotExist(err) {
				t.Fatal("review created receiver state", name)
			}
		}
	}
	must(t, editAccount(t.Context(), []string{"remove", a.self.Name, hash(a.card().Key)[:24]}, io.Discard))
	rejectReviewTool(t, cs, reviewInput{Op: "invite"})
	reviewClient(t, a, false)
}

func TestReviewToolLocalFailureIsPrivate(t *testing.T) {
	a, _ := localReviewers(t)
	cs := reviewClient(t, a, true)
	// An unavailable owner directory makes the lock fail with a full path.
	must(t, os.Rename(a.owner, a.owner+".moved"))
	v, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "peerfinch_review", Arguments: reviewInput{Op: "invite"}})
	must(t, err)
	data, err := json.Marshal(v)
	must(t, err)
	if !v.IsError || v.StructuredContent != nil || bytes.Contains(data, []byte(".members.lock")) {
		t.Fatal("tool leaked the private lock path or reported a successful invite")
	}
}

func TestReviewToolInputBounds(t *testing.T) {
	code := newReviewCode()
	// HTML escapes cost six bytes on the wire. The limit applies to UTF-8 text.
	in := reviewInput{Op: "ask", Code: code, To: "@editor", Text: strings.Repeat("<", MaxText)}
	data, err := json.Marshal(in)
	must(t, err)
	r, err := parseReviewTool(data)
	must(t, err)
	if r.text != in.Text || r.to != "editor" || r.key != reviewKey(code) {
		t.Fatal("changed the exact approved text or reviewer")
	}
	for _, bad := range [][]byte{
		append(bytes.Clone(data), []byte("{}")...),
		append(bytes.Clone(data), bytes.Repeat([]byte(" "), maxReviewInput-len(data)+1)...),
		bytes.Replace(data, []byte("editor"), []byte{0xff}, 1),
	} {
		if _, err := parseReviewTool(bad); err == nil {
			t.Fatal("malformed, oversized or non-UTF-8 request accepted")
		}
	}
}

func TestReviewToolStrictArguments(t *testing.T) {
	a, b := localReviewers(t)
	x, y := reviewClient(t, a, true), reviewClient(t, b, true)
	for _, data := range []string{
		`{}`, `{"op":"unknown"}`, `{"op":"invite","text":""}`, `{"op":"invite","code":null}`,
		`{"op":"invite","wait_seconds":0}`, `{"op":"invite","files":[]}`, `{"Op":"invite"}`,
		`{"op":"status","op":"invite"}`, `{"op":"cancel","\u006fp":"invite"}`,
	} {
		rejectReviewTool(t, x, json.RawMessage(data))
	}
	path := filepath.Join(a.owner, reviewFile)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("malformed arguments issued an invitation")
	}
	code := callReview(t, x, reviewInput{Op: "invite"}).Code
	before := reviewBytes(t, path)
	for _, in := range []reviewInput{
		{Op: "preview", Code: code, From: a.self.Name},
		{Op: "accept", Code: code, From: b.self.Name},
		{Op: "accept", Code: code, From: a.self.Name, Text: "text"},
		{Op: "accept", Code: code, From: a.self.Name, WaitSeconds: 1},
		{Op: "accept", Code: code},
	} {
		rejectReviewTool(t, y, in)
	}
	for _, data := range []string{
		`{"op":"cancel","code":"CODE","from":""}`,
		`{"op":"cancel","code":"CODE","op":"cancel"}`,
		`{"op":"status","code":"CODE","wait_seconds":0}`,
		`{"op":"status","code":"CODE","wait_seconds":241}`,
		`{"op":"read","code":"CODE","wait_seconds":1.0}`,
		`{"op":"read","code":"CODE","wait_seconds":-1}`,
		`{"op":"read","code":"CODE","wait_seconds":true}`,
		`{"op":"status","code":"CODE","reply_to":""}`,
		`{"op":"read","code":"CODE","text":null}`,
	} {
		rejectReviewTool(t, x, json.RawMessage(strings.ReplaceAll(data, "CODE", code)))
	}
	if !bytes.Equal(before, reviewBytes(t, path)) {
		t.Fatal("invalid call modified the invitation")
	}
	callReview(t, y, reviewInput{Op: "accept", Code: code, From: "@" + a.self.Name})
	before = reviewBytes(t, path)
	must(t, a.policy(b.self.Name, Send))
	ask := reviewInput{Op: "ask", Code: code, To: b.self.Name, Text: "approved"}
	rejectReviewTool(t, y, ask)
	for _, data := range []string{
		`{"op":"ask","code":"CODE","to":"editor","text":"first","text":"second"}`,
		`{"op":"ask","code":"CODE","to":"editor","text":"ok","reply_to":""}`,
		`{"op":"ask","code":"CODE","to":"editor","text":"ok","wait_seconds":0}`,
		`{"op":"ask","code":"CODE","to":"editor","text":"ok","files":[]}`,
		`{"op":"ask","code":"CODE","to":"editor","text":"ok","approve":true}`,
		`{"op":"ask","code":"CODE","to":"editor","text":"ok","from":""}`,
	} {
		rejectReviewTool(t, x, json.RawMessage(strings.ReplaceAll(data, "CODE", code)))
	}
	for _, text := range []string{"", " \n", groupPrefix + "content", strings.Repeat("中", MaxText/3+1), strings.ReplaceAll(strings.ToLower(code), "-", "")} {
		bad := ask
		bad.Text = text
		rejectReviewTool(t, x, bad)
	}
	if !bytes.Equal(before, reviewBytes(t, path)) {
		t.Fatal("malformed ask reserved a send")
	}
	for _, folder := range []string{"pending", "sent", "outbox"} {
		if len(names(filepath.Join(a.path, folder))) != 0 {
			t.Fatal("malformed tool call changed mail", folder)
		}
	}
}

func TestReviewToolReceiptsMatchCLI(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	x, y := reviewClient(t, a, true), reviewClient(t, b, true)
	code := callReview(t, x, reviewInput{Op: "invite"}).Code
	callReview(t, y, reviewInput{Op: "accept", Code: code, From: a.self.Name})
	must(t, a.policy(b.self.Name, Send))
	ask := reviewInput{Op: "ask", Code: code, To: b.self.Name, Text: "Approved question"}
	first := callReview(t, x, ask)
	if first.Receipt == nil || first.Receipt.State != "awaiting_owner" || first.Reused || first.Phase != "question_unconfirmed" {
		t.Fatal("approval hold missing")
	}
	if got := callReview(t, y, reviewInput{Op: "read", Code: code}); got.Question != nil || got.Phase != "waiting_for_question" {
		t.Fatal("exposed an unapproved question")
	}
	retry := callReview(t, x, ask)
	cli := reviewReceipt(t, a, ask.Text, "ask", code, "--to", b.self.Name)
	if !retry.Reused || !reflect.DeepEqual(retry, cli) || retry.Receipt.ID != first.Receipt.ID || len(names(filepath.Join(a.path, "pending"))) != 1 {
		t.Fatal("changed the original receipt or repeated owner approval")
	}
	must(t, a.decide(first.Receipt.ID, "approve"))
	deliver(t, f.x)
	must(t, b.policy(a.self.Name, Send))
	answer := reviewInput{Op: "answer", Code: code, ReplyTo: first.Receipt.ID, Text: "Approved answer"}
	for _, invalid := range []reviewInput{
		{Op: "answer", Code: code, ReplyTo: first.Receipt.ID, Text: answer.Text, To: a.self.Name},
		{Op: "answer", Code: code, ReplyTo: first.Receipt.ID, Text: code},
		{Op: "answer", Code: code, ReplyTo: "ref:" + first.Receipt.ID, Text: answer.Text},
		{Op: "answer", Code: code, ReplyTo: first.Receipt.ID},
	} {
		rejectReviewTool(t, y, invalid)
	}
	answerCLI := reviewReceipt(t, b, answer.Text, "answer", code, "--reply-to", answer.ReplyTo)
	answerTool := callReview(t, y, answer)
	if answerCLI.Reused || len(names(filepath.Join(b.path, "pending"))) != 1 {
		t.Fatal("a rejected answer reserved a send or generated a second approval")
	}
	answerCLI.Reused = true
	if !reflect.DeepEqual(answerTool, answerCLI) || answerTool.Phase != "answer_unconfirmed" || answerTool.Receipt.ReplyTo != first.Receipt.ID {
		t.Fatal("answer receipt mismatch")
	}
	closed := callReview(t, y, reviewInput{Op: "cancel", Code: code})
	if closed.OwnDelivery != "cancelled" || closed.CancelNotice == "" || !b.isCancelled(answerTool.Receipt.ID) || a.isCancelled(first.Receipt.ID) {
		t.Fatal("canceled the wrong delivery")
	}
	rejectReviewTool(t, x, reviewInput{Op: "read", Code: code})
}
