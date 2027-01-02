//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func revisitFlags(lang string) []string {
	return []string{"revisit", "--helper", lang, "--share-paths"}
}

func revisitFixture(t *testing.T, extra ...string) (patchInput, patchInput) {
	t.Helper()
	ask := patchFixture(t)
	ask.Files = append(ask.Files, extra...)
	read, result := askPatchHelper(t, ask, "en")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	match, err := invokePatch(t.Context(), read, "read", "--helper")
	must(t, err)
	reply := patchInput{Files: read.Files, AnswerCode: match.AnswerCode, Verdict: "block", Text: patchAnswerText}
	expectPatch(t, reply, patchResult{State: "answered"}, "reply", "--helper")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	body, err := json.Marshal(map[string]any{
		"goal": "Prior checkout risk", "context": "Previous failure.", "next": "Confirm one charge.",
		"files": ask.Files, "result_code": result.ResultCode,
	})
	must(t, err)
	saved, err := runHandoff(t, string(body), "save", "--here", "--patch", "--approved")
	must(t, err)
	result.Text = patchFixQuestion
	return result, patchInput{Files: ask.Files, Text: patchFixQuestion, NoteCode: saved.Code}
}

func revisitWaiting(t *testing.T, in patchInput, lang string) (patchInput, patchInput) {
	t.Helper()
	start := time.Now().UnixMilli()
	q, err := invokePatch(t.Context(), in, revisitFlags(lang)...)
	must(t, err)
	if !validPatchCode(q.ResultCode, "PFR-") || q.ResultCode == in.ResultCode ||
		q.ExpiresAt < start+patchTTL || q.ExpiresAt > time.Now().UnixMilli()+patchTTL {
		t.Fatal("expected an independent helper and a new 24-hour access period")
	}
	code := patchReviewCode(q.ResultCode)
	paths, err := patchInvitePaths(in.Files)
	must(t, err)
	want := patchResult{State: "waiting", ResultCode: q.ResultCode, ExpiresAt: q.ExpiresAt, Invitation: patchHelperInvitation(lang, code, paths)}
	if !reflect.DeepEqual(q, want) {
		t.Fatal("expected the same scoped invitation and receipt as a new helper")
	}
	read := patchInput{Files: in.Files, ReviewCode: code}
	path, key := patchLocation(t, read)
	var rec patchRecord
	must(t, exchangeRecord(path, handoffLimit, &rec))
	if !rec.valid(key, time.Now().UnixMilli()) || !rec.Question.Helper || rec.Question.Branch || rec.Question.Text != in.Text ||
		rec.Question.Owner != patchActor() || rec.Reviewer != "" || rec.Text != "" || rec.Verdict != "" || rec.paired() {
		t.Fatal("old authority or answer carried over")
	}
	raw, err := os.ReadFile(path)
	must(t, err)
	for _, private := range []string{in.NoteCode, in.ResultCode, patchQuestionText, patchAnswerText, "Prior checkout risk", "Previous failure.", "Confirm one charge.", "NO_EXPORT", resumeThread} {
		if private != "" && bytes.Contains(raw, []byte(private)) {
			t.Fatal("source content leaked into new record")
		}
	}
	return read, patchInput{Files: in.Files, ResultCode: q.ResultCode}
}

func TestPatchRevisitConsentAndInput(t *testing.T) {
	useHome(t)
	for _, line := range []string{
		"revisit --approved", "revisit --helper en --share-paths", "revisit --helper en --approved",
		"revisit --helper fr --share-paths --approved", "revisit --invite en --share-paths --approved",
		"revisit --helper en --share-paths --file-numbers --approved", "revisit --nearby --helper zh --share-paths --approved",
		"revisit --helper zh --share-paths --wait 1 --approved", "revisit --helper --share-paths zh --approved",
	} {
		if err := patchCommand(t.Context(), strings.Fields(line), stagedTrapReader{}, io.Discard); err != errPatchInput {
			t.Fatalf("bad flags accepted or input consumed for %s", line)
		}
	}
	flags := append(revisitFlags("zh"), "--approved")
	if err := branchCommand(t.Context(), flags, stagedTrapReader{}, io.Discard); err != errBranchInput {
		t.Fatal("accepted revisit for a committed review")
	}
	for _, id := range []string{"", "invalid"} {
		t.Setenv("CODEX_THREAD_ID", id)
		if err := patchCommand(t.Context(), flags, stagedTrapReader{}, io.Discard); err != errPatchHelperChat {
			t.Fatal("read input without a stable host ID")
		}
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	result, note := "PFR-"+randomID(), "PFH-"+newReviewCode()
	raw := `{"files":["a.txt"],"text":"Risk?","result_code":"` + result + `"}`
	for _, bad := range []string{
		`{"files":["a.txt"],"text":"Risk?"}`, `{"files":["a.txt"],"result_code":"` + result + `"}`,
		strings.Replace(raw, "{", `{"note_code":"`+note+`",`, 1), strings.Replace(raw, "{", `{"note_code":null,`, 1),
		strings.Replace(raw, "{", `{"text":"Duplicate",`, 1), strings.Replace(raw, "{", `{"round":2,`, 1),
		strings.Replace(raw, "{", `{"base":"refs/heads/main",`, 1), strings.Replace(raw, "{", `{"extra":"",`, 1),
		strings.Replace(raw, "result_code", "note_code", 1), strings.Replace(raw, result, note, 1),
		strings.Replace(raw, result, patchReviewCode(result), 1), strings.Replace(raw, "a.txt", ".env", 1),
		strings.Replace(raw, "a.txt", `a.txt","a.txt`, 1), raw + "{}",
	} {
		var out bytes.Buffer
		if err := patchCommand(t.Context(), flags, strings.NewReader(bad), &out); err != errPatchInput || out.Len() != 0 {
			t.Fatal("accepted malformed, ambiguous or overbroad input")
		}
	}
	for _, text := range []string{" ", "a.txt", result, note, "diff --git a/file b/file", strings.Repeat("a", patchTextLimit+1)} {
		in := patchInput{Files: []string{"a.txt"}, Text: text, NoteCode: note}
		refusePatchHelper(t, in, errPatchText, revisitFlags("zh")...)
	}
	refusePatchHelper(t, patchInput{Files: []string{"a [1].txt"}, Text: "Risk?", ResultCode: result}, errPatchHelperPath, revisitFlags("en")...)
	if _, err := patchDir(false); err == nil {
		t.Fatal("invalid revisit created a patch store")
	}
}

func TestPatchRevisitIndependentReview(t *testing.T) {
	in, note := revisitFixture(t, patchNeighbor)
	read := patchInput{Files: in.Files, ReviewCode: patchReviewCode(in.ResultCode)}
	old := patchInput{Files: in.Files, ResultCode: in.ResultCode}
	original, _ := patchLocation(t, read)
	before, err := os.ReadFile(original)
	must(t, err)
	in.Files = []string{patchNeighbor, patchDoc}
	in.Text += " Cite " + patchNumberRequest + "."
	// Working edits, a different argument order and unrelated staging do not qualify.
	stagedWrite(t, "unrelated.txt", "unrelated\n")
	stagedGit(t, "add", "--", "unrelated.txt")
	for _, request := range []patchInput{in, note} {
		expectPatch(t, request, patchResult{State: "unchanged"}, revisitFlags("zh")...)
	}
	entries, err := os.ReadDir(filepath.Dir(original))
	must(t, err)
	if len(entries) != 2 {
		t.Fatal("unchanged selection created another review")
	}
	stagePatchFix(t, "NO_EXPORT fixed")
	stagedWrite(t, patchDoc, "other local edit\n")
	worker, fresh := revisitWaiting(t, in, "zh")
	expectPatch(t, old, patchResult{State: "changed"}, "result")
	expectPatch(t, fresh, patchResult{State: "waiting"}, "result")
	refusePatchHelper(t, worker, errPatchUnavailable, "read", "--helper")
	t.Setenv("CODEX_THREAD_ID", twoThirdChat)
	refusePatch(t, worker, "read", errPatchUnavailable)
	match, err := invokePatch(t.Context(), worker, "read", "--helper", "--file-numbers")
	must(t, err)
	if match.State != "match" || match.Text != in.Text || len(match.Changes) != 2 ||
		match.Changes[1].Path != patchDoc || match.Changes[1].FileNumber != 2 ||
		!strings.Contains(match.Changes[1].Patch, "+NO_EXPORT fixed") ||
		strings.Contains(match.Changes[1].Patch, "staged") || strings.Contains(match.Changes[1].Patch, "other local edit") {
		t.Fatal("worker saw the wrong evidence or the old question")
	}
	reply := patchInput{Files: in.Files, AnswerCode: match.AnswerCode, Verdict: "pass", Text: "Line two now checks for a duplicate."}
	expectPatch(t, reply, patchResult{State: "answered"}, "reply", "--helper")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	expectPatch(t, fresh, patchResult{State: "answered", Verdict: reply.Verdict, Text: reply.Text}, "result")
	recheck := fresh
	recheck.Round, recheck.Text = 2, "Check again?"
	refusePatch(t, recheck, "recheck", errPatchUnavailable)
	refusePatch(t, fresh, "status", errPatchUnavailable)
	after, err := os.ReadFile(original)
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("existing receipt changed")
	}
	stagePatchFix(t, "yet another edit")
	expectPatch(t, fresh, patchResult{State: "changed"}, "result")
	expectPatch(t, old, patchResult{State: "changed"}, "result")
}

func TestPatchRevisitFromNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, note := revisitFixture(t)
		time.Sleep(25 * time.Hour)
		refusePatchHelper(t, in, errPatchRevisit, revisitFlags("en")...)
		expectPatch(t, patchInput{ResultCode: in.ResultCode}, patchResult{State: "forgotten"}, "forget")
		dir, err := patchDir(false)
		must(t, err)
		must(t, os.Remove(filepath.Join(dir, ".lock")))
		must(t, os.Remove(dir))
		t.Setenv("CODEX_THREAD_ID", twoThirdChat)
		expectPatch(t, note, patchResult{State: "unchanged"}, revisitFlags("en")...)
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Fatal("unchanged note recreated the old patch store")
		}
		stagePatchFix(t, "new fix")
		worker, result := revisitWaiting(t, note, "en")
		_, err = runHandoff(t, "", "forget", note.NoteCode, "--approved")
		must(t, err)
		refusePatchHelper(t, note, errPatchRevisit, revisitFlags("en")...)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		refusePatch(t, result, "result", errPatchUnavailable)
		t.Setenv("CODEX_THREAD_ID", testThread)
		match, err := invokePatch(t.Context(), worker, "read", "--helper")
		must(t, err)
		if match.State != "match" || match.Text != patchFixQuestion || len(match.Changes) != 1 || !strings.Contains(match.Changes[0].Patch, "+new fix") {
			t.Fatal("new worker depended on old question or note")
		}
	})
}

func TestPatchRevisitCancelBeforeRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := patchCommand(ctx, append(revisitFlags("en"), "--approved"), stagedTrapReader{}, io.Discard); err != context.Canceled {
		t.Fatal("canceled command consumed input")
	}
}

func TestPatchRevisitRefusesOtherSources(t *testing.T) {
	in, note := revisitFixture(t)
	ask := patchInput{Files: in.Files, Text: patchQuestionText}
	pendingRead, pending := askPatchHelper(t, ask, "zh")
	pending.Text = patchFixQuestion
	manualRead, manual := askPatch(t, ask)
	manual.Text = patchFixQuestion
	flags := revisitFlags("en")
	refusePatchHelper(t, pending, errPatchRevisit, flags...)
	_, err := invokePatch(t.Context(), pending, revisitFlags("zh")...)
	if err == nil || !strings.Contains(err.Error(), "有效期") || !strings.Contains(err.Error(), "未创建邀请") {
		t.Fatal("missing guidance for an unavailable source")
	}
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	_, err = invokePatch(t.Context(), pendingRead, "read", "--helper")
	must(t, err)
	expectPatch(t, readPatch(t, manualRead), patchResult{State: "answered"}, "reply")
	refusePatchHelper(t, in, errPatchRevisit, flags...)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	stagePatchFix(t, "a change")
	refusePatchHelper(t, pending, errPatchRevisit, flags...)
	refusePatchHelper(t, manual, errPatchRevisit, flags...)
	for _, original := range []patchInput{in, note} {
		for _, files := range [][]string{{patchNeighbor}, {patchNeighbor, patchDoc}} {
			wrong := original
			wrong.Files = files
			refusePatchHelper(t, wrong, errPatchRevisit, flags...)
		}
	}
	plain, err := runHandoff(t, `{"goal":"Example","context":"Note","next":"Next"}`, "save", "--here", "--approved")
	must(t, err)
	other := note
	other.NoteCode = plain.Code
	refusePatchHelper(t, other, errPatchRevisit, flags...)
	dir, err := handoffDir(false)
	must(t, err)
	path := handoffReplyPath(dir, note.NoteCode)
	snapshot, err := os.ReadFile(path)
	must(t, err)
	must(t, os.WriteFile(handoffReplyPath(dir, plain.Code), snapshot, 0600))
	refusePatchHelper(t, other, errPatchRevisit, flags...)
	t.Chdir(t.TempDir())
	refusePatchHelper(t, in, errPatchRevisit, flags...)
	refusePatchHelper(t, note, errPatchRevisit, flags...)
}

func TestPatchRevisitRefusesBranchReceipt(t *testing.T) {
	branchReadFixture(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	worker, result := branchStart(t, "--helper en")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	match := branchCall(t, worker, "read --helper", nil)
	answer := patchInput{Base: worker.Base, Files: worker.Files, AnswerCode: match.AnswerCode, Verdict: "block", Text: patchAnswerText}
	branchCall(t, answer, "reply --helper", nil)
	stagedWrite(t, "file", "staged fix\n")
	stagedGit(t, "add", "--", "file")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	result.Base, result.Text = "", patchFixQuestion
	refusePatchHelper(t, result, errPatchRevisit, revisitFlags("en")...)
}

func TestPatchRevisitRefusesMissingSelection(t *testing.T) {
	in, note := revisitFixture(t, patchNeighbor)
	check := func() {
		t.Helper()
		for _, request := range []patchInput{in, note} {
			refusePatchHelper(t, request, errPatchRevisitSelection, revisitFlags("en")...)
			_, err := invokePatch(t.Context(), request, revisitFlags("zh")...)
			if err == nil || !strings.Contains(err.Error(), "改名或删除") || !strings.Contains(err.Error(), "未创建邀请") {
				t.Fatal("missing guidance for changed paths")
			}
		}
	}
	// A rename of a tracked path has a staged deletion at the old name.
	stagedGit(t, "mv", "--", patchDoc, "other.go")
	check()
	stagedGit(t, "reset", "-q", "HEAD", "--", patchDoc)
	check()
	stagePatchFix(t, "new fix")
	// The other selected file was newly added. Its old path is now absent.
	stagedGit(t, "mv", "--", patchNeighbor, "other.txt")
	check()
	dir, err := patchDir(false)
	must(t, err)
	files, err := os.ReadDir(dir)
	must(t, err)
	if len(files) != 2 {
		t.Fatal("an incomplete selection produced a review")
	}
}

func TestPatchRevisitLifetimes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, note := revisitFixture(t)
		time.Sleep(23 * time.Hour)
		stagePatchFix(t, "change")
		_, current := revisitWaiting(t, in, "en")
		time.Sleep(time.Hour)
		refusePatchHelper(t, in, errPatchRevisit, revisitFlags("en")...)
		expectPatch(t, current, patchResult{State: "waiting"}, "result")
		time.Sleep(6 * 24 * time.Hour)
		refusePatchHelper(t, note, errPatchRevisit, revisitFlags("en")...)
	})
}

func TestPatchRevisitLostReceipt(t *testing.T) {
	in, note := revisitFixture(t)
	stagePatchFix(t, "second version")
	original, _ := patchLocation(t, patchInput{ReviewCode: patchReviewCode(in.ResultCode)})
	before, err := os.ReadFile(original)
	must(t, err)
	flags := append(revisitFlags("en"), "--approved")
	for _, request := range []patchInput{in, note} {
		body, err := json.Marshal(request)
		must(t, err)
		for _, mode := range []string{"partial", "claimed", "complete"} {
			var path string
			writer := replyWriter(func(data []byte) (int, error) {
				var receipt patchResult
				must(t, json.Unmarshal(data, &receipt))
				worker := patchInput{Files: request.Files, ReviewCode: patchReviewCode(receipt.ResultCode)}
				path, _ = patchLocation(t, worker)
				if mode == "claimed" {
					t.Setenv("CODEX_THREAD_ID", twoThirdChat)
					match, err := invokePatch(t.Context(), worker, "read", "--helper")
					must(t, err)
					if match.State != "match" {
						t.Fatal("new worker could not claim invitation during output")
					}
					t.Setenv("CODEX_THREAD_ID", testChatID)
				}
				if mode == "complete" {
					return len(data) - 1, io.ErrClosedPipe
				}
				return len(data) / 2, io.ErrClosedPipe
			})
			err = patchCommand(t.Context(), flags, bytes.NewReader(body), writer)
			_, statErr := os.Stat(path)
			if mode == "partial" {
				if err != errPatchRemoved || !os.IsNotExist(statErr) {
					t.Fatal("incomplete unclaimed request left a record")
				}
			} else if err != errPatchKept || statErr != nil {
				t.Fatal("lost a delivered or already claimed request")
			}
			after, err := os.ReadFile(original)
			must(t, err)
			if !bytes.Equal(before, after) {
				t.Fatal("lost receipt affected the previous question")
			}
		}
	}
}

func TestPatchRevisitLockWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, note := revisitFixture(t)
		stagePatchFix(t, "approved")
		dir, err := patchDir(false)
		must(t, err)
		for _, request := range []patchInput{in, note} {
			// The receipt first locks its source. A note reaches the patch
			// lock only after Git, while guarding that exact note.
			unlock, err := patchLock(t.Context(), dir)
			must(t, err)
			ctx, cancel := context.WithCancel(t.Context())
			done := asyncPatch(ctx, request, revisitFlags("en")...)
			synctest.Wait()
			cancel()
			got := <-done
			unlock()
			if got.err != context.Canceled || got.result.State != "" {
				t.Fatal("cancellation during lock wait returned an invitation")
			}
		}
		// A different version staged during final contention must not be
		// substituted, even if the saved note is still the same.
		unlock, err := patchLock(t.Context(), dir)
		must(t, err)
		done := asyncPatch(t.Context(), note, revisitFlags("zh")...)
		synctest.Wait()
		stagePatchFix(t, "unapproved change")
		unlock()
		if got := <-done; got.err != errPatchSnapshot || got.result.State != "" {
			t.Fatal("a busy lock caused a retry against a different fix")
		}
		_, err = runHandoff(t, "", "forget", note.NoteCode, "--approved")
		must(t, err)
		entries, err := os.ReadDir(dir)
		must(t, err)
		if len(entries) != 2 {
			t.Fatal("interrupted review created storage")
		}
	})
}
