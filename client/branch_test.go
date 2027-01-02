//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func branchCall(t *testing.T, in patchInput, args string, want error) patchResult {
	t.Helper()
	body, err := json.Marshal(in)
	must(t, err)
	var buf bytes.Buffer
	err = branchCommand(t.Context(), strings.Fields(args+" --approved"), bytes.NewReader(body), &buf)
	if err != want {
		t.Fatalf("branch %s failed, expected %v, got %v", args, want, err)
	}
	if want != nil {
		if buf.Len() != 0 {
			t.Fatal("failed operation returned output")
		}
		return patchResult{}
	}
	var r patchResult
	must(t, json.Unmarshal(buf.Bytes(), &r))
	encoded, err := json.Marshal(r)
	must(t, err)
	if !bytes.Equal(buf.Bytes(), append(encoded, '\n')) {
		t.Fatalf("branch %s leaked extra fields", args)
	}
	return r
}

func branchRequest() patchInput {
	return patchInput{Files: []string{"file"}, Base: branchReadMain, Text: patchQuestionText}
}

func branchStart(t *testing.T, flags string) (patchInput, patchInput) {
	t.Helper()
	ask := branchRequest()
	result := branchCall(t, ask, "ask "+flags+" --share-paths", nil)
	code := patchReviewCode(result.ResultCode)
	if result.State != "waiting" || result.ExpiresAt <= time.Now().UnixMilli() || !validPatchCode(result.ResultCode, "PFR-") ||
		result.ReviewCode != "" || strings.Count(result.Invitation, code) != 1 ||
		!strings.HasSuffix(result.Invitation, `{"base":"refs/heads/main","files":["file"]}`) || !strings.Contains(result.Invitation, "guide branch-worker") {
		t.Fatal("incomplete committed invitation or unexpected names")
	}
	for _, private := range []string{"PFR-", "PFA-", "topic/nested", "http", ask.Text, testChatID, "NO_EXPORT", "@@ -", "+after", "\n"} {
		if strings.Contains(result.Invitation, private) {
			t.Fatal("unexpected content in committed invitation")
		}
	}
	return patchInput{Base: ask.Base, Files: ask.Files, ReviewCode: code}, patchInput{Base: ask.Base, Files: ask.Files, ResultCode: result.ResultCode}
}

func TestBranchCommandApproval(t *testing.T) {
	useHome(t)
	for _, flags := range []string{
		"", "ask", "ask --approved", "ask --helper zh --share-paths", "ask --invite en --approved", "ask --invite zh --share-paths --nearby --approved",
		"ask --helper fr --share-paths --approved", "ask --nearby --invite en --share-paths --approved", "ask --helper zh --approved",
		"read --helper --nearby --approved", "read --nearby --approved", "read --same-question --nearby --approved", "read --file-numbers --helper --approved",
		"reply --file-numbers --approved", "reply --invite --approved", "result --wait 0 --approved", "result --wait 301 --approved",
		"result --helper --approved", "forget --helper --approved", "status --approved", "next --wait 1 --approved", "compare --approved", "recheck --approved", "invite --lang en --approved",
	} {
		var out bytes.Buffer
		if err := branchCommand(t.Context(), strings.Fields(flags), stagedTrapReader{}, &out); err != errBranchInput || out.Len() != 0 {
			t.Fatalf("accepted flags %s", flags)
		}
	}
	args := strings.Fields("ask --invite zh --share-paths --approved")
	for _, actor := range []string{"", "invalid"} {
		t.Setenv("CODEX_THREAD_ID", actor)
		if branchCommand(t.Context(), args, stagedTrapReader{}, io.Discard) != errBranchChat {
			t.Fatal("need a real bound chat")
		}
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	for _, raw := range []string{
		`{"files":["x"],"text":"OK?"}`, `{"base":"main","files":["x"],"text":"OK?"}`, `{"base":"refs/heads/main","files":["x"],"text":"OK?","round":2}`,
		`{"base":"refs/heads/main","files":["x"],"text":"OK?","base":"refs/heads/other"}`, `{"base":"refs/heads/main","files":["x"],"text":"OK?","branch":true}`,
		`{"base":"refs/heads/PFP-codes","files":["x"],"text":"OK?"}`,
	} {
		if err := branchCommand(t.Context(), args, strings.NewReader(raw), io.Discard); err != errBranchInput {
			t.Fatalf("accepted unsupported fields, got %v", err)
		}
	}
	for _, raw := range []string{`{"base":"","files":["x"],"text":"OK?"}`, `{"base":"refs/heads/main","files":["x"],"text":"OK?"}`} {
		if patchCommand(t.Context(), []string{"ask", "--approved"}, strings.NewReader(raw), io.Discard) != errPatchInput {
			t.Fatal("staged command accepted base")
		}
	}
	if _, err := patchDir(false); err == nil {
		t.Fatal("unapproved request created storage")
	}
}

func TestBranchCommandSeparateSources(t *testing.T) {
	branchReadFixture(t)
	stagedWrite(t, "file", "NO_EXPORT staged\n")
	stagedGit(t, "add", "--", "file")
	stagedWrite(t, "file", "NO_EXPORT disk\n")
	before := branchReadCheckout(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result := branchStart(t, "--helper en")
	manual, manualResult := branchStart(t, "--invite zh")
	forgotten := patchInput{ResultCode: result.ResultCode}
	branchCall(t, read, "read --helper", errPatchUnavailable)
	refusePatch(t, forgotten, "forget", errPatchUnavailable)
	stagedRead, stagedResult := askPatch(t, patchInput{Files: read.Files, Text: patchQuestionText})
	branchCall(t, patchInput{ResultCode: stagedResult.ResultCode}, "forget", errPatchUnavailable)
	stagedResult.Base = branchReadMain
	branchCall(t, stagedResult, "result", errPatchUnavailable)
	wrong := result
	wrong.Base = "refs/heads/missing"
	if !reflect.DeepEqual(branchCall(t, wrong, "result", nil), patchResult{State: "changed"}) {
		t.Fatal("wrong base disclosed details")
	}
	branchCall(t, patchInput{Base: branchReadMain, ResultCode: result.ResultCode}, "forget", errBranchInput)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	stagedRead.Base = branchReadMain
	branchCall(t, stagedRead, "read", errPatchUnavailable)
	wrong = read
	wrong.Base = ""
	refusePatchHelper(t, wrong, errPatchUnavailable, "read", "--helper")
	branchCall(t, read, "read", errPatchUnavailable)
	branchCall(t, manual, "read --helper", errPatchUnavailable)
	branchCall(t, forgotten, "forget", errPatchUnavailable)
	for _, step := range []struct {
		in    patchInput
		flags string
	}{{read, " --helper"}, {manual, ""}} {
		got := branchCall(t, step.in, "read"+step.flags+" --file-numbers", nil)
		if got.State != "match" || got.Text != patchQuestionText || !validPatchCode(got.AnswerCode, "PFA-") || len(got.Changes) != 1 ||
			!strings.Contains(got.Changes[0].Patch, "+after") || strings.Contains(got.Changes[0].Patch, "NO_EXPORT") {
			t.Fatal("expected only committed changes")
		}
		answer := patchInput{Base: read.Base, Files: read.Files, AnswerCode: got.AnswerCode, Verdict: "block", Text: patchAnswerText}
		t.Setenv("CODEX_THREAD_ID", twoThirdChat)
		branchCall(t, step.in, "read"+step.flags, errPatchUnavailable)
		branchCall(t, answer, "reply"+step.flags, errPatchUnavailable)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		for range 2 {
			if !reflect.DeepEqual(branchCall(t, answer, "reply"+step.flags, nil), patchResult{State: "answered"}) {
				t.Fatal("unexpected reply")
			}
		}
		answer.Verdict = "pass"
		branchCall(t, answer, "reply"+step.flags, errPatchDone)
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	for _, rec := range []patchInput{result, manualResult} {
		if !reflect.DeepEqual(branchCall(t, rec, "result --wait 1", nil), patchResult{State: "answered", Text: patchAnswerText, Verdict: "block"}) {
			t.Fatal("wrong result")
		}
		dir, err := patchDir(false)
		must(t, err)
		data, err := os.ReadFile(patchPath(dir, patchAnswerCode(patchReviewCode(rec.ResultCode))))
		must(t, err)
		var record patchRecord
		must(t, json.Unmarshal(data, &record))
		if !record.Question.Branch || record.paired() {
			t.Fatal("committed review became a staged review contact")
		}
		for _, private := range []string{"NO_EXPORT", "topic/nested", branchReadMain, "+after", "PFA-", "PFR-", "PFP-", stagedGit(t, "rev-parse", "HEAD"), testChatID} {
			if strings.Contains(string(data), private) {
				t.Fatal("review recorded unnecessary data")
			}
		}
		if !reflect.DeepEqual(branchCall(t, patchInput{ResultCode: rec.ResultCode}, "forget", nil), patchResult{State: "forgotten"}) {
			t.Fatal("unexpected receipt")
		}
		branchCall(t, rec, "result", errPatchUnavailable)
	}
	if !reflect.DeepEqual(before, branchReadCheckout(t)) {
		t.Fatal("review changed checkout")
	}
}

func TestBranchCommandMovesBeforeReply(t *testing.T) {
	branchReadFixture(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result := branchStart(t, "--invite en")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	match := branchCall(t, read, "read", nil)
	if match.State != "match" {
		t.Fatal("expected a claim")
	}
	stagedGit(t, "commit", "--allow-empty", "-qm", "unrelated")
	answer := patchInput{Base: read.Base, Files: read.Files, AnswerCode: match.AnswerCode, Verdict: "pass", Text: patchAnswerText}
	for _, r := range []patchResult{branchCall(t, read, "read", nil), branchCall(t, answer, "reply", nil)} {
		if !reflect.DeepEqual(r, patchResult{State: "changed"}) {
			t.Fatal("reported stale change")
		}
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if !reflect.DeepEqual(branchCall(t, result, "result", nil), patchResult{State: "changed"}) {
		t.Fatal("result disclosed stale data")
	}
	stagedGit(t, "checkout", "-q", "main")
	branchCall(t, branchRequest(), "ask --helper en --share-paths", errBranchSelection)
	if branchCall(t, patchInput{ResultCode: result.ResultCode}, "forget", nil).State != "forgotten" {
		t.Fatal("cannot forget after movement")
	}
}
