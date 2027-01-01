//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The first read pins B. Return to A with the original question still open.
func patchOpened(t *testing.T) (a, b, reply patchInput, expiry int64) {
	t.Helper()
	ask := patchFixture(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	b, a = askPatch(t, ask)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	reply = readPatch(t, b)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	path, _ := patchLocation(t, b)
	var record patchRecord
	must(t, exchangeRecord(path, handoffLimit, &record))
	return a, b, reply, record.Question.Expires
}

func patchReplacement(a patchInput, round uint32) patchInput {
	a.Round, a.Text = round, patchFixQuestion
	return a
}

func refusePatchReplacement(t *testing.T, req patchInput, want error) {
	t.Helper()
	if got, err := invokePatch(t.Context(), req, "recheck", "--replace-pending"); err != want || got.State != "" {
		t.Fatalf("replacement returned %v, expected %v", err, want)
	}
}

func TestPatchReplacePendingConsent(t *testing.T) {
	for _, flags := range []string{
		"recheck --replace-pending", "read --replace-pending --approved", "ask --replace-pending --approved",
		"recheck --approved --replace-pending", "recheck --replace-pending --replace-pending --approved",
		"recheck --replace-pending --same-question --nearby --approved", "recheck --replace-pending --wait 1 --approved",
		"recheck --nearby --replace-pending --approved", "recheck --replace-pending --nearby --nearby --approved",
	} {
		var out bytes.Buffer
		if patchCommand(t.Context(), strings.Fields(flags), stagedTrapReader{}, &out) != errPatchInput || out.Len() != 0 {
			t.Fatal("invalid flags reached input or output")
		}
	}
	a, b, _, _ := patchOpened(t)
	path, _ := patchLocation(t, b)
	before, err := os.ReadFile(path)
	must(t, err)
	req := patchReplacement(a, 2)
	refusePatchReplacement(t, req, errPatchUnchanged)
	stagePatchFix(t, "second version")
	t.Setenv("PATH", t.TempDir())
	refusePatch(t, req, "recheck", errPatchRecheck)
	refusePatchReplacement(t, a, errPatchInput)
	refusePatchReplacement(t, patchReplacement(a, 3), errPatchRound)
	wrong := req
	wrong.Text = ""
	refusePatchReplacement(t, wrong, errPatchInput)
	wrong.Text = patchDoc
	refusePatchReplacement(t, wrong, errPatchText)
	wrong = req
	wrong.Files = []string{patchNeighbor}
	expectPatch(t, wrong, patchResult{State: "changed"}, "recheck", "--replace-pending")
	if _, err := invokePatch(t.Context(), req, "recheck", "--replace-pending", "--nearby"); err != errPatchNearby {
		t.Fatal("widened a narrow review")
	}
	for _, actor := range []string{"", resumeThread} {
		t.Setenv("CODEX_THREAD_ID", actor)
		refusePatchReplacement(t, req, errPatchUnavailable)
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	t.Chdir(t.TempDir())
	refusePatchReplacement(t, req, errPatchUnavailable)
	after, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("an invalid replacement changed the first question")
	}
}

func TestPatchReplacePendingNeedsPair(t *testing.T) {
	for _, missing := range []string{"unopened", "author", "reviewer"} {
		t.Run(missing, func(t *testing.T) {
			ask := patchFixture(t)
			owner, reviewer := testChatID, resumeThread
			if missing == "author" {
				owner = ""
			}
			if missing == "reviewer" {
				reviewer = ""
			}
			t.Setenv("CODEX_THREAD_ID", owner)
			b, a := askPatch(t, ask)
			if missing != "unopened" {
				t.Setenv("CODEX_THREAD_ID", reviewer)
				readPatch(t, b)
			}
			t.Setenv("CODEX_THREAD_ID", owner)
			stagePatchFix(t, "changed")
			t.Setenv("PATH", t.TempDir())
			refusePatch(t, a, "status", errPatchUnavailable)
			refusePatchReplacement(t, patchReplacement(a, 2), errPatchReviewer)
		})
	}
}

func TestPatchReplacePendingOldWaitAndReceipt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, old, expiry := patchOpened(t)
		expectPatch(t, a, patchResult{State: "waiting"}, "result", "--wait", "1")
		refusePatchReplacement(t, patchReplacement(a, 2), errPatchUnchanged)
		time.Sleep(23 * time.Hour)
		stagePatchFix(t, "corrected")
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		expectPatch(t, old, patchResult{State: "changed"}, "reply")
		t.Setenv("CODEX_THREAD_ID", testChatID)
		expectPatch(t, a, patchResult{State: "changed"}, "result")
		wait := asyncPatch(t.Context(), a, "result", "--wait", "300")
		synctest.Wait()
		req := patchReplacement(a, 2)
		expectPatch(t, req, patchResult{State: "waiting", Round: 2, ExpiresAt: expiry}, "recheck", "--replace-pending")
		if got := <-wait; got.err != errPatchRound || got.result.State != "" {
			t.Fatal("an old wait crossed a replacement")
		}
		refusePatchReplacement(t, req, errPatchRound)
		refusePatch(t, a, "result", errPatchRound)
		refusePatch(t, a, "compare", errPatchRound)
		expectPatchKnown(t, a, 2, false, false, expiry)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		expectPatchKnown(t, b, 2, false, false, expiry)
		refusePatch(t, b, "read", errPatchRound)
		refusePatch(t, old, "reply", errPatchRound)
		old.Round, old.ReviewCode = 2, b.ReviewCode
		refusePatch(t, old, "reply", errPatchReceipt)
		b.Round = 2
		reply := readPatchFix(t, b)
		refusePatch(t, old, "reply", errPatchReceipt)
		expectPatch(t, reply, patchResult{State: "answered", Round: 2}, "reply")
		t.Setenv("CODEX_THREAD_ID", testChatID)
		a.Round = 2
		expectPatch(t, a, patchResult{State: "answered", Round: 2, Verdict: reply.Verdict, Text: reply.Text}, "result")
		stagePatchFix(t, "third version")
		refusePatchReplacement(t, patchReplacement(a, 3), errPatchDone)
		expectPatch(t, patchReplacement(a, 3), patchResult{State: "waiting", Round: 3, ExpiresAt: expiry}, "recheck")
		time.Sleep(time.Hour)
		refusePatchReplacement(t, patchReplacement(a, 4), errPatchUnavailable)
		expectPatch(t, patchInput{ResultCode: a.ResultCode}, patchResult{State: "forgotten"}, "forget")
	})
}

func TestPatchReplacePendingUnreadAndLostOutput(t *testing.T) {
	req, b, a := patchRoundFixture(t)
	stagePatchFix(t, "partial fix")
	second, err := invokePatch(t.Context(), req, "recheck")
	must(t, err)
	stagePatchFix(t, "NO_EXPORT staged") // Restoring round one must not restore its approval.
	third := patchReplacement(a, 3)
	data, err := json.Marshal(third)
	must(t, err)
	lost := replyWriter(func([]byte) (int, error) { return 0, os.ErrClosed })
	if patchCommand(t.Context(), []string{"recheck", "--replace-pending", "--approved"}, bytes.NewReader(data), lost) != errPatchOutput {
		t.Fatal("missing lost-output warning")
	}
	refusePatchReplacement(t, third, errPatchRound)
	refusePatch(t, a, "result", errPatchRound)
	a.Round = 0
	expectPatchKnown(t, a, 3, false, false, second.ExpiresAt)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	refusePatch(t, b, "read", errPatchRound)
	b.Round = 0
	refusePatchNext(t, b, errPatchRound)
	expectPatchKnown(t, b, 3, false, false, second.ExpiresAt)
	b.Round = 3
	reply := readPatchFix(t, b)
	expectPatch(t, reply, patchResult{State: "answered", Round: 3}, "reply")
}

// Force a save between the initial authorization and the final locked check
// in each direction. Restoring old Git bytes cannot restore an old receipt.
func TestPatchReplacePendingRacingReadAndAnswer(t *testing.T) {
	for _, op := range []string{"recheck", "read", "reply"} {
		t.Run(op, func(t *testing.T) {
			a, b, reply, expiry := patchOpened(t)
			req := patchReplacement(a, 2)
			path, key := patchLocation(t, b)
			_, workspace, err := handoffFolder()
			must(t, err)
			s := patchScope{dir: filepath.Dir(path), workspace: workspace, answer: key}
			input, want := req, errPatchDone
			if op == "recheck" {
				s.round, s.replacePending = 2, true
			} else {
				t.Setenv("CODEX_THREAD_ID", resumeThread)
				input, want = reply, errPatchRound
				if op == "read" {
					input = b
				}
			}
			s.actor = patchActor()
			before, err := s.selectRecord(t.Context(), op, patchSelection(a.Files), 0)
			must(t, err)
			if op == "recheck" {
				t.Setenv("CODEX_THREAD_ID", resumeThread)
				expectPatch(t, reply, patchResult{State: "answered"}, "reply")
				stagePatchFix(t, "fix")
				t.Setenv("CODEX_THREAD_ID", testChatID)
			} else {
				t.Setenv("CODEX_THREAD_ID", testChatID)
				stagePatchFix(t, "fix")
				expectPatch(t, req, patchResult{State: "waiting", Round: 2, ExpiresAt: expiry}, "recheck", "--replace-pending")
				stagePatchFix(t, "NO_EXPORT staged")
				t.Setenv("CODEX_THREAD_ID", resumeThread)
			}
			saved, err := os.ReadFile(path)
			must(t, err)
			if result, err := s.afterSelection(t.Context(), op, input, before); err != want || result.State != "" || len(result.Changes) != 0 {
				t.Fatalf("late %s returned %v, expected %v", op, err, want)
			}
			after, err := os.ReadFile(path)
			must(t, err)
			if !bytes.Equal(saved, after) {
				t.Fatal("late write displaced the winner")
			}
		})
	}
}

func TestPatchReplacePendingConcurrentWriters(t *testing.T) {
	a, b, _, expiry := patchOpened(t)
	stagePatchFix(t, "updated")
	req := patchReplacement(a, 2)
	left := asyncPatch(t.Context(), req, "recheck", "--replace-pending")
	right := asyncPatch(t.Context(), req, "recheck", "--replace-pending")
	winner, loser := <-left, <-right
	if winner.err != nil {
		winner, loser = loser, winner
	}
	must(t, winner.err)
	if winner.result.State != "waiting" || winner.result.Round != 2 || loser.err != errPatchRound && loser.err != errPatchSnapshot {
		t.Fatal("expected exactly one replacement")
	}
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	expectPatchKnown(t, b, 2, false, false, expiry)
}

func TestPatchReplacePendingTemporaryContext(t *testing.T) {
	a, b := contextFixture(t)
	pending := contextOp(t, "recheck", a)
	req := patchReplacement(a, 3)
	refusePatchReplacement(t, req, errPatchDone) // A reservation still has the earlier answer.
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	wide := contextOp(t, "read", b)
	stagePatchFix(t, contextBody("correction"))
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if _, err := invokePatch(t.Context(), req, "recheck", "--replace-pending", "--nearby"); err != errPatchNearby {
		t.Fatal("temporary scope survived a replacement")
	}
	expectPatch(t, req, patchResult{State: "waiting", Round: 3, ExpiresAt: pending.ExpiresAt}, "recheck", "--replace-pending")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	rejectContext(t, "read", b, errPatchRound)
	b.Round = 3
	if _, err := invokePatch(t.Context(), b, "read", "--nearby"); err != errPatchNearby {
		t.Fatal("a stale wider approval applied to a new fix")
	}
	narrow, err := invokePatch(t.Context(), b, "read")
	must(t, err)
	if narrow.State != "match" || narrow.Nearby || narrow.SameQuestion || narrow.AnswerCode == wide.AnswerCode ||
		len(narrow.Changes) != 1 || strings.Contains(narrow.Changes[0].Patch, "guard") {
		t.Fatal("the new read inherited the previous scope or receipt")
	}
}
