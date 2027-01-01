//go:build !devicecheck

package main

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func verifiedDayRequest(t *testing.T, extra ...string) (patchInput, string) {
	t.Helper()
	ask := patchFixture(t)
	ask.Files = append(ask.Files, extra...)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result := askPatch(t, ask)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
	reply := readPatch(t, read)
	expectPatch(t, reply, patchResult{State: "answered"}, "reply")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	js, err := json.Marshal(map[string]any{
		"goal": "保护库存", "context": "两行总共六件，库存只有五件。", "next": "确认整个订单都被拒绝。",
		"result_code": result.ResultCode, "files": ask.Files,
	})
	must(t, err)
	return result, string(js)
}

func saveForNextChat(t *testing.T, data string) string {
	t.Helper()
	saved, err := runHandoff(t, data, "save", "--here", "--patch", "--approved")
	must(t, err)
	if saved.State != "saved" || !saved.HasPatchSnapshot || saved.FileCount != 1 || saved.HasReviewLink || !saved.Here ||
		!strings.Contains(saved.PasteEN, handoffPatchGuide) || !strings.Contains(saved.PasteZH, handoffPatchGuide) {
		t.Fatal("expected a staged handoff only")
	}
	return saved.Code
}

func TestHandoffPatchOnlyExplicitSelection(t *testing.T) {
	in, payload := verifiedDayRequest(t)
	for _, args := range [][]string{
		{"save", "--here", "--patch"},
		{"save", "--patch", "--approved"},
		{"save", "--here", "--patch", "--patch", "--approved"},
		{"save", "--here", "--files", "--patch", "--approved"},
		{"save", "--here", "--patch", "--review", "--approved"},
		{"save", "--reply", "--here", "--patch", "--approved"},
		{"save", "--here", "--exact-reply", "--patch", "--approved"},
		{"save", "--here", "--approved"},
	} {
		if _, err := runHandoff(t, payload, args...); err == nil {
			t.Fatal("accepted mixed or implicit mode")
		}
	}
	for _, bad := range []string{
		strings.Replace(payload, "{", `{"unknown":false,`, 1),
		strings.Replace(payload, "{", `{"goal":"not allowed",`, 1),
		strings.Replace(payload, "{", `{"peer":"@x",`, 1),
		strings.Replace(payload, "{", `{"self":null,`, 1),
		strings.Replace(payload, "保护库存", "diff --git a/path b/path", 1),
		strings.Replace(payload, "保护库存", strings.ToUpper(in.ResultCode), 1),
		strings.Replace(payload, in.ResultCode, patchReviewCode(in.ResultCode), 1),
		strings.Replace(payload, patchDoc, "./"+patchDoc, 1),
	} {
		if _, err := runHandoff(t, bad, "save", "--here", "--patch", "--approved"); err == nil {
			t.Fatal("accepted invalid or private content")
		}
	}
	if r, err := runHandoff(t, "", "here", "--approved"); err != nil || r.State != "empty" {
		t.Fatal("invalid note became visible")
	}
	code := saveForNextChat(t, payload)
	dir, err := handoffDir(false)
	must(t, err)
	for _, name := range []string{handoffPath(dir, code), handoffReplyPath(dir, code)} {
		b, err := os.ReadFile(name)
		must(t, err)
		for _, private := range []string{in.ResultCode, patchReviewCode(in.ResultCode), patchQuestionText, patchAnswerText, "NO_EXPORT staged", "NO_EXPORT unstaged", "NO_EXPORT neighbor", patchNeighbor, testChatID, resumeThread, `"verdict"`} {
			if strings.Contains(string(b), private) {
				t.Fatal("review content escaped into handoff")
			}
		}
	}
	// Only an ordinary summary is recoverable outside the chosen folder.
	moved, err := runHandoff(t, "", "open", code, "--moved", "--approved")
	must(t, err)
	if moved.Here || moved.HasPatchSnapshot || len(moved.PatchFiles) != 0 {
		t.Fatal("moved note disclosed the original selection")
	}
	t.Setenv("CODEX_THREAD_ID", "")
	mustReport, err := runHandoff(t, reportFixture, "report", code, "--approved")
	must(t, err)
	if mustReport.Revision != 1 {
		t.Fatal("unexpected note revision")
	}
	res, err := runHandoff(t, noteFilesInput(false, patchDoc), "check", code, "--patch", "--approved")
	must(t, err)
	if res.State != "same_staged_changes" || res.Note != nil || res.PatchFiles != nil {
		t.Fatal("report changed review snapshot or disclosed note")
	}
}

func TestHandoffPatchBindingAndExpiry(t *testing.T) {
	in, payload := verifiedDayRequest(t)
	first := saveForNextChat(t, payload)
	second := saveForNextChat(t, strings.Replace(payload, "保护库存", "另一笔订单", 1))
	dir, err := handoffDir(false)
	must(t, err)
	st := time.Now().UnixMilli()
	record, err := readHandoff(dir, first, st)
	must(t, err)
	file := handoffReplyPath(dir, first)
	original, err := os.ReadFile(file)
	must(t, err)
	other, err := os.ReadFile(handoffReplyPath(dir, second))
	must(t, err)
	// A valid attachment from another note is unusable here.
	for _, bad := range [][]byte{other, []byte("{}"), append(append([]byte(nil), original...), ' ')} {
		must(t, os.WriteFile(file, bad, 0600))
		opened, err := runHandoff(t, "", "open", first, "--approved")
		must(t, err)
		if opened.Note == nil || opened.HasPatchSnapshot || len(opened.PatchFiles) != 0 {
			t.Fatal("invalid snapshot shown")
		}
		if _, err = checkHandoffPatch(t.Context(), dir, first, in.Files, st); !errors.Is(err, errHandoffPatch) {
			t.Fatal("invalid comparison allowed")
		}
	}
	must(t, os.WriteFile(file, original, 0600))
	if _, err = checkHandoffPatch(t.Context(), dir, first, in.Files, record.Expires); !errors.Is(err, errHandoffPatch) {
		t.Fatal("expired check allowed")
	}
	if r, err := (handoffSearch{}).list(dir, record.Workspace, record.Expires+handoffTTL); err != nil || r.State != "empty" {
		t.Fatal("expired project note discoverable")
	}
	r, err := useHandoff(dir, "forget", first, nil, false, false, record.Expires)
	must(t, err)
	if r.State != "forgotten" || hasHandoffReply(dir, first) || !hasHandoffReply(dir, second) {
		t.Fatal("forget removed wrong attachment")
	}
	expectPatch(t, in, patchResult{State: "answered", Verdict: "block", Text: patchAnswerText}, "result")
}
