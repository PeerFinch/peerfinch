//go:build !devicecheck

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
)

const (
	patchDoc          = "lib/NO_EXPORT 购物车.go"
	patchNeighbor     = "NO_EXPORT_else.txt"
	patchQuestionText = "Can retries duplicate a charge?"
	patchAnswerText   = "Block until a failed retry is covered."
)

func patchFixture(t *testing.T) patchInput {
	t.Helper()
	newStagedRepo(t)
	stagedWrite(t, patchDoc, "base\n")
	stagedCommit(t)
	stagedWrite(t, patchDoc, "NO_EXPORT staged\n")
	stagedWrite(t, patchNeighbor, "NO_EXPORT neighbor\n")
	stagedGit(t, "add", "-A")
	stagedWrite(t, patchDoc, "NO_EXPORT unstaged\n")
	return patchInput{Files: []string{patchDoc}, Text: patchQuestionText}
}

func TestPatchAskSavedOnly(t *testing.T) {
	ask := patchFixture(t)
	// Unstage only this path. Keep the working file and another staged
	// change intact.
	stagedGit(t, "reset", "-q", "HEAD", "--", patchDoc)
	index := func() string { return stagedGit(t, "ls-files", "--stage") }
	before := index()
	for _, lang := range []string{"en", "zh"} {
		for _, partial := range []bool{false, true} {
			input := ask
			if partial {
				input.Files = []string{patchNeighbor, patchDoc}
			}
			body, err := json.Marshal(input)
			must(t, err)
			var out bytes.Buffer
			err = patchCommand(t.Context(), []string{"ask", "--invite", lang, "--approved"}, bytes.NewReader(body), &out)
			need := map[string]string{"zh": "暂存", "en": "staged"}[lang]
			noInvite := map[string]string{"zh": "未创建邀请", "en": "No invitation created"}[lang]
			if err == nil || !strings.Contains(err.Error(), need) || !strings.Contains(err.Error(), noInvite) ||
				strings.Contains(err.Error(), "NO_EXPORT") || out.Len() != 0 || index() != before {
				t.Fatalf("%s saved-only request should explain how to select staged changes without publishing", lang)
			}
		}
	}
	raw, err := os.ReadFile(patchDoc)
	must(t, err)
	if string(raw) != "NO_EXPORT unstaged\n" {
		t.Fatal("changed the working file")
	}
	// The user now stages only the intended edit. A fresh review can start.
	stagedGit(t, "add", "--", patchDoc)
	result, err := invokePatch(t.Context(), ask, "ask", "--invite", "zh")
	must(t, err)
	if result.State != "waiting" || result.Invitation == "" || result.ResultCode == "" {
		t.Fatal("expected a new invitation after selecting the changes")
	}
}

func invokePatch(ctx context.Context, in patchInput, args ...string) (patchResult, error) {
	data, err := json.Marshal(in)
	if err != nil {
		return patchResult{}, err
	}
	var out bytes.Buffer
	if err := patchCommand(ctx, append(args, "--approved"), bytes.NewReader(data), &out); err != nil {
		if out.Len() != 0 || strings.Contains(err.Error(), "NO_EXPORT") {
			return patchResult{}, errors.New("partial output or private diagnostic")
		}
		return patchResult{}, err
	}
	var r patchResult
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		return patchResult{}, err
	}
	canonical, err := json.Marshal(r)
	if err != nil || !bytes.Equal(append(canonical, '\n'), out.Bytes()) {
		return patchResult{}, errors.New("unexpected response fields")
	}
	return r, nil
}

func expectPatch(t *testing.T, in patchInput, want patchResult, args ...string) {
	t.Helper()
	result, err := invokePatch(t.Context(), in, args...)
	must(t, err)
	if !reflect.DeepEqual(result, want) {
		t.Fatalf("unexpected response to %s, wanted %s, received %s", args[0], want.State, result.State)
	}
}

func refusePatch(t *testing.T, in patchInput, op string, want error) {
	t.Helper()
	if _, err := invokePatch(t.Context(), in, op); err != want {
		t.Fatalf("%s: expected %v, got %v", op, want, err)
	}
}

func askPatch(t *testing.T, in patchInput) (patchInput, patchInput) {
	t.Helper()
	start := time.Now().UnixMilli()
	q, err := invokePatch(t.Context(), in, "ask")
	must(t, err)
	if !validPatchCode(q.ResultCode, "PFR-") || !validPatchCode(q.ReviewCode, "PFP-") ||
		q.ResultCode[4:] == q.ReviewCode[4:] || q.ExpiresAt < start+patchTTL || q.ExpiresAt > time.Now().UnixMilli()+patchTTL ||
		!reflect.DeepEqual(q, patchResult{State: "waiting", ReviewCode: q.ReviewCode, ResultCode: q.ResultCode, ExpiresAt: q.ExpiresAt}) {
		t.Fatal("unexpected question receipt")
	}
	return patchInput{Files: in.Files, ReviewCode: q.ReviewCode}, patchInput{Files: in.Files, ResultCode: q.ResultCode}
}

func readPatch(t *testing.T, read patchInput) patchInput {
	t.Helper()
	r, err := invokePatch(t.Context(), read, "read")
	must(t, err)
	if r.State != "match" || r.Text != patchQuestionText || !validPatchCode(r.AnswerCode, "PFA-") ||
		len(r.Changes) != len(read.Files) || r.ReviewCode != "" || r.ResultCode != "" || r.Verdict != "" || r.ExpiresAt != 0 {
		t.Fatal("unexpected review disclosure")
	}
	found := false
	for _, c := range r.Changes {
		if c.Path == patchDoc && c.Status == "M" && strings.Contains(c.Patch, "+NO_EXPORT staged") && !strings.Contains(c.Patch, "unstaged") {
			found = true
		}
	}
	if !found {
		t.Fatal("missing selected staged hunk")
	}
	return patchInput{Files: read.Files, AnswerCode: r.AnswerCode, Text: patchAnswerText, Verdict: "block"}
}

func TestPatchBoundChats(t *testing.T) {
	ask := patchFixture(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result := askPatch(t, ask)
	expectPatch(t, result, patchResult{State: "waiting"}, "result")
	refusePatch(t, read, "read", errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", "")
	refusePatch(t, result, "result", errPatchUnavailable)
	t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
	refusePatch(t, result, "result", errPatchUnavailable)
	refusePatch(t, patchInput{ResultCode: result.ResultCode}, "forget", errPatchUnavailable)
	// Even computing a narrower code cannot substitute for reading the selection.
	unseen := patchInput{Files: read.Files, AnswerCode: patchAnswerCode(read.ReviewCode), Verdict: "pass", Text: "Ready."}
	refusePatch(t, unseen, "reply", errPatchUnavailable)
	wrong := read
	wrong.Files = []string{patchNeighbor}
	expectPatch(t, wrong, patchResult{State: "changed"}, "read")
	refusePatch(t, unseen, "reply", errPatchUnavailable)
	reply := readPatch(t, read)
	if again := readPatch(t, read); again.AnswerCode != reply.AnswerCode {
		t.Fatal("lost the read receipt")
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	refusePatch(t, reply, "reply", errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	refusePatch(t, read, "read", errPatchUnavailable)
	refusePatch(t, reply, "reply", errPatchUnavailable)
	t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
	refusePatch(t, reply, "reply", errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", "")
	for range 2 {
		expectPatch(t, reply, patchResult{State: "answered"}, "reply")
	}
	conflict := reply
	conflict.Verdict = "pass"
	refusePatch(t, conflict, "reply", errPatchDone)
	conflict = reply
	conflict.Text = "Different response."
	refusePatch(t, conflict, "reply", errPatchDone)
	refusePatch(t, read, "read", errPatchDone)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	expectPatch(t, result, patchResult{State: "answered", Verdict: "block", Text: patchAnswerText}, "result", "--wait", "5")
	dir, err := patchDir(false)
	must(t, err)
	peers, err := os.ReadDir(filepath.Dir(dir))
	must(t, err)
	if len(peers) != 1 || peers[0].Name() != "patches-v1" {
		t.Fatal("created unrelated local state")
	}
	records, err := os.ReadDir(dir)
	must(t, err)
	if len(records) != 2 {
		t.Fatal("expected only one review and the store lock")
	}
	for _, f := range records {
		stat, err := f.Info()
		must(t, err)
		if !stat.Mode().IsRegular() || !privateAccountDir(stat) {
			t.Fatal("non-private review state")
		}
		data, err := os.ReadFile(filepath.Join(dir, f.Name()))
		must(t, err)
		for _, secret := range []string{testChatID, resumeThread, read.ReviewCode, reply.AnswerCode, result.ResultCode, "NO_EXPORT", "@@ -", stagedGit(t, "rev-parse", ":"+patchDoc)} {
			if strings.Contains(f.Name()+string(data), secret) {
				t.Fatal("persisted a code, session, path, object ID or patch")
			}
		}
	}
	forget := patchInput{ResultCode: result.ResultCode}
	expectPatch(t, forget, patchResult{State: "forgotten"}, "forget")
	refusePatch(t, result, "result", errPatchUnavailable)
	refusePatch(t, forget, "forget", errPatchUnavailable)
}

func TestPatchFreshness(t *testing.T) {
	ask := patchFixture(t)
	read, result := askPatch(t, ask)
	changed := patchResult{State: "changed"}
	stage := func(body string) {
		t.Helper()
		stagedWrite(t, patchDoc, body)
		stagedGit(t, "add", "--", patchDoc)
	}
	stage("NO_EXPORT edited\n")
	expectPatch(t, read, changed, "read")
	expectPatch(t, result, changed, "result")
	stage("NO_EXPORT staged\n")
	reply := readPatch(t, read)
	stage("NO_EXPORT edited\n")
	expectPatch(t, reply, changed, "reply")
	stage("NO_EXPORT staged\n")
	expectPatch(t, result, patchResult{State: "waiting"}, "result")
	reply.Verdict, reply.Text = "pass", "No duplicate charge."
	expectPatch(t, reply, patchResult{State: "answered"}, "reply")
	answered := patchResult{State: "answered", Verdict: reply.Verdict, Text: reply.Text}
	stagedWrite(t, patchDoc, "another unstaged edit\n")
	stagedWrite(t, patchNeighbor, "other staged edit\n")
	stagedGit(t, "add", "--", patchNeighbor)
	expectPatch(t, result, answered, "result")
	stage("NO_EXPORT edited\n")
	expectPatch(t, result, changed, "result")
	expectPatch(t, reply, changed, "reply")
	stage("base\n")
	expectPatch(t, result, changed, "result")
	stage("NO_EXPORT staged\n")
	expectPatch(t, result, answered, "result")
	// An identical new question has separate capabilities and answer.
	next, nextResult := askPatch(t, ask)
	if next.ReviewCode == read.ReviewCode || nextResult.ResultCode == result.ResultCode {
		t.Fatal("reused a review")
	}
	expectPatch(t, nextResult, patchResult{State: "waiting"}, "result")
	expectPatch(t, patchInput{ResultCode: result.ResultCode}, patchResult{State: "forgotten"}, "forget")
	readPatch(t, next)
}

func TestPatchStrictConsent(t *testing.T) {
	useHome(t)
	reject := func(in io.Reader, args ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := patchCommand(t.Context(), args, in, &out); err != errPatchInput || out.Len() != 0 {
			t.Fatal("accepted invalid request or disclosed details")
		}
	}
	for _, args := range [][]string{
		{}, {"ask"}, {"read", "PFP-" + randomID(), "--approved"}, {"reply", "--approved", "--approved"},
		{"bad", "--approved"}, {"ask", "--wait", "1", "--approved"}, {"result", "--wait", "300"}, {"forget", "--wait", "1", "--approved"},
	} {
		reject(stagedTrapReader{}, args...)
	}
	for _, n := range []string{"0", "-1", "301", "01", "+1", "1.5", "1s", ""} {
		reject(stagedTrapReader{}, "result", "--wait", n, "--approved")
	}
	reject(nil, "ask", "--approved")
	for _, body := range []string{
		"", "null", "{}", "[]", `{"files":["x"],"text":"ask"}{}`,
		`{"files":["x"],"text":false}`, `{"files":["x"]}`,
		`{"files":["x"],"text":"ask","text":"ask"}`, `{"files":["x"],"text":"ask","extra":false}`,
		`{"Files":["x"],"text":"ask"}`, `{"files":["x"],"text":null}`, `{"files":["x"],"text":"ask","result_code":""}`,
		`{"files":["x","x"],"text":"ask"}`, `{"files":["a","b","c","d","e"],"text":"ask"}`,
		`{"files":["credentials.json"],"text":"ask"}`, `{"files":[".x"],"text":"ask"}`,
		`{"files":["../x"],"text":"ask"}`, `{"files":["a/../x"],"text":"ask"}`,
		strings.Repeat(" ", 1<<16), "\xff",
	} {
		reject(strings.NewReader(body), "ask", "--approved")
	}
	for _, body := range []string{`{"files":["x"],"text":"\ud800"}`, `{"files":["x"],"text":""}`} {
		var out bytes.Buffer
		if err := patchCommand(t.Context(), []string{"ask", "--approved"}, strings.NewReader(body), &out); err != errPatchText || out.Len() != 0 {
			t.Fatal("invalid wording needs the non-reflecting text guidance")
		}
	}
	for _, text := range []string{" ", "NO_EXPORT.GO", "src/NO_EXPORT.go", "diff --git example", "@@ -1", strings.Repeat("a", 40), strings.Repeat("好", 1500),
		"see /tmp/data", "path=/tmp/data", `open C:\users\me`, testChatID, "PFR-" + randomID(), "PFP-" + randomID(), "PFA-" + randomID(), "nul\x00", "escape\x1b"} {
		payload := patchInput{Files: []string{"src/NO_EXPORT.go"}, Text: text}
		refusePatch(t, payload, "ask", errPatchText)
		payload.AnswerCode = "PFA-" + randomID()
		payload.Verdict = "pass"
		refusePatch(t, payload, "reply", errPatchText)
	}
	refusePatch(t, patchInput{Files: []string{"x"}, AnswerCode: "PFA-" + randomID(), Text: "Ready", Verdict: "approve"}, "reply", errPatchInput)
	refusePatch(t, patchInput{Files: []string{"x"}, ResultCode: "PFP-" + randomID()}, "result", errPatchInput)
	refusePatch(t, patchInput{Files: []string{"x"}, ResultCode: "PFR-" + randomID()}, "forget", errPatchInput)
}

func TestPatchTextGuidance(t *testing.T) {
	newStagedRepo(t)
	const file = "app/drafts.py"
	stagedWrite(t, file, "save_draft()\n")
	stagedGit(t, "add", "--", file)
	files := []string{file}
	rejected := []string{
		"请复核 app/drafts.py 的重试逻辑", "Will a retry of POST /drafts drop an edit?",
		"项目目录：/example/demo，重试会丢稿吗？", "项目在/example/demo里",
		"Check `/example/demo` before retrying.", `看了项目目录：C:\Example\Demo，重试会丢稿吗？`,
	}
	for _, text := range rejected {
		refusePatch(t, patchInput{Files: files, Text: text}, "ask", errPatchText)
	}
	if _, err := patchDir(false); err == nil {
		t.Fatal("created storage for rejected wording")
	}
	for _, text := range []string{"When do read/write races occur?", "读/写会互相影响吗？", strings.Repeat("z", patchTextLimit)} {
		if !validPatchText(text, files) {
			t.Fatal("ordinary wording or the exact byte limit was refused")
		}
	}
	refusePatch(t, patchInput{Files: files, Text: strings.Repeat("z", patchTextLimit+1)}, "ask", errPatchText)
	message := errPatchText.Error()
	for _, clue := range []string{"rephrase", "4096 UTF-8 bytes", "file names", "files", "paths", "API routes", "snippets", "codes", "secrets"} {
		if !strings.Contains(message, clue) {
			t.Fatalf("missing text guidance about %s", clue)
		}
	}
	for _, leak := range []string{"--approved", "drafts", "POST", "请复核", "example", "Example", "项目", "demo", "Demo"} {
		if strings.Contains(message, leak) {
			t.Fatal("reflected a request or blamed approval")
		}
	}
	read, result := askPatch(t, patchInput{Files: files, Text: "重试会覆盖较新的编辑吗？"})
	match, err := invokePatch(t.Context(), read, "read")
	must(t, err)
	path, _ := patchLocation(t, read)
	before, err := os.ReadFile(path)
	must(t, err)
	reply := patchInput{Files: files, AnswerCode: match.AnswerCode, Verdict: "block"}
	for _, text := range rejected {
		reply.Text = text
		refusePatch(t, reply, "reply", errPatchText)
	}
	// A malformed field still gets the usage error, even if the wording is invalid too.
	invalid := reply
	invalid.Verdict = "approve"
	refusePatch(t, invalid, "reply", errPatchInput)
	after, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("a rejected reply modified the review")
	}
	expectPatch(t, result, patchResult{State: "waiting"}, "result")
	reply.Text = "A retry can overwrite a newer edit."
	expectPatch(t, reply, patchResult{State: "answered"}, "reply")
	expectPatch(t, result, patchResult{State: "answered", Verdict: reply.Verdict, Text: reply.Text}, "result")
}
