//go:build !devicecheck

package main

import (
	"bytes"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const patchGap = "The retry logic is outside the selected changes. Check how it handles a repeated order."

func TestPatchInconclusiveConsent(t *testing.T) {
	ask := patchFixture(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result := askPatch(t, ask)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	var out bytes.Buffer
	if err := patchCommand(t.Context(), []string{"reply"}, stagedTrapReader{}, &out); err != errPatchInput || out.Len() != 0 {
		t.Fatal("unapproved reply consumed input or produced output")
	}
	in := patchInput{Files: read.Files, AnswerCode: patchAnswerCode(read.ReviewCode), Verdict: "unverified", Text: patchGap}
	refusePatch(t, in, "reply", errPatchUnavailable)
	in.AnswerCode = readPatch(t, read).AnswerCode
	for _, text := range []string{" ", patchDoc, in.AnswerCode, strings.Repeat("x", patchTextLimit+1)} {
		bad := in
		bad.Text = text
		refusePatch(t, bad, "reply", errPatchText)
	}
	for _, verdict := range []string{"UNVERIFIED", "unknown", "waiting", "unverified "} {
		bad := in
		bad.Verdict = verdict
		refusePatch(t, bad, "reply", errPatchInput)
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	refusePatch(t, in, "reply", errPatchUnavailable)
	expectPatch(t, result, patchResult{State: "waiting"}, "result")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	expectPatch(t, in, patchResult{State: "answered"}, "reply")
	refusePatch(t, result, "result", errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	expectPatch(t, result, patchResult{State: "answered", Verdict: in.Verdict, Text: patchGap}, "result")
}

func TestPatchInconclusiveEndsWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		read, result := askPatch(t, patchFixture(t))
		reply := readPatch(t, read)
		reply.Verdict, reply.Text = "unverified", patchGap
		wrong := reply
		wrong.Files = []string{patchNeighbor}
		expectPatch(t, wrong, patchResult{State: "changed"}, "reply")
		expectPatch(t, result, patchResult{State: "waiting"}, "result")

		waiting := asyncPatch(t.Context(), result, "result", "--wait", "300")
		synctest.Wait()
		start := time.Now()
		expectPatch(t, reply, patchResult{State: "answered"}, "reply")
		got := <-waiting
		must(t, got.err)
		if got.result.State != "answered" || got.result.Verdict != reply.Verdict || got.result.Text != patchGap || time.Since(start) > time.Second {
			t.Fatal("inconclusive answer did not promptly release the waiting author")
		}
		expectPatch(t, reply, patchResult{State: "answered"}, "reply")
		for _, verdict := range []string{"pass", "block"} {
			other := reply
			other.Verdict = verdict
			refusePatch(t, other, "reply", errPatchDone)
		}
		other := reply
		other.Text = "Different finding."
		refusePatch(t, other, "reply", errPatchDone)
		refusePatch(t, read, "read", errPatchDone)
		expectPatch(t, result, patchResult{State: "answered", Verdict: "unverified", Text: patchGap}, "result")
		stagedWrite(t, patchDoc, "different staged change\n")
		stagedGit(t, "add", "--", patchDoc)
		expectPatch(t, result, patchResult{State: "changed"}, "result")
		expectPatch(t, reply, patchResult{State: "changed"}, "reply")
	})
}
