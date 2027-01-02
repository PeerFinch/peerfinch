//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

func askPatchHelper(t *testing.T, ask patchInput, lang string) (patchInput, patchInput) {
	t.Helper()
	t.Setenv("CODEX_THREAD_ID", testChatID)
	r, err := invokePatch(t.Context(), ask, "ask", "--helper", lang, "--share-paths")
	must(t, err)
	if !validPatchCode(r.ResultCode, "PFR-") || r.ExpiresAt <= time.Now().UnixMilli() ||
		!reflect.DeepEqual(r, patchResult{State: "waiting", ResultCode: r.ResultCode, Invitation: r.Invitation, ExpiresAt: r.ExpiresAt}) {
		t.Fatal("unexpected helper receipt")
	}
	code := patchReviewCode(r.ResultCode)
	paths, err := json.Marshal(ask.Files)
	must(t, err)
	one := map[string]string{"en": "one fresh independent subagent", "zh": "一个独立子 Agent"}[lang]
	if !strings.Contains(r.Invitation, one) || !strings.Contains(r.Invitation, "guide patch-worker") ||
		strings.Count(r.Invitation, " "+code+" ") != 1 || !strings.HasSuffix(r.Invitation, string(paths)) {
		t.Fatal("worker needs one scoped task with the approved paths in the original order")
	}
	for _, forbidden := range []string{"https:", "http:", "PFA-", "PFR-", "\n", ask.Text, testChatID, "NO_EXPORT staged"} {
		if strings.Contains(r.Invitation, forbidden) {
			t.Fatal("unexpected private or external content in worker task")
		}
	}
	return patchInput{Files: ask.Files, ReviewCode: code}, patchInput{Files: ask.Files, ResultCode: r.ResultCode}
}

func refusePatchHelper(t *testing.T, in patchInput, want error, args ...string) {
	t.Helper()
	if _, err := invokePatch(t.Context(), in, args...); err != want {
		t.Fatalf("expected %v, got %v for %s", want, err, args[0])
	}
}

func TestPatchHelperConsent(t *testing.T) {
	useHome(t)
	for _, line := range []string{
		"ask --helper zh --share-paths", "ask --helper zh --approved", "ask --helper fr --share-paths --approved",
		"ask --nearby --helper en --share-paths --approved", "ask --invite en --helper --share-paths --approved",
		"ask --helper en --share-paths --file-numbers --approved", "ask --helper --share-paths en --approved",
		"read --helper", "read --helper --nearby --approved", "read --file-numbers --helper --approved",
		"read --helper --helper --approved", "reply --helper --file-numbers --approved", "reply --helper",
		"status --helper --approved", "invite --helper en --share-paths --approved", "recheck --helper --approved",
		"next --helper --wait 1 --approved", "result --helper --approved", "compare --helper --approved", "forget --helper --approved",
	} {
		var out bytes.Buffer
		if err := patchCommand(t.Context(), strings.Fields(line), stagedTrapReader{}, &out); err != errPatchInput || out.Len() != 0 {
			t.Fatalf("bad flags must fail before stdin for %s", line)
		}
	}
	args := []string{"ask", "--helper", "zh", "--share-paths", "--approved"}
	for _, id := range []string{"", "invalid"} {
		t.Setenv("CODEX_THREAD_ID", id)
		if err := patchCommand(t.Context(), args, stagedTrapReader{}, io.Discard); err != errPatchHelperChat {
			t.Fatal("a worker task needs an identified parent before input")
		}
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	for _, raw := range []string{
		`{"files":["ok.go"],"text":"Retry?","helper":true}`,
		`{"files":["ok.go"],"text":"Retry?","round":2}`,
		`{"files":["ok.go"],"text":"Retry?","text":"Second?"}`,
	} {
		if patchCommand(t.Context(), args, strings.NewReader(raw), io.Discard) != errPatchInput {
			t.Fatal("accepted extra fields")
		}
	}
	in := patchInput{Files: []string{"file [1].go"}, Text: patchQuestionText}
	refusePatchHelper(t, in, errPatchHelperPath, args[:4]...)
	if _, err := patchDir(false); err == nil {
		t.Fatal("refused task touched storage")
	}
}

func TestPatchHelperSeparateChats(t *testing.T) {
	ask := patchFixture(t)
	read, result := askPatchHelper(t, ask, "zh")
	ordinary, _ := askPatch(t, ask)
	forget := patchInput{ResultCode: result.ResultCode}
	inviteLine(t, result, "en", true, errPatchUnavailable)
	refusePatchHelper(t, read, errPatchUnavailable, "read", "--helper")
	t.Setenv("CODEX_THREAD_ID", "")
	refusePatchHelper(t, read, errPatchHelperChat, "read", "--helper")
	refusePatch(t, read, "read", errPatchUnavailable)
	refusePatch(t, result, "result", errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	refusePatch(t, read, "read", errPatchUnavailable)
	refusePatchHelper(t, ordinary, errPatchUnavailable, "read", "--helper")
	manualReply := readPatch(t, ordinary)
	refusePatchHelper(t, manualReply, errPatchUnavailable, "reply", "--helper")
	expectPatch(t, manualReply, patchResult{State: "answered"}, "reply")
	reply := patchInput{Files: read.Files, AnswerCode: patchAnswerCode(read.ReviewCode), Verdict: "block", Text: patchAnswerText}
	refusePatchHelper(t, reply, errPatchUnavailable, "reply", "--helper")
	later := read
	later.Round = 2
	refusePatchHelper(t, later, errPatchInput, "read", "--helper")
	match, err := invokePatch(t.Context(), read, "read", "--helper")
	must(t, err)
	if match.State != "match" || match.Text != ask.Text || match.AnswerCode != reply.AnswerCode || len(match.Changes) != 1 ||
		!strings.Contains(match.Changes[0].Patch, "+NO_EXPORT staged") || strings.Contains(match.Changes[0].Patch, "unstaged") {
		t.Fatal("expected only the selected staged hunk and its reply receipt")
	}
	refusePatch(t, reply, "reply", errPatchUnavailable)
	refusePatch(t, result, "result", errPatchUnavailable)
	refusePatch(t, result, "compare", errPatchUnavailable)
	refusePatch(t, forget, "forget", errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", twoThirdChat)
	refusePatchHelper(t, read, errPatchUnavailable, "read", "--helper")
	refusePatchHelper(t, reply, errPatchUnavailable, "reply", "--helper")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	expectPatch(t, reply, patchResult{State: "answered"}, "reply", "--helper")
	refusePatchHelper(t, read, errPatchDone, "read", "--helper")
	refusePatch(t, read, "status", errPatchUnavailable)
	refusePatchHelper(t, read, errPatchUnavailable, "next", "--wait", "1")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	expectPatch(t, result, patchResult{State: "answered", Text: reply.Text, Verdict: reply.Verdict}, "result", "--wait", "1")
	expectPatch(t, result, patchResult{State: "different_files", Files: []patchFileState{{Path: patchDoc, State: "different_bytes"}}}, "compare")
	refusePatch(t, result, "status", errPatchUnavailable)
	recheck := result
	recheck.Round, recheck.Text = 2, patchFixQuestion
	refusePatch(t, recheck, "recheck", errPatchUnavailable)
	raw, err := json.Marshal(result)
	must(t, err)
	if err := readyFromPatch(t.Context(), bytes.NewReader(raw), io.Discard, true); err != errReadyFromPatch {
		t.Fatal("a one-use worker must not be eligible as a continuing reviewer")
	}
	summary, err := json.Marshal(map[string]any{"goal": "Retry", "context": "One charge.", "next": "Check for two charges.", "files": result.Files, "result_code": result.ResultCode})
	must(t, err)
	saveForNextChat(t, string(summary))
	expectPatch(t, forget, patchResult{State: "forgotten"}, "forget")
	refusePatch(t, result, "result", errPatchUnavailable)
}

func TestPatchHelperStagedVersionAndLabels(t *testing.T) {
	ask := patchFixture(t)
	ask.Files, ask.Text = append(ask.Files, patchNeighbor), numberedQuestion
	read, result := askPatchHelper(t, ask, "en")
	plain, _ := askPatch(t, ask)
	read.Files = []string{patchNeighbor, patchDoc}
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	changed := patchResult{State: "changed"}
	expectPatch(t, patchInput{Files: []string{patchDoc}, ReviewCode: read.ReviewCode}, changed, "read", "--helper")
	stagePatchFix(t, "edited")
	expectPatch(t, read, changed, "read", "--helper", "--file-numbers")
	stagePatchFix(t, "NO_EXPORT staged")
	t.Setenv("CODEX_THREAD_ID", twoThirdChat)
	manual, err := invokePatch(t.Context(), plain, "read", "--file-numbers")
	must(t, err)
	match, err := invokePatch(t.Context(), read, "read", "--helper", "--file-numbers")
	must(t, err)
	if match.State != "match" || len(match.Changes) != 2 || !reflect.DeepEqual(match.Changes, manual.Changes) ||
		match.Changes[1].Citation != "File 2 of 2 (UTF-8 order)." || match.Changes[1].Path != patchDoc {
		t.Fatal("helper labels must follow the same verified staged selection as ordinary reads")
	}
	reply := patchInput{Files: ask.Files, AnswerCode: match.AnswerCode, Verdict: "block", Text: match.Changes[1].Citation + " " + patchAnswerText}
	stagePatchFix(t, "changed before reply")
	expectPatch(t, reply, changed, "reply", "--helper")
	stagePatchFix(t, "NO_EXPORT staged")
	expectPatch(t, reply, patchResult{State: "answered"}, "reply", "--helper")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	want := patchResult{State: "answered", Text: reply.Text, Verdict: reply.Verdict}
	expectPatch(t, result, want, "result")
	want.CitedFile = &patchCitedFile{Number: 2, Count: 2, Path: patchDoc}
	expectPatch(t, result, want, "result", "--file-numbers")
	stagePatchFix(t, "changed after review")
	expectPatch(t, result, changed, "result", "--wait", "1", "--file-numbers")
	expectPatch(t, result, changed, "compare")
	path, key := patchLocation(t, read)
	data, err := os.ReadFile(path)
	must(t, err)
	for _, private := range []string{read.ReviewCode, key, result.ResultCode, testChatID, twoThirdChat, "NO_EXPORT", "@@ -", "guide patch-worker"} {
		if bytes.Contains(data, []byte(private)) {
			t.Fatal("stored a code, path, task, session or hunk")
		}
	}
}

func TestPatchHelperRecordCompatibility(t *testing.T) {
	ask := patchFixture(t)
	read, result := askPatchHelper(t, ask, "en")
	path, key := patchLocation(t, read)
	var original patchRecord
	must(t, exchangeRecord(path, handoffLimit, &original))
	if !original.Question.Helper {
		t.Fatal("missing stored task mode")
	}
	legacy := original
	legacy.Question.Helper = false
	if legacy.valid(key, original.Question.Created) {
		t.Fatal("unchanged receipt accepted a different mode")
	}
	legacy.Digest = ""
	raw, err := json.Marshal(legacy)
	must(t, err)
	if bytes.Contains(raw, []byte("helper")) {
		t.Fatal("changed the manual encoding")
	}
	legacy.Digest = hash([]byte("PeerFinch patch record v1\n" + key + "\n" + string(raw)))
	if !legacy.valid(key, legacy.Question.Created) {
		t.Fatal("manual review digest changed")
	}
	for _, change := range []func(*patchRecord){
		func(r *patchRecord) { r.Question.Owner = patchUnbound },
		func(r *patchRecord) { r.Reviewer = patchUnbound },
		func(r *patchRecord) { r.Question.Nearby = true },
		func(r *patchRecord) { r.Question.Round = 2; r.Reviewer = hash([]byte("other")) },
		func(r *patchRecord) {
			r.Question.ContextRound = 2
			r.Reviewer = hash([]byte("other"))
			r.Verdict, r.Text = "unverified", "Need context."
		},
	} {
		bad := original
		change(&bad)
		bad.Digest = bad.digest(key)
		must(t, writeJSON(path, bad))
		refusePatch(t, result, "result", errPatchUnavailable)
	}
}

func TestPatchHelperConcurrentAnswers(t *testing.T) {
	read, result := askPatchHelper(t, patchFixture(t), "en")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	match, err := invokePatch(t.Context(), read, "read", "--helper")
	must(t, err)
	first := patchInput{Files: read.Files, AnswerCode: match.AnswerCode, Verdict: "block", Text: patchAnswerText}
	second := first
	second.Verdict, second.Text = "pass", "Retry is idempotent."
	a := asyncPatch(t.Context(), first, "reply", "--helper")
	b := asyncPatch(t.Context(), second, "reply", "--helper")
	manual := asyncPatch(t.Context(), first, "reply")
	x, y, m := <-a, <-b, <-manual
	if m.err != errPatchUnavailable {
		t.Fatal("manual reply crossed the mode boundary")
	}
	winner := first
	if x.err == errPatchDone {
		winner, x, y = second, y, x
	}
	if x.err != nil || x.result.State != "answered" || y.err != errPatchDone {
		t.Fatalf("expected exactly one committed reply, got %v and %v", x.err, y.err)
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	expectPatch(t, result, patchResult{State: "answered", Text: winner.Text, Verdict: winner.Verdict}, "result")
}

// Use separate test processes so a race between two host identities never
// requires mutating the process environment while either command is running.
func TestPatchHelperCompetingClaims(t *testing.T) {
	if len(os.Args) == 4 && os.Args[2] == "--" && os.Args[3] == "fixture-worker" {
		var out bytes.Buffer
		err := patchCommand(t.Context(), []string{"read", "--helper", "--approved"}, os.Stdin, &out)
		if err == errPatchUnavailable && out.Len() == 0 {
			return
		}
		must(t, err)
		var r patchResult
		must(t, json.Unmarshal(out.Bytes(), &r))
		if r.State != "match" || len(r.Changes) != 1 || !validPatchCode(r.AnswerCode, "PFA-") {
			t.Fatal("invalid worker claim")
		}
		_, err = io.WriteString(os.Stdout, "claimed\n")
		must(t, err)
		return
	}
	read, _ := askPatchHelper(t, patchFixture(t), "zh")
	raw, err := json.Marshal(read)
	must(t, err)
	exe, err := os.Executable()
	must(t, err)
	var cmds [2]*exec.Cmd
	var outputs [2]bytes.Buffer
	for i, id := range []string{resumeThread, twoThirdChat} {
		c := exec.CommandContext(t.Context(), exe, "-test.run=^TestPatchHelperCompetingClaims$", "--", "fixture-worker")
		c.Env = append(os.Environ(), "CODEX_THREAD_ID="+id)
		c.Stdin, c.Stdout = bytes.NewReader(raw), &outputs[i]
		must(t, c.Start())
		cmds[i] = c
	}
	claims := 0
	for i, c := range cmds {
		must(t, c.Wait())
		claims += bytes.Count(outputs[i].Bytes(), []byte("claimed\n"))
	}
	if claims != 1 {
		t.Fatal("expected exactly one successful worker claim")
	}
}
