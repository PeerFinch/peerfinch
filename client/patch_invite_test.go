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
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func inviteLine(t *testing.T, in patchInput, lang string, share bool, want error) string {
	t.Helper()
	args := []string{"invite", "--lang", lang}
	if share {
		args = append(args, "--share-paths")
	}
	data, err := json.Marshal(in)
	must(t, err)
	var out bytes.Buffer
	err = patchCommand(t.Context(), append(args, "--approved"), bytes.NewReader(data), &out)
	if err != want || err != nil && out.Len() != 0 {
		t.Fatalf("unexpected invitation or error, expected %v", want)
	}
	return out.String()
}

func TestPatchInviteCopyOnly(t *testing.T) {
	ask := patchFixture(t)
	ask.Files = append(ask.Files, patchNeighbor)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result := askPatch(t, ask)
	path, _ := patchLocation(t, read)
	before, err := os.ReadFile(path)
	must(t, err)
	info, err := os.Stat(path)
	must(t, err)
	// Preserve the user's order in the invitation. Selection is a set.
	result.Files = []string{patchNeighbor, patchDoc}
	const paths = "[\"NO_EXPORT_else.txt\",\"lib/NO_EXPORT 购物车.go\"]"
	const guide = "https://peerfinch.com/patch-review.md"
	for _, tc := range []struct {
		lang  string
		share bool
		want  string
	}{
		{"en", false, "Please use " + guide + " with " + read.ReviewCode + " to review my staged changes after confirming the exact files with me.\n"},
		{"zh", false, "请先和我确认要检查的文件，再按 " + guide + " 使用 " + read.ReviewCode + " 复核暂存的改动。\n"},
		{"en", true, "Please use " + guide + " with " + read.ReviewCode + " to review my staged changes after confirming these file names " + paths + " with me.\n"},
		{"zh", true, "请先和我确认这些文件名 " + paths + "，再按 " + guide + " 使用 " + read.ReviewCode + " 复核暂存的改动。\n"},
	} {
		if inviteLine(t, result, tc.lang, tc.share, nil) != tc.want {
			t.Fatal("expected only the approved one-line invitation")
		}
	}
	after, err := os.ReadFile(path)
	must(t, err)
	current, err := os.Stat(path)
	must(t, err)
	files, err := os.ReadDir(filepath.Dir(path))
	must(t, err)
	if !bytes.Equal(before, after) || !os.SameFile(info, current) || !info.ModTime().Equal(current.ModTime()) || len(files) != 2 {
		t.Fatal("inviting must not claim, refresh, or save anything")
	}
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	inviteLine(t, result, "en", false, errPatchUnavailable)
	reply := readPatch(t, read)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	inviteLine(t, result, "zh", true, errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	expectPatch(t, reply, patchResult{State: "answered"}, "reply")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	inviteLine(t, result, "en", false, errPatchUnavailable)
	expectPatch(t, result, patchResult{State: "answered", Verdict: reply.Verdict, Text: reply.Text}, "result")
	expectPatch(t, patchInput{ResultCode: result.ResultCode}, patchResult{State: "forgotten"}, "forget")
	inviteLine(t, result, "en", false, errPatchUnavailable)
}

func TestPatchInviteRechecks(t *testing.T) {
	read, result := askPatch(t, patchFixture(t))
	for _, code := range []string{read.ReviewCode, patchAnswerCode(read.ReviewCode), ""} {
		inviteLine(t, patchInput{Files: result.Files, ResultCode: code}, "zh", true, errPatchInput)
	}
	inviteLine(t, read, "en", false, errPatchInput)
	inviteLine(t, patchInput{Files: result.Files, ResultCode: "PFR-" + randomID()}, "en", false, errPatchUnavailable)
	inviteLine(t, patchInput{Files: []string{patchNeighbor}, ResultCode: result.ResultCode}, "en", true, errPatchUnavailable)
	stagedWrite(t, patchNeighbor, "unrelated\n")
	stagedGit(t, "add", "--", patchNeighbor)
	inviteLine(t, result, "en", false, nil)
	stagedGit(t, "add", "--", patchDoc)
	inviteLine(t, result, "zh", true, errPatchUnavailable)
	stagedWrite(t, patchDoc, "NO_EXPORT staged\n")
	stagedGit(t, "add", "--", patchDoc)
	inviteLine(t, result, "zh", true, nil)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	inviteLine(t, result, "zh", true, errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Chdir(t.TempDir())
	inviteLine(t, result, "zh", true, errPatchUnavailable)
}

func TestPatchInviteUnsafeDisplay(t *testing.T) {
	ask := patchFixture(t)
	for _, name := range []string{
		"lib/PFR-abc", "PFA-notreal.txt", "pfp-abc", "lib/PFH-123", strings.Repeat("A", 32), testChatID,
		"evil\nfile", "evil\u202e.txt", "a\u200bb", "a\u00a0b", "fοo.txt", "a  b", "a..b", "lib/-t",
		"$(command)", "a\x60b", "name[URL]", "a\"b", "a,b", "a;b", "a%20b", "file & git",
	} {
		if paths, err := patchInvitePaths([]string{patchDoc, name}); err != errPatchInvitePath || paths != "" {
			t.Fatal("ambiguous file name in copyable text")
		}
	}
	// Ordinary staged names can still be used without publishing them.
	name := "lib/PFR-" + randomID() + ".txt"
	stagedWrite(t, name, "NO_EXPORT\n")
	stagedGit(t, "add", "--", name)
	ask.Files = append(ask.Files, name)
	read, result := askPatch(t, ask)
	inviteLine(t, result, "en", true, errPatchInvitePath)
	line := inviteLine(t, result, "en", false, nil)
	if strings.Contains(line, "PFR-") || strings.Contains(line, patchDoc) || !strings.Contains(line, read.ReviewCode) {
		t.Fatal("unexpected disclosure in path-free invitation")
	}
}

func TestPatchInviteExpiryAndLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		read, result := askPatch(t, patchFixture(t))
		path, _ := patchLocation(t, read)
		dir := filepath.Dir(path)
		data, err := json.Marshal(result)
		must(t, err)
		unlock, err := patchLock(t.Context(), dir)
		must(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		var out bytes.Buffer
		err = patchCommand(ctx, []string{"invite", "--lang", "zh", "--approved"}, bytes.NewReader(data), &out)
		cancel()
		unlock()
		if !errors.Is(err, context.DeadlineExceeded) || out.Len() != 0 {
			t.Fatal("cancelled wait exposed an invitation")
		}
		time.Sleep(24*time.Hour - time.Second)
		inviteLine(t, result, "en", false, nil)
		time.Sleep(time.Second)
		inviteLine(t, result, "en", false, errPatchUnavailable)
		lock := filepath.Join(dir, ".lock")
		must(t, os.Remove(lock))
		inviteLine(t, result, "zh", true, errPatchStore)
		if _, err := os.Lstat(lock); !os.IsNotExist(err) {
			t.Fatal("invitation recreated store lock")
		}
	})
}

func TestPatchInviteInputAndOutput(t *testing.T) {
	_, result := askPatch(t, patchFixture(t))
	var out bytes.Buffer
	for _, flags := range []string{
		"invite", "invite --approved", "invite --lang zh", "invite --lang zh --share-paths",
		"invite --lang fr --approved", "invite --lang zh --approved --share-paths",
		"invite --lang en --share --approved", "invite --lang zh --share-paths --share-paths --approved",
		"invite --lang zh --wait 1 --approved", "invite --lang en PFR-invalid --approved",
	} {
		if err := patchCommand(t.Context(), strings.Fields(flags), stagedTrapReader{}, &out); err != errPatchInput || out.Len() != 0 {
			t.Fatal("missing approval or malformed flags consumed stdin")
		}
	}
	args := []string{"invite", "--lang", "en", "--approved"}
	data, err := json.Marshal(result)
	must(t, err)
	for _, extra := range []string{"text", "review_code", "result_code", "answer_code", "share_paths", "lang", "FILES"} {
		raw := "{\"" + extra + "\":\"NO_EXPORT\"," + string(data[1:])
		if err := patchCommand(t.Context(), args, strings.NewReader(raw), &out); err != errPatchInput || out.Len() != 0 {
			t.Fatal("unexpected invitation fields accepted")
		}
	}
	for _, write := range []replyWriter{
		func(b []byte) (int, error) { return 0, errors.New("NO_EXPORT") },
		func(b []byte) (int, error) { return len(b) - 1, nil },
	} {
		if err := patchCommand(t.Context(), args, bytes.NewReader(data), write); err != errPatchOutput {
			t.Fatal("invitation output error leaked details or went undetected")
		}
	}
	reader := io.TeeReader(bytes.NewReader(data), replyWriter(func(b []byte) (int, error) {
		t.Setenv("CODEX_THREAD_ID", testChatID)
		return len(b), nil
	}))
	if err := patchCommand(t.Context(), args, reader, &out); err != errPatchUnavailable || out.Len() != 0 {
		t.Fatal("session changed during input")
	}
}
