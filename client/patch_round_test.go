//go:build !devicecheck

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
	"testing/synctest"
	"time"
)

const patchFixQuestion = "Can a retry still create a second order?"

// Complete a first review, leaving A with a request for the second round.
func patchRoundFixture(t *testing.T) (request, read, result patchInput) {
	t.Helper()
	ask := patchFixture(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result = askPatch(t, ask)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	expectPatch(t, readPatch(t, read), patchResult{State: "answered"}, "reply")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read.Round, result.Round = 2, 2
	request = result
	request.Text = patchFixQuestion
	return
}

func stagePatchFix(t *testing.T, body string) {
	t.Helper()
	stagedWrite(t, patchDoc, body+"\n")
	stagedGit(t, "add", "--", patchDoc)
}

func readPatchFix(t *testing.T, read patchInput) patchInput {
	t.Helper()
	match, err := invokePatch(t.Context(), read, "read")
	must(t, err)
	if match.State != "match" || match.Round != read.Round || match.Text != patchFixQuestion ||
		!validPatchCode(match.AnswerCode, "PFA-") || match.AnswerCode == patchAnswerCode(read.ReviewCode) ||
		match.ResultCode != "" || match.ReviewCode != "" || match.ExpiresAt != 0 || match.Nearby ||
		match.Verdict != "" || len(match.Changes) != 1 || match.Changes[0].Path != patchDoc {
		t.Fatal("expected only a matched recheck and its new receipt")
	}
	read.AnswerCode, read.Verdict, read.Text = match.AnswerCode, "pass", "Line two now checks before writing."
	return read
}

func TestPatchRoundRollsForward(t *testing.T) {
	request, read, result := patchRoundFixture(t)
	path, key := patchLocation(t, read)
	var first patchRecord
	must(t, exchangeRecord(path, handoffLimit, &first))
	if first.Question.Round != 0 || first.RoundRead || !first.valid(key, time.Now().UnixMilli()) {
		t.Fatal("first record changed")
	}
	oldRead, oldResult := read, result
	oldRead.Round, oldResult.Round = 0, 0
	oldReply := patchInput{Files: read.Files, AnswerCode: key, Verdict: "block", Text: patchAnswerText}
	refusePatch(t, request, "recheck", errPatchUnchanged)
	expectPatch(t, oldResult, patchResult{State: "answered", Verdict: "block", Text: patchAnswerText}, "result")

	// The third version deliberately restores the original reviewed bytes.
	// Neither its answer nor the second round's receipt can apply again.
	previous := oldReply
	for i, body := range []string{"NO_EXPORT fixed", "NO_EXPORT staged"} {
		n := uint32(i + 2)
		request.Round, read.Round, result.Round = n, n, n
		stagePatchFix(t, body)
		expectPatch(t, request, patchResult{State: "waiting", Round: n, ExpiresAt: first.Question.Expires}, "recheck")
		refusePatch(t, request, "recheck", errPatchRound)
		refusePatch(t, oldResult, "result", errPatchRound)
		refusePatch(t, oldResult, "compare", errPatchRound)
		inviteLine(t, oldResult, "en", false, errPatchUnavailable)
		expectPatch(t, result, patchResult{State: "waiting", Round: n}, "result")
		expectPatch(t, result, patchResult{State: "waiting", Round: n}, "compare")

		var pending patchRecord
		must(t, exchangeRecord(path, handoffLimit, &pending))
		if pending.RoundRead || pending.Verdict != "" || pending.Text != "" || pending.Question.Text != request.Text ||
			pending.Reviewer != first.Reviewer || pending.Question.Owner != first.Question.Owner ||
			pending.Question.Selection != first.Question.Selection || pending.Question.Created != first.Question.Created {
			t.Fatal("recheck retained an old finding or changed its scope")
		}
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		refusePatch(t, oldRead, "read", errPatchRound)
		refusePatch(t, oldReply, "reply", errPatchRound)
		replay := previous
		replay.ReviewCode, replay.Round = read.ReviewCode, n
		refusePatch(t, replay, "reply", errPatchReceipt)
		reply := readPatchFix(t, read)
		if reply.AnswerCode == previous.AnswerCode || readPatchFix(t, read).AnswerCode != reply.AnswerCode {
			t.Fatal("a receipt must be stable within one round only")
		}
		refusePatch(t, replay, "reply", errPatchReceipt)
		stagePatchFix(t, "another change")
		expectPatch(t, reply, patchResult{State: "changed"}, "reply")
		stagePatchFix(t, body)
		for range 2 {
			expectPatch(t, reply, patchResult{State: "answered", Round: n}, "reply")
		}
		refusePatch(t, read, "read", errPatchDone)
		other := reply
		other.Verdict = "block"
		refusePatch(t, other, "reply", errPatchDone)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		expectPatch(t, result, patchResult{State: "answered", Round: n, Verdict: reply.Verdict, Text: reply.Text}, "result", "--wait", "1")
		expectPatch(t, result, patchResult{State: "same_files", Round: n, Files: []patchFileState{{patchDoc, "same_bytes"}}}, "compare")
		stagedWrite(t, patchDoc, "unstaged\n")
		expectPatch(t, result, patchResult{State: "different_files", Round: n, Files: []patchFileState{{patchDoc, "different_bytes"}}}, "compare")
		stagePatchFix(t, "changed again")
		expectPatch(t, result, patchResult{State: "changed"}, "result")
		expectPatch(t, result, patchResult{State: "changed"}, "compare")
		data, err := os.ReadFile(path)
		must(t, err)
		for _, private := range []string{key, previous.AnswerCode, reply.AnswerCode, read.ReviewCode, result.ResultCode,
			testChatID, resumeThread, "NO_EXPORT", "@@ -", patchQuestionText, patchAnswerText} {
			if bytes.Contains(data, []byte(private)) {
				t.Fatal("private data or original finding survived in the new record")
			}
		}
		previous = reply
	}
	expectPatch(t, patchInput{ResultCode: result.ResultCode}, patchResult{State: "forgotten"}, "forget")
	files, err := os.ReadDir(filepath.Dir(path))
	must(t, err)
	if len(files) != 1 || files[0].Name() != ".lock" {
		t.Fatal("a round survived erasure")
	}
}

func TestPatchRoundConsentAndScope(t *testing.T) {
	request, read, result := patchRoundFixture(t)
	path, _ := patchLocation(t, read)
	original, err := os.ReadFile(path)
	must(t, err)
	stagePatchFix(t, "fixed")
	for _, flags := range []string{"recheck", "recheck --nearby", "recheck --wait 1 --approved", "recheck --approved --nearby", "recheck --round 2 --approved"} {
		var out bytes.Buffer
		if patchCommand(t.Context(), strings.Fields(flags), stagedTrapReader{}, &out) != errPatchInput || out.Len() != 0 {
			t.Fatal("invalid flags reached input or output")
		}
	}
	payload, err := json.Marshal(request)
	must(t, err)
	for _, bad := range []string{"null", "0", "1", "-1", "2.0", "2e0", "4294967296", `"2"`, `2,"round":2`, `2,"nearby":true`} {
		var out bytes.Buffer
		raw := strings.Replace(string(payload), `"round":2`, `"round":`+bad, 1)
		if patchCommand(t.Context(), []string{"recheck", "--approved"}, strings.NewReader(raw), &out) != errPatchInput || out.Len() != 0 {
			t.Fatal("accepted invalid round or scope in JSON")
		}
	}
	t.Run("before Git", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		wrong := request
		wrong.Round = 0
		refusePatch(t, wrong, "recheck", errPatchInput)
		wrong.Round = 3
		refusePatch(t, wrong, "recheck", errPatchRound)
		wrong = request
		wrong.Text = patchDoc
		refusePatch(t, wrong, "recheck", errPatchText)
		wrong = request
		wrong.Files = []string{patchNeighbor}
		expectPatch(t, wrong, patchResult{State: "changed"}, "recheck")
		if _, err := invokePatch(t.Context(), request, "recheck", "--nearby"); err != errPatchNearby {
			t.Fatal("widened a narrow review")
		}
		inviteLine(t, result, "en", false, errPatchInput)
		refusePatch(t, patchInput{ResultCode: result.ResultCode, Round: 2}, "forget", errPatchInput)
		refusePatch(t, patchInput{Files: request.Files, Text: request.Text, Round: 2}, "ask", errPatchInput)
		for _, actor := range []string{"", resumeThread} {
			t.Setenv("CODEX_THREAD_ID", actor)
			refusePatch(t, request, "recheck", errPatchUnavailable)
		}
	})
	saved, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(original, saved) {
		t.Fatal("a rejected recheck altered the original")
	}
	_, err = invokePatch(t.Context(), request, "recheck")
	must(t, err)
	request.Round = 3
	refusePatch(t, request, "recheck", errPatchRecheck)
	refusePatch(t, read, "read", errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
	refusePatch(t, read, "read", errPatchUnavailable)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	wrong := read
	wrong.Files = []string{patchNeighbor}
	expectPatch(t, wrong, patchResult{State: "changed"}, "read")
	if _, err := invokePatch(t.Context(), read, "read", "--nearby"); err != errPatchNearby {
		t.Fatal("reviewer widened a narrow review")
	}
	var pending patchRecord
	must(t, exchangeRecord(path, handoffLimit, &pending))
	if pending.RoundRead {
		t.Fatal("failed read claimed the new round")
	}
	reply := readPatchFix(t, read)
	wrong = reply
	wrong.ReviewCode = ""
	refusePatch(t, wrong, "reply", errPatchInput)
	wrong = reply
	wrong.ReviewCode = "PFP-" + randomID()
	refusePatch(t, wrong, "reply", errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	refusePatch(t, reply, "reply", errPatchUnavailable)
}

func TestPatchRoundNeedsBothChats(t *testing.T) {
	for _, missing := range []string{"author", "reviewer"} {
		t.Run(missing, func(t *testing.T) {
			ask := patchFixture(t)
			a, b := testChatID, resumeThread
			if missing == "author" {
				a = ""
			} else {
				b = ""
			}
			t.Setenv("CODEX_THREAD_ID", a)
			read, result := askPatch(t, ask)
			t.Setenv("CODEX_THREAD_ID", b)
			expectPatch(t, readPatch(t, read), patchResult{State: "answered"}, "reply")
			refusePatch(t, read, "status", errPatchUnavailable)
			refusePatchNext(t, read, errPatchUnavailable)
			t.Setenv("CODEX_THREAD_ID", a)
			refusePatch(t, result, "status", errPatchUnavailable)
			result.Round, result.Text = 2, patchFixQuestion
			t.Setenv("PATH", t.TempDir())
			refusePatch(t, result, "recheck", errPatchRecheck)
		})
	}
}

func TestPatchRoundNearby(t *testing.T) {
	ask := patchFixture(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	q := checkNearbyResponse(t, ask, true, "ask", "--nearby")
	read := patchInput{Files: ask.Files, ReviewCode: q.ReviewCode}
	request := patchInput{Files: ask.Files, ResultCode: q.ResultCode, Round: 2, Text: patchFixQuestion}
	refusePatch(t, request, "recheck", errPatchRecheck)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	r := checkNearbyResponse(t, read, true, "read", "--nearby")
	reply := patchInput{Files: ask.Files, AnswerCode: r.AnswerCode, Verdict: "unverified", Text: patchGap}
	expectPatch(t, reply, patchResult{State: "answered"}, "reply")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	stagePatchFix(t, "updated")
	refusePatch(t, request, "recheck", errPatchNearby)
	expectPatch(t, request, patchResult{State: "waiting", Round: 2, Nearby: true, ExpiresAt: q.ExpiresAt}, "recheck", "--nearby")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	expectPatchKnown(t, read, 2, false, true, q.ExpiresAt)
	expectPatchReady(t, <-asyncPatchNext(t.Context(), read, "1"), 2, true, q.ExpiresAt)
	read.Round = 2
	refusePatch(t, read, "read", errPatchNearby)
	match := checkNearbyResponse(t, read, true, "read", "--nearby")
	if match.Round != 2 || match.Text != request.Text || !strings.Contains(match.Changes[0].Patch, "+updated") {
		t.Fatal("wrong recheck view")
	}
	reply.ReviewCode, reply.AnswerCode, reply.Round = read.ReviewCode, match.AnswerCode, 2
	expectPatch(t, reply, patchResult{State: "answered", Round: 2}, "reply")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	request.Text = ""
	expectPatch(t, request, patchResult{State: "answered", Round: 2, Verdict: reply.Verdict, Text: reply.Text, Nearby: true}, "result")
}

func TestPatchRoundConcurrentRechecks(t *testing.T) {
	request, read, _ := patchRoundFixture(t)
	stagePatchFix(t, "fix")
	other := request
	other.Text = "Can a repeated attempt skip the write?"
	a := asyncPatch(t.Context(), request, "recheck")
	b := asyncPatch(t.Context(), other, "recheck")
	winner, loser := <-a, <-b
	want := request.Text
	if winner.err != nil {
		winner, loser, want = loser, winner, other.Text
	}
	must(t, winner.err)
	if winner.result.State != "waiting" || winner.result.Round != 2 ||
		loser.err != errPatchRound && loser.err != errPatchSnapshot {
		t.Fatal("expected a single new question")
	}
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	r, err := invokePatch(t.Context(), read, "read")
	must(t, err)
	if r.Text != want || r.Round != 2 {
		t.Fatal("winner was overwritten")
	}
}

func TestPatchRoundContentionDoesNotSubstituteAFix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		request, read, _ := patchRoundFixture(t)
		stagePatchFix(t, "approved")
		path, key := patchLocation(t, read)
		_, workspace, err := handoffFolder()
		must(t, err)
		s := patchScope{actor: patchActor(), dir: filepath.Dir(path), workspace: workspace, answer: key, round: 2}
		before, err := s.selectRecord(t.Context(), "recheck", patchSelection(request.Files), 0)
		must(t, err)
		unlock, err := patchLock(t.Context(), s.dir)
		must(t, err)
		done := make(chan error, 1)
		go func() {
			_, err := s.afterSelection(t.Context(), "recheck", request, before)
			done <- err
		}()
		synctest.Wait()
		stagePatchFix(t, "different")
		unlock()
		if err := <-done; !errors.Is(err, errPatchSnapshot) {
			t.Fatal("retried a recheck against a different fix")
		}
		after, err := s.load(t.Context(), "recheck")
		must(t, err)
		if after != before {
			t.Fatal("contention replaced the original question")
		}
	})
}

func TestPatchRoundWaitAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		request, read, result := patchRoundFixture(t)
		time.Sleep(23 * time.Hour)
		stagePatchFix(t, "fix")
		second, err := invokePatch(t.Context(), request, "recheck")
		must(t, err)
		if second.ExpiresAt != time.Now().Add(time.Hour).UnixMilli() {
			t.Fatal("recheck extended access")
		}
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		reply := readPatchFix(t, read)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		waiting := asyncPatch(t.Context(), result, "result", "--wait", "300")
		synctest.Wait()
		// Answer and advance again before the waiting author polls.
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		expectPatch(t, reply, patchResult{State: "answered", Round: 2}, "reply")
		t.Setenv("CODEX_THREAD_ID", testChatID)
		stagePatchFix(t, "newer")
		request.Round = 3
		expectPatch(t, request, patchResult{State: "waiting", Round: 3, ExpiresAt: second.ExpiresAt}, "recheck")
		if got := <-waiting; got.err != errPatchRound || got.result.State != "" {
			t.Fatal("wait crossed a round boundary")
		}
		time.Sleep(time.Hour)
		result.Round = 3
		refusePatch(t, result, "result", errPatchUnavailable)
		t.Setenv("PATH", t.TempDir())
		expectPatch(t, patchInput{ResultCode: result.ResultCode}, patchResult{State: "forgotten"}, "forget")
	})
}

func TestPatchRoundHandoff(t *testing.T) {
	result, old := verifiedDayRequest(t)
	first := saveForNextChat(t, old)
	later := strings.Replace(old, "{", `{"round":2,`, 1)
	reject := func(text string, want error) {
		t.Helper()
		if _, err := runHandoff(t, text, "save", "--here", "--patch", "--approved"); err != want {
			t.Fatalf("unconfirmed or mismatched round: got %v, want %v", err, want)
		}
	}
	reject(later, errHandoffPatch)
	stagePatchFix(t, "fixed")
	request := result
	request.Round, request.Text = 2, patchFixQuestion
	_, err := invokePatch(t.Context(), request, "recheck")
	must(t, err)
	reject(later, errHandoffPatch)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
	reply := readPatchFix(t, patchInput{Round: 2, Files: result.Files, ReviewCode: patchReviewCode(result.ResultCode)})
	expectPatch(t, reply, patchResult{State: "answered", Round: 2}, "reply")
	reject(later, errHandoffPatch)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	reject(old, errHandoffPatch)
	for n, want := range map[string]error{
		"0": errHandoffPatch, "1": errHandoffPatch, "3": errHandoffPatch,
		"null": errHandoffInput, `2,"round":2`: errHandoffInput,
	} {
		reject(strings.Replace(later, `"round":2`, `"round":`+n, 1), want)
	}
	second := saveForNextChat(t, later)
	expectPatch(t, patchInput{ResultCode: result.ResultCode}, patchResult{State: "forgotten"}, "forget")
	for code, want := range map[string]string{first: "changed", second: "same_staged_changes"} {
		r, err := runHandoff(t, noteFilesInput(false, patchDoc), "check", code, "--patch", "--approved")
		must(t, err)
		if r.State != want {
			t.Fatal("recheck or forget altered an independent snapshot")
		}
	}
}

func TestPatchRoundRecordCompatibility(t *testing.T) {
	// Compute the expected digest over the literal original wire format.
	id := strings.Repeat("a", 64)
	key := "PFA-" + randomID()
	legacy := `{"question":{"workspace":"` + id + `","selection":"` + id + `","version":"` + id + `","owner":"unbound","text":"Check again","created":1,"expires":86400001,"nearby":true},"reviewer":"unbound","verdict":"pass","text":"Ready"}`
	var r patchRecord
	must(t, json.Unmarshal([]byte(legacy), &r))
	r.Digest = hash([]byte("PeerFinch patch record v1\n" + key + "\n" + legacy))
	if !r.valid(key, 1) {
		t.Fatal("cannot read an original review")
	}
	for _, change := range []func(*patchRecord){
		func(r *patchRecord) { r.RoundRead = true },
		func(r *patchRecord) { r.Question.Round = 1 },
		func(r *patchRecord) { r.Question.Round = 2; r.RoundRead = true },
		func(r *patchRecord) { r.Question.Round = 2; r.Question.Owner = id; r.Reviewer = hash([]byte("other")) },
		func(r *patchRecord) {
			r.Question.Round = 2
			r.Question.Owner = id
			r.Reviewer = ""
			r.Verdict = ""
			r.Text = ""
		},
	} {
		edited := r
		change(&edited)
		edited.Digest = edited.digest(key)
		if edited.valid(key, 1) {
			t.Fatal("malformed round was accepted")
		}
	}
	request, read, _ := patchRoundFixture(t)
	stagePatchFix(t, "fixed")
	_, err := invokePatch(t.Context(), request, "recheck")
	must(t, err)
	path, _ := patchLocation(t, read)
	var current patchRecord
	must(t, exchangeRecord(path, handoffLimit, &current))
	current.Question.Nearby = true
	must(t, writeJSON(path, current))
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	refusePatch(t, read, "read", errPatchUnavailable)
}

func expectPatchKnown(t *testing.T, in patchInput, n int, answered, nearby bool, expires int64) {
	t.Helper()
	data, err := json.Marshal(in)
	must(t, err)
	var out bytes.Buffer
	must(t, patchCommand(t.Context(), []string{"status", "--approved"}, bytes.NewReader(data), &out))
	want := fmt.Sprintf(`{"state":"known","round":%d,"has_answer":%t,"nearby":%t,"expires_at":%d}`, n, answered, nearby, expires)
	if out.String() != want+"\n" {
		t.Fatal("status returned extra information or the wrong metadata")
	}
}

func TestPatchStatusBoundChats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ask := patchFixture(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		q, err := invokePatch(t.Context(), ask, "ask")
		must(t, err)
		a := patchInput{Files: ask.Files, ResultCode: q.ResultCode}
		b := patchInput{Files: ask.Files, ReviewCode: q.ReviewCode}
		refusePatch(t, a, "status", errPatchUnavailable)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		refusePatch(t, b, "status", errPatchUnavailable)
		reply := readPatch(t, b)
		expectPatchKnown(t, b, 1, false, false, q.ExpiresAt)
		refusePatchNext(t, b, errPatchRound)
		refusePatch(t, a, "status", errPatchUnavailable)
		expectPatch(t, reply, patchResult{State: "answered"}, "reply")
		expectPatchKnown(t, b, 1, true, false, q.ExpiresAt)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		refusePatch(t, b, "status", errPatchUnavailable)
		stagePatchFix(t, "new fix")
		// A snapshot of metadata is never evidence that the staged bytes match.
		expectPatchKnown(t, a, 1, true, false, q.ExpiresAt)
		expectPatch(t, a, patchResult{State: "changed"}, "result")
		request := a
		request.Round, request.Text = 2, patchFixQuestion
		_, err = invokePatch(t.Context(), request, "recheck")
		must(t, err)
		expectPatchKnown(t, a, 2, false, false, q.ExpiresAt)
		wrong := a
		wrong.Files = []string{patchNeighbor}
		expectPatch(t, wrong, patchResult{State: "changed"}, "status")
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		expectPatchKnown(t, b, 2, false, false, q.ExpiresAt)
		// Status must not claim the fix or supply a new receipt.
		reply.ReviewCode, reply.Round = b.ReviewCode, 2
		refusePatch(t, reply, "reply", errPatchReceipt)
		read := b
		read.Round = 2
		answer := readPatchFix(t, read)
		expectPatch(t, answer, patchResult{State: "answered", Round: 2}, "reply")
		expectPatchKnown(t, b, 2, true, false, q.ExpiresAt)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		expectPatchKnown(t, a, 2, true, false, q.ExpiresAt)

		// A previously authorized session can change while waiting on a writer.
		dir, err := patchDir(false)
		must(t, err)
		unlock, err := patchLock(t.Context(), dir)
		must(t, err)
		waiting := asyncPatch(t.Context(), a, "status")
		synctest.Wait()
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		unlock()
		if got := <-waiting; got.err != errPatchUnavailable {
			t.Fatal("status survived a change of chat")
		}
		t.Setenv("CODEX_THREAD_ID", testChatID)
		time.Sleep(24 * time.Hour)
		refusePatch(t, a, "status", errPatchUnavailable)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		refusePatch(t, b, "status", errPatchUnavailable)
	})
}

func TestPatchStatusNoCreationOrGit(t *testing.T) {
	request, read, result := patchRoundFixture(t)
	read.Round, result.Round = 0, 0
	path, _ := patchLocation(t, read)
	before, err := os.ReadFile(path)
	must(t, err)
	var stored patchRecord
	must(t, json.Unmarshal(before, &stored))
	t.Setenv("PATH", t.TempDir())
	must(t, os.Remove(patchDoc))
	must(t, os.Mkdir(patchDoc, 0700))
	expectPatchKnown(t, result, 1, true, false, stored.Question.Expires)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	expectPatchKnown(t, read, 1, true, false, stored.Question.Expires)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
	for _, in := range []patchInput{read, result} {
		refusePatch(t, in, "status", errPatchUnavailable)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	after, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("status changed the review")
	}
	for _, flag := range []string{"status", "status --nearby --approved", "status --wait 1 --approved", "status code --approved"} {
		var out bytes.Buffer
		if patchCommand(t.Context(), strings.Fields(flag), stagedTrapReader{}, &out) != errPatchInput || out.Len() != 0 {
			t.Fatal("invalid status arguments reached stdin or stdout")
		}
	}
	for _, bad := range []patchInput{
		request, {Files: read.Files, ReviewCode: read.ReviewCode, Round: 2},
		{Files: read.Files, ReviewCode: read.ReviewCode, ResultCode: result.ResultCode},
		{Files: read.Files, AnswerCode: patchAnswerCode(read.ReviewCode)},
		{Files: read.Files, ResultCode: read.ReviewCode}, {ResultCode: result.ResultCode},
	} {
		refusePatch(t, bad, "status", errPatchInput)
	}
	lock := filepath.Join(filepath.Dir(path), ".lock")
	must(t, os.Remove(lock))
	refusePatch(t, result, "status", errPatchStore)
	if _, err := os.Lstat(lock); !os.IsNotExist(err) {
		t.Fatal("status recreated the lock")
	}
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	profile, err := defaultPath()
	must(t, err)
	refusePatch(t, result, "status", errPatchStore)
	if _, err := os.Lstat(filepath.Dir(profile)); !os.IsNotExist(err) {
		t.Fatal("status created a store")
	}
}

type patchNextCall struct {
	body string
	err  error
}

func asyncPatchNext(ctx context.Context, in patchInput, seconds string) <-chan patchNextCall {
	done := make(chan patchNextCall, 1)
	go func() {
		data, err := json.Marshal(in)
		var out bytes.Buffer
		if err == nil {
			err = patchCommand(ctx, []string{"next", "--wait", seconds, "--approved"}, bytes.NewReader(data), &out)
		}
		done <- patchNextCall{out.String(), err}
	}()
	return done
}

func refusePatchNext(t *testing.T, in patchInput, want error) {
	t.Helper()
	got := <-asyncPatchNext(t.Context(), in, "1")
	if got.err != want || got.body != "" {
		t.Fatalf("next returned output or a wrong error, got %v, want %v", got.err, want)
	}
}

func expectPatchReady(t *testing.T, got patchNextCall, round int, nearby bool, expiry int64) {
	t.Helper()
	must(t, got.err)
	want := fmt.Sprintf(`{"state":"ready","round":%d,"nearby":%t,"expires_at":%d}`, round, nearby, expiry)
	if got.body != want+"\n" {
		t.Fatal("next disclosed more than the requested round, scope and expiry")
	}
}

func TestPatchNextForeground(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		request, read, _ := patchRoundFixture(t)
		read.Round = 0
		path, _ := patchLocation(t, read)
		first, err := os.ReadFile(path)
		must(t, err)
		refusePatchNext(t, read, errPatchUnavailable)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		wrong := read
		wrong.Files = []string{patchNeighbor}
		expectPatch(t, wrong, patchResult{State: "changed"}, "next", "--wait", "300")
		gitPath := os.Getenv("PATH")
		t.Setenv("PATH", t.TempDir())
		start := time.Now()
		expectPatch(t, read, patchResult{State: "waiting"}, "next", "--wait", "1")
		after, err := os.ReadFile(path)
		must(t, err)
		if time.Since(start) != time.Second || !bytes.Equal(first, after) {
			t.Fatal("timeout changed the review or wait duration")
		}

		// A can replace the question while B waits. Also cover a fix that
		// arrives just before B starts, including a later completed round.
		for round := 2; round <= 3; round++ {
			var pending <-chan patchNextCall
			if round == 2 {
				pending = asyncPatchNext(t.Context(), read, "300")
				synctest.Wait()
			}
			t.Setenv("CODEX_THREAD_ID", testChatID)
			t.Setenv("PATH", gitPath)
			stagePatchFix(t, fmt.Sprintf("fix %d", round))
			request.Round = uint32(round)
			created, err := invokePatch(t.Context(), request, "recheck")
			must(t, err)
			before, err := os.ReadFile(path)
			must(t, err)
			t.Setenv("CODEX_THREAD_ID", resumeThread)
			t.Setenv("PATH", t.TempDir())
			start = time.Now()
			if pending != nil {
				expectPatchReady(t, <-pending, round, false, created.ExpiresAt)
				if time.Since(start) > time.Second {
					t.Fatal("missed a correction during the wait")
				}
			}
			start = time.Now()
			expectPatchReady(t, <-asyncPatchNext(t.Context(), read, "300"), round, false, created.ExpiresAt)
			if !time.Now().Equal(start) {
				t.Fatal("missed a correction already waiting")
			}
			after, err := os.ReadFile(path)
			must(t, err)
			if !bytes.Equal(before, after) {
				t.Fatal("next claimed or changed the correction")
			}
			if round == 3 {
				skipped := read
				skipped.Round = 0
				refusePatchNext(t, skipped, errPatchRound)
			}
			old := read
			read.Round = uint32(round)
			refusePatchNext(t, read, errPatchRound)
			t.Setenv("PATH", gitPath)
			reply := readPatchFix(t, read)
			expectPatch(t, reply, patchResult{State: "answered", Round: read.Round}, "reply")
			refusePatchNext(t, old, errPatchRound)
		}
	})
}

func TestPatchNextRevocation(t *testing.T) {
	for _, reason := range []string{"cancel", "deadline", "busy", "late writer", "missing lock", "expired", "forgotten", "chat", "folder", "store", "scope"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, read, result := patchRoundFixture(t)
				read.Round = 0
				path, key := patchLocation(t, read)
				t.Setenv("CODEX_THREAD_ID", resumeThread)
				t.Setenv("PATH", t.TempDir())
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				want := errPatchUnavailable
				seconds := "300"
				switch reason {
				case "deadline":
					var stop context.CancelFunc
					ctx, stop = context.WithTimeout(ctx, 50*time.Millisecond)
					defer stop()
					want = context.DeadlineExceeded
				case "busy":
					unlock, err := patchLock(ctx, filepath.Dir(path))
					must(t, err)
					defer unlock()
					want = context.DeadlineExceeded
					seconds = "1"
				case "expired":
					time.Sleep(24*time.Hour - time.Second)
					seconds = "1"
				case "forgotten", "late writer", "missing lock":
					seconds = "1"
				}
				start := time.Now()
				limit := time.Second
				waiting := asyncPatchNext(ctx, read, seconds)
				synctest.Wait()
				switch reason {
				case "cancel":
					cancel()
					want = context.Canceled
				case "forgotten":
					time.Sleep(950 * time.Millisecond)
					t.Setenv("CODEX_THREAD_ID", testChatID)
					expectPatch(t, patchInput{ResultCode: result.ResultCode}, patchResult{State: "forgotten"}, "forget")
					t.Setenv("CODEX_THREAD_ID", resumeThread)
				case "late writer":
					time.Sleep(950 * time.Millisecond)
					unlock, err := patchLock(ctx, filepath.Dir(path))
					must(t, err)
					defer unlock()
					limit += 20 * time.Millisecond
					want = context.DeadlineExceeded
				case "missing lock":
					time.Sleep(950 * time.Millisecond)
					must(t, os.Remove(filepath.Join(filepath.Dir(path), ".lock")))
					want = errPatchStore
				case "chat":
					t.Setenv("CODEX_THREAD_ID", testChatID)
				case "folder":
					t.Chdir(t.TempDir())
				case "store":
					useHome(t)
					t.Setenv("CODEX_THREAD_ID", resumeThread)
					want = errPatchStore
				case "scope":
					var edited patchRecord
					must(t, exchangeRecord(path, handoffLimit, &edited))
					edited.Question.Round = 2
					edited.Question.Version = hash([]byte("new version"))
					edited.Question.Nearby = true
					edited.Verdict, edited.Text = "", ""
					edited.Digest = edited.digest(key)
					must(t, writeJSON(path, edited))
				}
				got := <-waiting
				if got.err != want || got.body != "" || time.Since(start) > limit {
					t.Fatalf("next survived revocation or timeout, got %v, want %v", got.err, want)
				}
			})
		})
	}
}

func TestPatchNextApproval(t *testing.T) {
	_, read, result := patchRoundFixture(t)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	for _, flags := range []string{
		"next", "next --approved", "next --wait 1", "next --nearby --approved",
		"next --wait 1 --nearby --approved", "next --wait 0 --approved", "next --wait 301 --approved",
		"next --wait 01 --approved", "next --wait +1 --approved", "next --wait 1s --approved",
	} {
		var out bytes.Buffer
		if patchCommand(t.Context(), strings.Fields(flags), stagedTrapReader{}, &out) != errPatchInput || out.Len() != 0 {
			t.Fatal("invalid arguments reached stdin or output")
		}
	}
	result.Round = 0
	for _, bad := range []patchInput{
		result, {ReviewCode: read.ReviewCode, Files: read.Files, Round: 1},
		{ReviewCode: read.ReviewCode, Files: read.Files, Text: "Read now"},
		{ReviewCode: read.ReviewCode, Files: read.Files, ResultCode: result.ResultCode},
		{AnswerCode: patchAnswerCode(read.ReviewCode), Files: read.Files},
	} {
		refusePatchNext(t, bad, errPatchInput)
	}
	read.Round = 0
	path, _ := patchLocation(t, read)
	must(t, os.Remove(filepath.Join(filepath.Dir(path), ".lock")))
	refusePatchNext(t, read, errPatchStore)
}
