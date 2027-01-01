//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const contextPrefix = "NO_EXPORT outside\n" + "NO_EXPORT guard\n"

func contextBody(value string) string {
	return contextPrefix + strings.Repeat("context\n", 39) + value
}

func contextFixture(t *testing.T) (a, b patchInput) {
	t.Helper()
	newStagedRepo(t)
	stagedWrite(t, patchDoc, contextBody("before")+"\n")
	stagedCommit(t)
	stagePatchFix(t, contextBody("NO_EXPORT staged"))
	stagedWrite(t, patchDoc, "NO_EXPORT working\n")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	b, a = askPatch(t, patchInput{Files: []string{patchDoc}, Text: patchQuestionText})
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	first, err := invokePatch(t.Context(), b, "read")
	must(t, err)
	if strings.Contains(first.Changes[0].Patch, "guard") {
		t.Fatal("initial read widened")
	}
	expectPatch(t, patchInput{Files: b.Files, AnswerCode: first.AnswerCode, Verdict: "unverified", Text: patchGap}, patchResult{State: "answered"}, "reply")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	a.Round, b.Round = 2, 2
	return
}

func contextOp(t *testing.T, op string, in patchInput) patchResult {
	t.Helper()
	out, err := invokePatch(t.Context(), in, op, "--same-question", "--nearby")
	must(t, err)
	return out
}

func rejectContext(t *testing.T, op string, in patchInput, want error) {
	t.Helper()
	if _, err := invokePatch(t.Context(), in, op, "--same-question", "--nearby"); err != want {
		t.Fatalf("expected %v, got %v", want, err)
	}
}

func expectContextStatus(t *testing.T, in patchInput, want patchStatus) {
	t.Helper()
	in.Round = 0
	data, err := json.Marshal(in)
	must(t, err)
	var out bytes.Buffer
	must(t, patchCommand(t.Context(), []string{"status", "--approved"}, bytes.NewReader(data), &out))
	expected, err := json.Marshal(want)
	must(t, err)
	if !bytes.Equal(out.Bytes(), append(expected, '\n')) {
		t.Fatal("unexpected status or leaked data")
	}
}

func TestPatchContextConsentAndRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := contextFixture(t)
		previous, firstRead := a, b
		previous.Round, firstRead.Round = 0, 0
		path, _ := patchLocation(t, b)
		var old patchRecord
		must(t, exchangeRecord(path, handoffLimit, &old))
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		next := asyncPatchNext(t.Context(), firstRead, "300")
		synctest.Wait()
		t.Setenv("CODEX_THREAD_ID", testChatID)
		request := contextOp(t, "recheck", a)
		meta := &patchContextRequest{Round: 2, PreviousRound: 1, FixRound: 3, MaxLinesEachSide: 40}
		if !reflect.DeepEqual(request, patchResult{State: "waiting", Nearby: true, SameQuestion: true, Round: 2, ExpiresAt: old.Question.Expires, PendingContext: meta}) {
			t.Fatal("wrong request metadata")
		}
		reserved, err := os.ReadFile(path)
		must(t, err)
		yes, no := true, false
		pending := patchStatus{State: "known", Round: 1, Nearby: &no, HasAnswer: &yes, ExpiresAt: old.Question.Expires, PendingContext: meta}
		expectContextStatus(t, a, pending)
		expectPatch(t, previous, patchResult{State: "answered", Verdict: "unverified", Text: patchGap}, "result")
		expectPatch(t, a, patchResult{State: "waiting", Round: 2, Nearby: true, SameQuestion: true, PendingContext: meta}, "result")
		expectPatch(t, a, patchResult{State: "waiting", Round: 2}, "compare")
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		// Pending requests are metadata only for both live and resumed waits.
		for _, call := range []<-chan patchNextCall{next, asyncPatchNext(t.Context(), firstRead, "1")} {
			got := <-call
			must(t, got.err)
			expected, err := json.Marshal(patchStatus{State: "confirm_context", PendingContext: meta, ExpiresAt: old.Question.Expires})
			must(t, err)
			if got.body != string(expected)+"\n" {
				t.Fatal("next authorized a read or leaked a finding")
			}
		}
		expectContextStatus(t, b, pending)
		{
			gitPath := os.Getenv("PATH")
			t.Setenv("PATH", t.TempDir())
			refusePatch(t, b, "read", errPatchContext)
			if _, err := invokePatch(t.Context(), b, "read", "--nearby"); err != errPatchContext {
				t.Fatal("ordinary nearby accepted")
			}
			stale := b
			stale.AnswerCode, stale.Text, stale.Verdict = patchAnswerCode(b.ReviewCode), patchGap, "unverified"
			refusePatch(t, stale, "reply", errPatchRound)
			refusePatchNext(t, b, errPatchRound)
			for _, id := range []string{"", testChatID, "00000000-1111-2222-3333-444444444444"} {
				t.Setenv("CODEX_THREAD_ID", id)
				rejectContext(t, "read", b, errPatchUnavailable)
			}
			t.Setenv("PATH", gitPath)
		}
		still, err := os.ReadFile(path)
		must(t, err)
		if !bytes.Equal(reserved, still) {
			t.Fatal("pending record mutated before a matched read")
		}
		t.Setenv("CODEX_THREAD_ID", testChatID)
		waiting := asyncPatch(t.Context(), a, "result", "--wait", "300")
		synctest.Wait()
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		match := contextOp(t, "read", b)
		if match.State != "match" || !match.Nearby || !match.SameQuestion || match.Round != 2 || match.Text != patchQuestionText ||
			!validPatchCode(match.AnswerCode, "PFA-") || match.AnswerCode == patchAnswerCode(b.ReviewCode) || len(match.Changes) != 1 ||
			!strings.Contains(match.Changes[0].Patch, "guard") || strings.Contains(match.Changes[0].Patch, "outside") || strings.Contains(match.Changes[0].Patch, "working") {
			t.Fatal("wrong scope, question, version or receipt")
		}
		if contextOp(t, "read", b).AnswerCode != match.AnswerCode {
			t.Fatal("lost receipt after recovery")
		}
		refusePatch(t, b, "read", errPatchContext)
		refusePatchNext(t, firstRead, errPatchRound)
		expectContextStatus(t, b, patchStatus{State: "known", Round: 2, Nearby: &yes, SameQuestion: true, HasAnswer: &no, ExpiresAt: old.Question.Expires})
		reply := b
		reply.AnswerCode, reply.Text, reply.Verdict = patchAnswerCode(b.ReviewCode), patchAnswerText, "block"
		refusePatch(t, reply, "reply", errPatchReceipt)
		reply.AnswerCode = match.AnswerCode
		expectPatch(t, reply, patchResult{State: "answered", Round: 2}, "reply")
		t.Setenv("CODEX_THREAD_ID", testChatID)
		got := <-waiting
		must(t, got.err)
		if !reflect.DeepEqual(got.result, patchResult{State: "answered", Round: 2, Nearby: true, SameQuestion: true, Verdict: "block", Text: patchAnswerText}) {
			t.Fatal("wait returned wrong answer")
		}
		refusePatch(t, previous, "result", errPatchRound)
		expectPatch(t, a, patchResult{State: "different_files", Round: 2, Files: []patchFileState{{patchDoc, "different_bytes"}}}, "compare")
		body, err := os.ReadFile(path)
		must(t, err)
		for _, private := range []string{"NO_EXPORT", "@@ -", patchGap, b.ReviewCode, a.ResultCode, match.AnswerCode, testChatID, resumeThread} {
			if bytes.Contains(body, []byte(private)) {
				t.Fatal("record leaked private material")
			}
		}
		// The additional context was for one version only.
		stagePatchFix(t, contextBody("fixed"))
		a.Round, a.Text = 3, patchFixQuestion
		if _, err := invokePatch(t.Context(), a, "recheck", "--nearby"); err != errPatchNearby {
			t.Fatal("scope persisted into ordinary fix")
		}
		expectPatch(t, a, patchResult{State: "waiting", Round: 3, ExpiresAt: old.Question.Expires}, "recheck")
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		expectPatchReady(t, <-asyncPatchNext(t.Context(), b, "1"), 3, false, old.Question.Expires)
		b.Round = 3
		rejectContext(t, "read", b, errPatchContext)
		fixed, err := invokePatch(t.Context(), b, "read")
		must(t, err)
		if fixed.SameQuestion || fixed.Nearby || strings.Contains(fixed.Changes[0].Patch, "guard") {
			t.Fatal("new version widened")
		}
	})
}

func TestPatchContextExactApproval(t *testing.T) {
	a, b := contextFixture(t)
	for _, op := range []string{"read", "recheck"} {
		for _, suffix := range []string{"--same-question --nearby", "--same-question --approved", "--nearby --same-question --approved", "--same-question --nearby --nearby --approved", "--same-question --nearby --wait 1 --approved"} {
			var out bytes.Buffer
			if err := patchCommand(t.Context(), strings.Fields(op+" "+suffix), stagedTrapReader{}, &out); err != errPatchInput || out.Len() != 0 {
				t.Fatal("invalid flags consumed input")
			}
		}
	}
	for _, op := range []string{"status", "next", "result", "ask", "compare", "invite", "reply", "forget"} {
		var out bytes.Buffer
		if err := patchCommand(t.Context(), []string{op, "--same-question", "--nearby", "--approved"}, stagedTrapReader{}, &out); err != errPatchInput || out.Len() != 0 {
			t.Fatal("wrong op consumed input")
		}
	}
	for _, in := range []patchInput{a, b} {
		op := "recheck"
		if in.ReviewCode != "" {
			op = "read"
		}
		raw, err := json.Marshal(in)
		must(t, err)
		for _, bad := range []string{"0", "1", "null", "2.0", "-2", "4294967296", `"2"`, `2,"round":2`, `2,"text":""`, `2,"text":"a different question"`, `2,"nearby":true`, `2,"same_question":true`} {
			var out bytes.Buffer
			data := strings.Replace(string(raw), `"round":2`, `"round":`+bad, 1)
			if err := patchCommand(t.Context(), []string{op, "--same-question", "--nearby", "--approved"}, strings.NewReader(data), &out); err != errPatchInput || out.Len() != 0 {
				t.Fatal("invalid context input accepted")
			}
		}
	}
	t.Run("preflight", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		bad := a
		bad.Files = []string{patchNeighbor}
		expectPatch(t, bad, patchResult{State: "changed"}, "recheck", "--same-question", "--nearby")
		bad = a
		bad.Round = 3
		rejectContext(t, "recheck", bad, errPatchRound)
		for _, id := range []string{"", resumeThread, "00000000-1111-2222-3333-444444444444"} {
			t.Setenv("CODEX_THREAD_ID", id)
			rejectContext(t, "recheck", a, errPatchUnavailable)
		}
		t.Setenv("CODEX_THREAD_ID", testChatID)
		t.Chdir(t.TempDir())
		rejectContext(t, "recheck", a, errPatchUnavailable)
	})
	// Even an unseen edit outside both windows changes the canonical version.
	stagePatchFix(t, strings.Replace(contextBody("NO_EXPORT staged"), "outside", "changed", 1))
	expectPatch(t, a, patchResult{State: "changed"}, "recheck", "--same-question", "--nearby")
	stagePatchFix(t, contextBody("NO_EXPORT staged"))
	contextOp(t, "recheck", a)
	rejectContext(t, "recheck", a, errPatchRound)
	a.Round++
	rejectContext(t, "recheck", a, errPatchContext)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	bad := b
	bad.Files = []string{patchNeighbor}
	expectPatch(t, bad, patchResult{State: "changed"}, "read", "--same-question", "--nearby")
	b.Round++
	rejectContext(t, "read", b, errPatchRound)
}

func TestPatchContextPriorVerdict(t *testing.T) {
	for _, kind := range []string{"pass", "block", "unanswered", "nearby", "unbound author", "unbound reviewer"} {
		t.Run(kind, func(t *testing.T) {
			ask := patchFixture(t)
			owner, reviewer := testChatID, resumeThread
			if kind == "unbound author" {
				owner = ""
			}
			if kind == "unbound reviewer" {
				reviewer = ""
			}
			t.Setenv("CODEX_THREAD_ID", owner)
			args := []string{"ask"}
			if kind == "nearby" {
				args = append(args, "--nearby")
			}
			original, err := invokePatch(t.Context(), ask, args...)
			must(t, err)
			a := patchInput{Files: ask.Files, ResultCode: original.ResultCode, Round: 2}
			b := patchInput{Files: ask.Files, ReviewCode: original.ReviewCode}
			t.Setenv("CODEX_THREAD_ID", reviewer)
			args[0] = "read"
			read, err := invokePatch(t.Context(), b, args...)
			must(t, err)
			if kind != "unanswered" {
				verdict := "unverified"
				if kind == "block" || kind == "pass" {
					verdict = kind
				}
				expectPatch(t, patchInput{Files: b.Files, AnswerCode: read.AnswerCode, Verdict: verdict, Text: patchGap}, patchResult{State: "answered"}, "reply")
			}
			t.Setenv("CODEX_THREAD_ID", owner)
			t.Setenv("PATH", t.TempDir())
			want := errPatchContext
			if kind == "unanswered" || owner == "" || reviewer == "" {
				want = errPatchRecheck
			}
			rejectContext(t, "recheck", a, want)
		})
	}
}

func TestPatchContextSupersede(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := contextFixture(t)
		request := contextOp(t, "recheck", a)
		fix := a
		fix.Text = patchFixQuestion
		refusePatch(t, fix, "recheck", errPatchRound)
		fix.Round = 4
		refusePatch(t, fix, "recheck", errPatchRound)
		fix.Round = 3
		refusePatch(t, fix, "recheck", errPatchUnchanged)
		// Neither a timeout nor a mismatch can silently cancel the request.
		expectPatch(t, a, patchResult{State: "waiting", Round: 2, Nearby: true, SameQuestion: true, PendingContext: request.PendingContext}, "result", "--wait", "1")
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		stagePatchFix(t, contextBody("fix"))
		expectPatch(t, b, patchResult{State: "changed"}, "read", "--same-question", "--nearby")
		t.Setenv("CODEX_THREAD_ID", testChatID)
		waiting := asyncPatch(t.Context(), a, "result", "--wait", "300")
		synctest.Wait()
		expectPatch(t, fix, patchResult{State: "waiting", Round: 3, ExpiresAt: request.ExpiresAt}, "recheck")
		if got := <-waiting; got.err != errPatchRound || got.result.State != "" {
			t.Fatal("wait crossed a cancelled round")
		}
		refusePatch(t, a, "result", errPatchRound)
		// Even restoring the exact bytes cannot revive an old approval.
		stagePatchFix(t, contextBody("NO_EXPORT staged"))
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		rejectContext(t, "read", b, errPatchRound)
		refusePatchNext(t, b, errPatchRound)
		stagePatchFix(t, contextBody("fix"))
		next := b
		next.Round = 3
		reply := readPatchFix(t, next)
		reply.Text, reply.Verdict = patchGap, "unverified"
		expectPatch(t, reply, patchResult{State: "answered", Round: 3}, "reply")
		t.Setenv("CODEX_THREAD_ID", testChatID)
		a.Round = 4
		contextOp(t, "recheck", a)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		rejectContext(t, "read", b, errPatchRound)
		b.Round = 4
		if got := contextOp(t, "read", b); got.Round != 4 || got.Text != patchFixQuestion {
			t.Fatal("wrong follow-up question")
		}
	})
}

func TestPatchContextExpiryAndForget(t *testing.T) {
	for _, state := range []string{"pending", "approved", "expired"} {
		t.Run(state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := contextFixture(t)
				time.Sleep(23 * time.Hour)
				request := contextOp(t, "recheck", a)
				if request.ExpiresAt != time.Now().Add(time.Hour).UnixMilli() {
					t.Fatal("request extended review")
				}
				path, _ := patchLocation(t, b)
				t.Setenv("CODEX_THREAD_ID", resumeThread)
				if state == "approved" {
					contextOp(t, "read", b)
				}
				forget := patchInput{ResultCode: a.ResultCode}
				refusePatch(t, forget, "forget", errPatchUnavailable)
				if state == "expired" {
					time.Sleep(time.Hour)
					rejectContext(t, "read", b, errPatchUnavailable)
					t.Setenv("CODEX_THREAD_ID", testChatID)
					refusePatch(t, a, "result", errPatchUnavailable)
				}
				t.Setenv("CODEX_THREAD_ID", testChatID)
				t.Setenv("PATH", t.TempDir())
				expectPatch(t, forget, patchResult{State: "forgotten"}, "forget")
				t.Setenv("CODEX_THREAD_ID", resumeThread)
				rejectContext(t, "read", b, errPatchUnavailable)
				files, err := os.ReadDir(filepath.Dir(path))
				must(t, err)
				if len(files) != 1 || files[0].Name() != ".lock" {
					t.Fatal("context survived erasure")
				}
			})
		})
	}
}

func TestPatchContextHandoff(t *testing.T) {
	a, b := contextFixture(t)
	data, err := json.Marshal(map[string]any{"goal": "Prevent a double write", "context": "Check the early return", "next": "Retry twice", "result_code": a.ResultCode, "files": a.Files})
	must(t, err)
	old := string(data)
	current := strings.Replace(old, "{", `{"round":2,`, 1)
	reject := func(payload string) {
		t.Helper()
		if _, err := runHandoff(t, payload, "save", "--here", "--patch", "--approved"); err != errHandoffPatch {
			t.Fatal("handoff accepted an unanswered or wrong round")
		}
	}
	contextOp(t, "recheck", a)
	reject(current)
	first := saveForNextChat(t, old)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	m := contextOp(t, "read", b)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	reject(old)
	reject(current)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	b.AnswerCode, b.Text, b.Verdict = m.AnswerCode, patchGap, "unverified"
	expectPatch(t, b, patchResult{State: "answered", Round: 2}, "reply")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	a.Round++
	rejectContext(t, "recheck", a, errPatchContext)
	second := saveForNextChat(t, current)
	expectPatch(t, patchInput{ResultCode: a.ResultCode}, patchResult{State: "forgotten"}, "forget")
	for _, code := range []string{first, second} {
		result, err := runHandoff(t, noteFilesInput(false, patchDoc), "check", code, "--patch", "--approved")
		must(t, err)
		if result.State != "same_staged_changes" {
			t.Fatal("changed an independent snapshot")
		}
	}
}

func TestPatchContextRecordAndRoundBounds(t *testing.T) {
	a, b := contextFixture(t)
	contextOp(t, "recheck", a)
	path, key := patchLocation(t, b)
	var r patchRecord
	must(t, exchangeRecord(path, handoffLimit, &r))
	for _, edit := range []func(*patchRecord){
		func(v *patchRecord) { v.Question.ContextRound = 1 },
		func(v *patchRecord) { v.Question.ContextRound = 3 },
		func(v *patchRecord) { v.Question.Round = 2; v.Verdict, v.Text = "", "" },
		func(v *patchRecord) { v.Question.Nearby = true },
		func(v *patchRecord) { v.Question.ContextSkipped = true },
		func(v *patchRecord) { v.Question.Owner = patchUnbound },
		func(v *patchRecord) { v.Reviewer = patchUnbound },
		func(v *patchRecord) { v.Verdict = "pass" },
		func(v *patchRecord) {
			v.Question.Round, v.Question.ContextRound = math.MaxUint32-1, math.MaxUint32
			v.RoundRead = true
		},
	} {
		invalid := r
		edit(&invalid)
		invalid.Digest = invalid.digest(key)
		if invalid.valid(key, time.Now().UnixMilli()) {
			t.Fatal("invalid context accepted")
		}
	}
	r.Question.Round, r.Question.ContextRound, r.RoundRead = math.MaxUint32-1, 0, true
	r.Digest = r.digest(key)
	must(t, writeJSON(path, r))
	a.Round = math.MaxUint32
	rejectContext(t, "recheck", a, errPatchContext)
	r.Question.Round = math.MaxUint32
	r.Digest = r.digest(key)
	must(t, writeJSON(path, r))
	a.Round = 2
	rejectContext(t, "recheck", a, errPatchRound)
}

func TestPatchContextConcurrentRequestsAndWithdrawal(t *testing.T) {
	a, b := contextFixture(t)
	left := asyncPatch(t.Context(), a, "recheck", "--same-question", "--nearby")
	right := asyncPatch(t.Context(), a, "recheck", "--same-question", "--nearby")
	first, second := <-left, <-right
	if first.err != nil {
		first, second = second, first
	}
	must(t, first.err)
	if first.result.PendingContext == nil || !errors.Is(second.err, errPatchRound) && !errors.Is(second.err, errPatchSnapshot) {
		t.Fatal("duplicate reservation")
	}
	// A read started before withdrawal must validate the reservation again
	// even if the index was put back between snapshots.
	path, key := patchLocation(t, b)
	_, workspace, err := handoffFolder()
	must(t, err)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	s := patchScope{actor: patchActor(), dir: filepath.Dir(path), workspace: workspace, answer: key, round: 2, nearby: true, sameQuestion: true}
	pending, err := s.selectRecord(t.Context(), "read", patchSelection(b.Files), 0)
	must(t, err)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	stagePatchFix(t, contextBody("fixed"))
	a.Text, a.Round = patchFixQuestion, 3
	_, err = invokePatch(t.Context(), a, "recheck")
	must(t, err)
	stagePatchFix(t, contextBody("NO_EXPORT staged"))
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	if result, err := s.afterSelection(t.Context(), "read", b, pending); err != errPatchRound || result.State != "" || len(result.Changes) != 0 {
		t.Fatal("stale approval read a cancelled request")
	}
}

// A request for more context doesn't replace the previous answer. A retry
// of the exact same answer in B must still work if its receipt was lost.
func TestPatchContextCurrentReply(t *testing.T) {
	a, b := contextFixture(t)
	stagePatchFix(t, contextBody("first fix"))
	a.Text = patchFixQuestion
	_, err := invokePatch(t.Context(), a, "recheck")
	must(t, err)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	response := readPatchFix(t, b)
	response.Text, response.Verdict = patchGap, "unverified"
	want := patchResult{State: "answered", Round: 2}
	expectPatch(t, response, want, "reply")

	t.Setenv("CODEX_THREAD_ID", testChatID)
	a.Round, a.Text = 3, ""
	contextOp(t, "recheck", a)
	a.Round = 2
	expectPatch(t, a, patchResult{State: "answered", Round: 2, Verdict: "unverified", Text: patchGap}, "result")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	expectPatch(t, response, want, "reply")
	// Once B accepts the new round, the old receipt is no longer current.
	b.Round = 3
	contextOp(t, "read", b)
	if _, err := invokePatch(t.Context(), response, "reply"); !errors.Is(err, errPatchRound) {
		t.Fatalf("old reply after consent: %v", err)
	}
}

// A 3-line diff fits, the 40-line view does not. A different staged version
// must report "changed" before attempting to build that oversized view.
func TestPatchContextVerifyBeforeExpanding(t *testing.T) {
	newStagedRepo(t)
	prefix := strings.Repeat(strings.Repeat("x", 4000)+"\n", 48)
	stagedWrite(t, patchDoc, prefix+"original\n")
	stagedCommit(t)
	stagePatchFix(t, prefix+"first")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	b, a := askPatch(t, patchInput{Files: []string{patchDoc}, Text: patchQuestionText})
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	first, err := invokePatch(t.Context(), b, "read")
	must(t, err)
	expectPatch(t, patchInput{Files: b.Files, AnswerCode: first.AnswerCode, Verdict: "unverified", Text: patchGap}, patchResult{State: "answered"}, "reply")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	a.Round, b.Round = 2, 2
	contextOp(t, "recheck", a)
	stagePatchFix(t, prefix+"another")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	if out := contextOp(t, "read", b); out.State != "changed" || len(out.Changes) > 0 || out.AnswerCode != "" {
		t.Fatal("a different version must not reach the reviewer")
	}
	stagePatchFix(t, prefix+"first")
	if _, err := invokePatch(t.Context(), b, "read", "--same-question", "--nearby"); err == nil || !strings.Contains(err.Error(), "128 KiB") {
		t.Fatalf("missing explanation for a context over the limit: %v", err)
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	a.Round = 0
	expectPatch(t, a, patchResult{State: "answered", Verdict: "unverified", Text: patchGap}, "result")
}

// Two operations by A can both land between consecutive polls in B.
// Skipping a reserved read never makes it a completed review.
func TestPatchContextNextAfterSkip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := contextFixture(t)
		completed := b
		completed.Round = 0
		for _, fixRound := range []uint32{3, 5} {
			t.Setenv("CODEX_THREAD_ID", resumeThread)
			waiting := asyncPatchNext(t.Context(), completed, "300")
			synctest.Wait()
			t.Setenv("CODEX_THREAD_ID", testChatID)
			request := contextOp(t, "recheck", a)
			fix := a
			fix.Round, fix.Text = fixRound, patchFixQuestion
			stagePatchFix(t, contextBody(strings.Repeat("fix", int(fixRound))))
			expectPatch(t, fix, patchResult{State: "waiting", Round: fixRound, ExpiresAt: request.ExpiresAt}, "recheck")

			t.Setenv("CODEX_THREAD_ID", resumeThread)
			expectPatchReady(t, <-waiting, int(fixRound), false, request.ExpiresAt)
			expectPatchReady(t, <-asyncPatchNext(t.Context(), completed, "1"), int(fixRound), false, request.ExpiresAt)
			refusePatchNext(t, b, errPatchRound)
			rejectContext(t, "read", b, errPatchRound)
			if fixRound > 3 {
				old := completed
				old.Round = 0
				refusePatchNext(t, old, errPatchRound)
			}
			completed.Round = fixRound
			reply := readPatchFix(t, completed)
			reply.Text, reply.Verdict = patchGap, "unverified"
			expectPatch(t, reply, patchResult{State: "answered", Round: fixRound}, "reply")
			a.Round, b.Round = fixRound+1, fixRound+1
		}
	})
}
