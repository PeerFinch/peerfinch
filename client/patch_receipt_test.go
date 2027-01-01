//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Use a real broken fd 1. On Unix a direct stdout write can kill the
// process before it can check the record or return a diagnostic.
func TestPatchAskClosedPipe(t *testing.T) {
	const helper = "PEERFINCH_TEST_PATCH_PIPE"
	if os.Getenv(helper) == "1" && len(os.Args) >= 4 && os.Args[2] == "--" {
		os.Args = append([]string{os.Args[0], "patch"}, os.Args[3:]...)
		main()
		os.Exit(0)
	}
	body, err := json.Marshal(patchFixture(t))
	must(t, err)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	exe, err := os.Executable()
	must(t, err)
	for _, op := range []string{"ask", "ask --invite en", "ask --nearby --invite zh --share-paths"} {
		t.Run(op, func(t *testing.T) {
			r, w, err := os.Pipe()
			must(t, err)
			must(t, r.Close())
			defer w.Close()
			var stderr bytes.Buffer
			cmd := exec.CommandContext(t.Context(), exe, strings.Fields("-test.run=^TestPatchAskClosedPipe$ -- "+op+" --approved")...)
			cmd.Env = append(os.Environ(), helper+"=1")
			cmd.Stdin = bytes.NewReader(body)
			cmd.Stdout, cmd.Stderr = w, &stderr
			if cmd.Run() == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 ||
				strings.TrimSpace(stderr.String()) != "peerfinch: "+errPatchRemoved.Error() {
				t.Fatal("missing or unsafe broken-pipe diagnostic")
			}
			dir, err := patchDir(false)
			must(t, err)
			files, err := os.ReadDir(dir)
			must(t, err)
			if len(files) != 1 || files[0].Name() != ".lock" {
				t.Fatal("unreachable review remained on disk")
			}
		})
	}
}

func TestPatchAskIncompleteReceipt(t *testing.T) {
	ask := patchFixture(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	_, other := askPatch(t, ask)
	body, err := json.Marshal(ask)
	must(t, err)
	for _, mode := range []string{"empty", "partial", "missing newline", "full with error", "claimed", "answered", "replaced", "different chat", "different folder", "missing lock"} {
		t.Run(mode, func(t *testing.T) {
			var path string
			var before []byte
			w := replyWriter(func(p []byte) (int, error) {
				var receipt patchResult
				must(t, json.Unmarshal(p, &receipt))
				read := patchInput{Files: ask.Files, ReviewCode: patchReviewCode(receipt.ResultCode)}
				var key string
				path, key = patchLocation(t, read)
				switch mode {
				case "claimed", "answered":
					t.Setenv("CODEX_THREAD_ID", resumeThread)
					reply := readPatch(t, read)
					if mode == "answered" {
						expectPatch(t, reply, patchResult{State: "answered"}, "reply")
					}
					t.Setenv("CODEX_THREAD_ID", testChatID)
				case "replaced":
					var rec patchRecord
					must(t, exchangeRecord(path, handoffLimit, &rec))
					rec.Question.Text = "A different review."
					rec.Digest = rec.digest(key)
					must(t, writeJSON(path, rec))
				case "different chat":
					t.Setenv("CODEX_THREAD_ID", resumeThread)
				case "different folder":
					t.Chdir(t.TempDir())
				case "missing lock":
					must(t, os.Remove(filepath.Join(filepath.Dir(path), ".lock")))
				}
				var err error
				before, err = os.ReadFile(path)
				must(t, err)
				switch mode {
				case "partial":
					return len(p) / 2, nil
				case "missing newline":
					return len(p) - 1, nil
				case "full with error":
					return len(p), io.ErrClosedPipe
				case "claimed", "answered":
					return bytes.Index(p, []byte(read.ReviewCode)) + len(read.ReviewCode), io.ErrClosedPipe
				}
				return 0, io.ErrClosedPipe
			})
			err := patchCommand(t.Context(), []string{"ask", "--invite", "en", "--approved"}, bytes.NewReader(body), w)
			after, readErr := os.ReadFile(path)
			if mode == "empty" || mode == "partial" {
				if err != errPatchRemoved || !os.IsNotExist(readErr) {
					t.Fatal("undelivered new review was not removed")
				}
				return
			}
			if err != errPatchKept || readErr != nil || !bytes.Equal(before, after) {
				t.Fatal("lost or changed a delivered or unverifiable review")
			}
			if mode == "missing lock" {
				if _, err := os.Lstat(filepath.Join(filepath.Dir(path), ".lock")); !os.IsNotExist(err) {
					t.Fatal("cleanup recreated the lock")
				}
			}
		})
	}
	expectPatch(t, other, patchResult{State: "waiting"}, "result")
}

func TestPatchCommittedReceipt(t *testing.T) {
	ask := patchFixture(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result := askPatch(t, ask)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	short := replyWriter(func(p []byte) (int, error) { return len(p) / 2, nil })
	fail := func(op string, in patchInput) {
		t.Helper()
		body, err := json.Marshal(in)
		must(t, err)
		if err := patchCommand(t.Context(), []string{op, "--approved"}, bytes.NewReader(body), short); err != errPatchOutput {
			t.Fatal("short output went undetected for", op)
		}
	}
	fail("read", read)
	reply := readPatch(t, read)
	fail("reply", reply)
	fail("status", read)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	fail("result", result)
	expectPatch(t, result, patchResult{State: "answered", Verdict: reply.Verdict, Text: reply.Text}, "result")
}
