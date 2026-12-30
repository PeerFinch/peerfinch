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
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func checkClient(t *testing.T, p *Profile, enabled bool) *mcp.ClientSession {
	t.Helper()
	cs, err := probeClient(t.Context(), p)
	must(t, err)
	t.Cleanup(func() { cs.Close() })
	list, err := cs.ListTools(t.Context(), nil)
	must(t, err)
	found := false
	for _, tool := range list.Tools {
		if tool.Name == "peerfinch_check" {
			found = true
			if tool.OutputSchema == nil || tool.Annotations != nil && tool.Annotations.ReadOnlyHint {
				t.Fatal("missing result schema or marked read-only")
			}
		}
	}
	if enabled != found || p.owner == "" && len(list.Tools) != 8 {
		t.Fatal("wrong check availability", p.self.Name, len(list.Tools))
	}
	if !found {
		var v checkToolOutput
		if invoke(t.Context(), cs, "check", checkToolInput{Op: "status", Peer: "editor"}, &v) == nil {
			t.Fatal("unavailable check ran")
		}
	}
	return cs
}

func callCheck(t *testing.T, cs *mcp.ClientSession, in checkToolInput) checkToolOutput {
	t.Helper()
	var out checkToolOutput
	must(t, invoke(t.Context(), cs, "check", in, &out))
	return out
}

func rejectCheckTool(t *testing.T, cs *mcp.ClientSession, in any) {
	t.Helper()
	r, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "peerfinch_check", Arguments: in})
	must(t, err)
	if !r.IsError || r.StructuredContent != nil {
		t.Fatal("check yielded data on error")
	}
}

func TestCheckToolIdentities(t *testing.T) {
	f := localChecks(t)
	legacy, err := initProfile(t.TempDir(), "legacy")
	must(t, err)
	anonymous, err := myProfile(true, "default")
	must(t, err)
	checkClient(t, legacy, false)
	checkClient(t, anonymous, false)
	must(t, f.a.policy(f.b.self.Name, Send))
	t.Setenv("CLAUDE_CODE_SESSION_ID", "12345678-1234-5678-9012-34567890abcd")
	cs := checkClient(t, f.a, true)
	ask := checkToolInput{Op: "ask", Code: f.code, SHA256: hash(nil), Text: "Is this version ready?"}
	for _, in := range []checkToolInput{ask, {Op: "status", Code: f.code}, {Op: "status", Peer: f.b.self.Name}} {
		rejectCheckTool(t, cs, in)
	}
	if len(names(filepath.Join(f.a.path, "sent"))) != 0 {
		t.Fatal("meet code bypassed binding")
	}
	must(t, f.a.rememberHere(t.Context(), io.Discard))
	checkClient(t, f.b, false)
	account := filepath.Join(f.a.owner, "account.json")
	membership := reviewBytes(t, account)
	q := callCheck(t, cs, ask)
	if q.State != "awaiting_owner" || q.Reused || !validID.MatchString(q.ID) {
		t.Fatal("lost owner approval")
	}
	if again := callCheck(t, cs, ask); !again.Reused || again.ID != q.ID {
		t.Fatal("created another check")
	}
	t.Setenv("CODEX_THREAD_ID", "12345678-1234-5678-9012-34567890abcd")
	rejectCheckTool(t, cs, ask)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	must(t, f.b.rememberHere(t.Context(), io.Discard))
	rejectCheckTool(t, cs, checkToolInput{Op: "status", Code: f.code})
	rejectCheckTool(t, cs, ask)
	if !bytes.Equal(membership, reviewBytes(t, account)) ||
		len(names(filepath.Join(f.a.path, "sent"))) != 1 || !f.a.regularMessage("pending", q.ID) {
		t.Fatal("identity change altered saved work or permissions")
	}
}

func TestCheckToolOwnerApprovalAndCode(t *testing.T) {
	f := localChecks(t)
	x, y := checkClient(t, f.a, true), checkClient(t, f.b, true)
	must(t, f.a.policy(f.b.self.Name, Send))
	must(t, f.b.policy(f.a.self.Name, Both))
	sha := hash([]byte("selected bytes"))
	ask := checkToolInput{Op: "ask", Code: f.code, SHA256: sha, Text: "Will a retry submit twice?"}
	status := checkToolInput{Op: "status", Peer: f.a.self.Name}
	rejectCheckTool(t, y, ask)
	q := callCheck(t, x, ask)
	deliver(t, f.x)
	if q.State != "awaiting_owner" || f.b.regularMessage("pending", q.ID) {
		t.Fatal("released unapproved text")
	}
	must(t, f.a.decide(q.ID, "approve"))
	deliver(t, f.x)
	if list := callCheck(t, y, status); list.Checks == nil || len(*list.Checks) != 0 || !f.b.regularMessage("pending", q.ID) {
		t.Fatal("exposed a pending offer as a received question")
	}
	must(t, f.b.decide(q.ID, "approve"))
	deliver(t, f.x)
	list := callCheck(t, y, status)
	if list.Checks == nil || len(*list.Checks) != 1 || (*list.Checks)[0].ID != q.ID || (*list.Checks)[0].Text != ask.Text {
		t.Fatal("missing original question")
	}
	match := checkToolInput{Op: "match", Peer: f.a.self.Name, QuestionID: q.ID, SHA256: sha}
	if got := callCheck(t, y, match); got.State != "match" || got.ID != q.ID || got.Text != "" {
		t.Fatal("wrong match result")
	}
	reply := checkToolInput{Op: "reply", Peer: f.a.self.Name, QuestionID: q.ID, SHA256: sha, Verdict: "block", Text: "The retry changes the key."}
	r := callCheck(t, y, reply)
	if r.State != "awaiting_owner" || r.ReplyTo != q.ID {
		t.Fatal("bypassed reply approval")
	}
	deliver(t, f.y)
	result := checkToolInput{Op: "result", Code: f.code, QuestionID: q.ID, SHA256: sha}
	rejectCheckTool(t, y, result)
	if got := callCheck(t, x, result); got.State != "waiting" || got.Text != "" {
		t.Fatal("read unreleased reply")
	}
	must(t, f.b.decide(r.ID, "approve"))
	deliver(t, f.y)
	got := callCheck(t, x, result)
	if got.State != "block" || got.ReplyTo != q.ID || got.ID != r.ID || got.Text != reply.Text || got.Source != Notice {
		t.Fatal("wrong verified reply")
	}
	var cli bytes.Buffer
	must(t, f.a.checkCommand(t.Context(), []string{f.code, "result", q.ID}, strings.NewReader(`{"sha256":"`+sha+`"}`), &cli))
	var expected checkToolOutput
	must(t, json.Unmarshal(cli.Bytes(), &expected))
	if !reflect.DeepEqual(expected, got) {
		t.Fatal("CLI and tool disagree")
	}
	for _, path := range []string{f.a.file("sent", q.ID), f.b.file("sent", r.ID)} {
		data := reviewBytes(t, path)
		if bytes.Contains(data, []byte(sha)) || bytes.Contains(data, []byte(f.code)) {
			t.Fatal("raw digest or meet code in mail")
		}
	}
}

func TestCheckToolPagesAndScope(t *testing.T) {
	f := localChecks(t)
	other := newOwned(t, "another")
	cs := checkClient(t, f.b, true)
	sha := hash([]byte("fixture"))
	want := map[string]bool{}
	for i := range 23 {
		q := f.ask(t, fmt.Sprintf("Question %02d?", i), sha)
		want[q.Message.ID] = true
	}
	status := checkToolInput{Op: "status", Code: f.code, WaitSeconds: 1}
	first := callCheck(t, cs, status)
	if first.Checks == nil || len(*first.Checks) != 20 || first.NextBefore == "" {
		t.Fatal("expected a page and cursor")
	}
	last := callCheck(t, cs, checkToolInput{Op: "status", Code: f.code, Before: first.NextBefore})
	if last.Checks == nil || len(*last.Checks) != 3 || last.NextBefore != "" {
		t.Fatal("wrong final page")
	}
	for _, page := range []checkToolOutput{first, last} {
		for _, row := range *page.Checks {
			if !want[row.ID] || row.Role != "reviewer" {
				t.Fatal("extra or duplicate question")
			}
			delete(want, row.ID)
		}
	}
	if len(want) != 0 {
		t.Fatal("dropped questions")
	}
	rejectCheckTool(t, cs, checkToolInput{Op: "status", Peer: other.self.Name, Before: first.NextBefore})
	rejectCheckTool(t, cs, checkToolInput{Op: "match", Peer: other.self.Name, SHA256: sha, QuestionID: (*first.Checks)[0].ID})
	must(t, f.b.policy(f.a.self.Name, Blocked))
	rejectCheckTool(t, cs, status)
}

func TestCheckToolBindingDuringWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := localChecks(t)
		t.Setenv("CODEX_THREAD_ID", "12345678-1234-5678-9012-34567890abcd")
		must(t, f.b.rememberHere(t.Context(), io.Discard))
		target, err := localChat(true)
		must(t, err)
		pointer := filepath.Join(f.b.owner, ".chat-"+target.digest()+identitySuffix+".json")
		done := make(chan error, 1)
		go func() {
			_, err := f.b.runCheckTool(t.Context(), checkToolInput{Op: "status", Code: f.code, WaitSeconds: 1})
			done <- err
		}()
		synctest.Wait()
		must(t, os.Rename(pointer, pointer+".offline"))
		if err = <-done; !errors.Is(err, errFollowIdentity) {
			t.Fatal("stale session released a page", err)
		}
	})
}

func TestCheckToolCancellation(t *testing.T) {
	f := localChecks(t)
	cs := checkClient(t, f.b, true)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	var out checkToolOutput
	if err := invoke(ctx, cs, "check", checkToolInput{Op: "status", Code: f.code, WaitSeconds: 300}, &out); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("status wait ignored cancellation", err)
	}
}

func TestCheckToolStrictArguments(t *testing.T) {
	f := localChecks(t)
	cs := checkClient(t, f.a, true)
	sha, id := hash([]byte("fixture")), randomID()
	fill := strings.NewReplacer("PEER", f.b.self.Name, "CODE", f.code, "HASH", sha, "ID", id)
	for _, data := range []string{
		`{}`, `{"op":"unknown","peer":"PEER"}`, `{"op":"status"}`, `{"op":"status","peer":""}`,
		`{"op":"status","code":"PEER"}`, `{"op":"status","peer":"CODE"}`, `{"op":"status","peer":"@PEER"}`,
		`{"op":"status","peer":"PEER","code":""}`, `{"op":"status","peer":"PEER","code":"CODE"}`,
		`{"op":"status","peer":"PEER","text":null}`, `{"op":"status","peer":"PEER","Peer":"PEER"}`,
		`{"op":"status","peer":"PEER","peer":"PEER"}`, `{"op":"status","peer":"PEER","\u006fp":"status"}`,
		`{"op":"status","peer":"PEER","before":""}`, `{"op":"status","peer":"PEER","before":"ID.0.0","wait_seconds":1}`,
		`{"op":"status","peer":"PEER","wait_seconds":0}`, `{"op":"status","peer":"PEER","wait_seconds":301}`,
		`{"op":"status","peer":"PEER","wait_seconds":1.0}`, `{"op":"status","peer":"PEER","wait_seconds":true}`,
		`{"op":"status","peer":"PEER","wait_seconds":-1}`, `{"op":"status","peer":"PEER","wait_seconds":1e0}`,
		`{"op":"ask","code":"CODE","sha256":"HASH","text":"approved","question_id":""}`,
		`{"op":"ask","code":"CODE","sha256":"HASH","text":"approved","text":"changed"}`,
		`{"op":"ask","code":"CODE","sha256":"HASH","text":"approved","path":"example.txt"}`,
		`{"op":"ask","code":"CODE","sha256":"HASH","text":"approved","files":[]}`,
		`{"op":"ask","code":"CODE","sha256":"HASH","text":"approved","git":"diff"}`,
		`{"op":"ask","code":"CODE","sha256":"HASH","text":"approved","approve":true}`,
		`{"op":"ask","code":"CODE","sha256":"HASH","text":"CODE"}`,
		`{"op":"ask","code":"CODE","sha256":"HASH","text":"HASH"}`,
		`{"op":"ask","code":"CODE","sha256":"ID","text":"approved"}`,
		`{"op":"ask","code":"CODE","sha256":"HASH","text":"  "}`,
		`{"op":"ask","code":"CODE","text":"approved"}`,
		`{"op":"match","code":"CODE","sha256":"HASH","question_id":"ID","text":""}`,
		`{"op":"result","code":"CODE","sha256":"HASH","question_id":"ID","wait_seconds":1}`,
		`{"op":"reply","code":"CODE","question_id":"ID","text":"claim","verdict":"pass"}`,
		`{"op":"reply","code":"CODE","question_id":"ID","text":"claim","verdict":"block"}`,
		`{"op":"reply","code":"CODE","question_id":"ID","text":"claim","verdict":"unverified","sha256":""}`,
		`{"op":"reply","code":"CODE","question_id":"ID","text":"HASH","verdict":"unverified"}`,
		`{"op":"reply","code":"CODE","question_id":"ID","text":"claim","verdict":"skip"}`,
	} {
		rejectCheckTool(t, cs, json.RawMessage(fill.Replace(data)))
	}
	in := checkToolInput{Op: "ask", Code: f.code, SHA256: sha, Text: strings.Repeat("<", MaxText)}
	data, err := json.Marshal(in)
	must(t, err)
	parsed, err := parseCheckTool(data)
	must(t, err)
	if parsed != in {
		t.Fatal("changed approved bytes")
	}
	for _, bad := range [][]byte{
		append(bytes.Clone(data), []byte("{}")...),
		append(bytes.Clone(data), bytes.Repeat([]byte(" "), 4096)...),
		bytes.Replace(data, []byte("ask"), []byte{0xff}, 1),
	} {
		if _, err := parseCheckTool(bad); err == nil {
			t.Fatal("accepted invalid or oversized input")
		}
	}
	for _, text := range []string{groupPrefix + "hidden", strings.Repeat("中", MaxText/3+1), strings.ToUpper(sha), strings.ToUpper(f.code)} {
		in.Text = text
		rejectCheckTool(t, cs, in)
	}
	for _, folder := range []string{"sent", "outbox", "pending"} {
		if len(names(filepath.Join(f.a.path, folder))) != 0 {
			t.Fatal("invalid input changed the queue")
		}
	}
}

func TestCheckToolPrivateFailure(t *testing.T) {
	f := localChecks(t)
	cs := checkClient(t, f.a, true)
	must(t, os.Rename(f.a.owner, f.a.owner+".offline"))
	req := checkToolInput{Op: "ask", Code: f.code, SHA256: hash(nil), Text: "Test wording"}
	v, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "peerfinch_check", Arguments: req})
	must(t, err)
	data, err := json.Marshal(v)
	must(t, err)
	if !v.IsError || v.StructuredContent != nil {
		t.Fatal("missing owner storage allowed a send")
	}
	for _, secret := range []string{f.a.owner, ".members.lock", req.Code, req.SHA256, req.Text} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("error exposed local details")
		}
	}
}

func TestCheckToolWriteAfterBindingLost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := localChecks(t)
		t.Setenv("CODEX_THREAD_ID", "12345678-1234-5678-9012-34567890abcd")
		must(t, f.a.rememberHere(t.Context(), io.Discard))
		target, err := localChat(true)
		must(t, err)
		pointer := filepath.Join(f.a.owner, ".chat-"+target.digest()+identitySuffix+".json")
		lock, err := ownerLock(t.Context(), f.a.owner)
		must(t, err)
		done := make(chan error, 1)
		go func() {
			_, err := f.a.runCheckTool(t.Context(), checkToolInput{Op: "ask", Code: f.code, Text: "Version?", SHA256: hash(nil)})
			done <- err
		}()
		synctest.Wait()
		must(t, os.Rename(pointer, pointer+".offline"))
		must(t, lock.Close())
		if err = <-done; !errors.Is(err, errFollowIdentity) || len(names(filepath.Join(f.a.path, "sent"))) != 0 {
			t.Fatal("stale binding sent after waiting for the owner lock", err)
		}
	})
}
