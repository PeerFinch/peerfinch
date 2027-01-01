//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestHandoffPatchWorkingVersions(t *testing.T) {
	newStagedRepo(t)
	const added, removed, restored = "a/cart.txt", "old/cart.txt", "z.txt"
	for _, name := range []string{patchDoc, removed, restored} {
		stagedWrite(t, name, "base\n")
	}
	stagedCommit(t)
	stagedWrite(t, patchDoc, "NO_EXPORT staged\n")
	stagedWrite(t, added, "new\n")
	must(t, os.Remove(removed))
	must(t, os.Remove("old"))
	must(t, os.Remove(restored))
	stagedGit(t, "add", "-A")
	files := []string{restored, removed, patchDoc, added}
	read, result := askPatch(t, patchInput{Files: files, Text: patchQuestionText})
	expectPatch(t, readPatch(t, read), patchResult{State: "answered"}, "reply")
	body, err := json.Marshal(map[string]any{
		"goal": "Check stock", "context": "Two requests for three each.", "next": "Check the combined order.",
		"files": files, "result_code": result.ResultCode,
	})
	must(t, err)
	saved, err := runHandoff(t, string(body), "save", "--here", "--patch", "--approved")
	must(t, err)
	// A new chat can compare the saved selection without the original
	// review or its capabilities. It cannot retrieve the previous verdict.
	expectPatch(t, patchInput{ResultCode: result.ResultCode}, patchResult{State: "forgotten"}, "forget")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	input := noteFilesInput(false, patchDoc, removed, added, restored)
	check := func(state, working string, want ...patchFileState) {
		t.Helper()
		v, err := runHandoff(t, input, "check", saved.Code, "--patch", "--working", "--approved")
		must(t, err)
		if v.Notice == "" || !reflect.DeepEqual(v, handoffResult{Notice: v.Notice, State: state, WorkingState: working, WorkingFiles: want}) {
			t.Fatal("unexpected working comparison or extra data")
		}
	}
	check("same_staged_changes", "same_files", patchFileState{added, "same_bytes"}, patchFileState{patchDoc, "same_bytes"},
		patchFileState{removed, "both_absent"}, patchFileState{restored, "both_absent"})
	stagedWrite(t, patchDoc, "NO_EXPORT staged\r\n")
	stagedWrite(t, restored, "")
	must(t, os.Remove(added))
	check("same_staged_changes", "different_files", patchFileState{added, "missing_local"}, patchFileState{patchDoc, "different_bytes"},
		patchFileState{removed, "both_absent"}, patchFileState{restored, "present_local"})
	// Staging another edit invalidates every working-file detail. A directory
	// at a selected path would fail a working read if it were attempted.
	stagedWrite(t, patchDoc, "new selection\n")
	stagedGit(t, "add", "--", patchDoc)
	must(t, os.Mkdir(added, 0700))
	check("changed", "")
}

func TestHandoffPatchWorkingRequiresConsent(t *testing.T) {
	in, payload := verifiedDayRequest(t)
	code := saveForNextChat(t, payload)
	for _, flags := range []string{"--patch --working", "--working --approved", "--working --patch --approved",
		"--patch --working --working --approved", "--patch --working --pin --approved"} {
		var out bytes.Buffer
		args := append([]string{"check", code}, strings.Fields(flags)...)
		if handoffCommand(t.Context(), args, stagedTrapReader{}, &out) == nil || out.Len() != 0 {
			t.Fatal("implicit working read")
		}
	}
	reject := func(input string) {
		t.Helper()
		if _, err := runHandoff(t, input, "check", code, "--patch", "--working", "--approved"); err == nil {
			t.Fatal("unavailable or unapproved input returned data")
		}
	}
	input := noteFilesInput(false, patchDoc)
	for _, bad := range []string{noteFilesInput(false, patchDoc, patchNeighbor), noteFilesInput(false, patchNeighbor), noteFilesInput(false, patchDoc, patchDoc),
		strings.Replace(input, "{", `{"revision":1,`, 1), strings.Replace(input, "{", `{"working":true,`, 1)} {
		reject(bad)
	}
	dir, err := handoffDir(false)
	must(t, err)
	rec, err := readHandoff(dir, code, time.Now().UnixMilli())
	must(t, err)
	if v, err := checkHandoffPatchWorking(t.Context(), dir, code, in.Files, rec.Expires); !errors.Is(err, errHandoffPatch) || v.State != "" {
		t.Fatal("expired note returned data")
	}
	must(t, os.Truncate(patchDoc, handoffFileLimit+1))
	reject(input)
	must(t, os.Remove(patchDoc))
	if os.Link(patchNeighbor, patchDoc) == nil {
		reject(input)
		must(t, os.Remove(patchDoc))
	}
	if os.Symlink("../"+patchNeighbor, patchDoc) == nil {
		reject(input)
		must(t, os.Remove(patchDoc))
	}
	lock := filepath.Join(dir, ".members.lock")
	must(t, os.Remove(lock))
	reject(input)
	if _, err := os.Lstat(lock); !os.IsNotExist(err) {
		t.Fatal("read recreated a missing lock")
	}
}

// Pause Git between the two working snapshots. The handoff lock must be
// available to forget or report, and a replacement must not inherit a read.
func TestHandoffPatchWorkingConcurrentChange(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell")
	}
	const pause = `#!/bin/sh
case " $* " in
 *" --raw "*)
  if [ ! -e "$0.first" ]; then : > "$0.first"
  elif [ ! -e "$0.second" ]; then : > "$0.second"
  else
    : > "$0.paused"
    while [ ! -e "$0.resume" ]; do /bin/sleep 0.01; done
  fi ;;
esac
exec "$0.real" "$@"
`
	for _, action := range []string{"replace", "restage", "report", "attachment", "forget", "busy"} {
		t.Run(action, func(t *testing.T) {
			_, payload := verifiedDayRequest(t)
			code := saveForNextChat(t, payload)
			git, err := exec.LookPath("git")
			must(t, err)
			bin := t.TempDir()
			shim := filepath.Join(bin, "git")
			must(t, os.Symlink(git, shim+".real"))
			must(t, os.WriteFile(shim, []byte(pause), 0700))
			t.Setenv("PATH", bin)
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			input := noteFilesInput(false, patchDoc)
			var buf bytes.Buffer
			done := make(chan error, 1)
			go func() {
				done <- handoffCommand(ctx, []string{"check", code, "--patch", "--working", "--approved"}, strings.NewReader(input), &buf)
			}()
			for {
				if _, err := os.Stat(shim + ".paused"); err == nil {
					break
				}
				select {
				case err := <-done:
					t.Fatal("comparison ended before Git recheck", err)
				case <-ctx.Done():
					t.Fatal("Git recheck did not start")
				case <-time.After(5 * time.Millisecond):
				}
			}
			switch action {
			case "replace":
				info, err := os.Stat(patchDoc)
				must(t, err)
				must(t, os.Rename(patchDoc, "saved-copy"))
				stagedWrite(t, patchDoc, "NO_EXPORT unstaged\n")
				must(t, os.Chtimes(patchDoc, info.ModTime(), info.ModTime()))
			case "restage":
				stagedGit(t, "add", "--", patchDoc)
			case "report":
				_, err = runHandoff(t, reportFixture, "report", code, "--approved")
			case "forget":
				_, err = runHandoff(t, "", "forget", code, "--approved")
			case "busy":
				dir, err := handoffDir(false)
				must(t, err)
				lock, err := ownerLock(ctx, dir)
				must(t, err)
				defer lock.Close()
			case "attachment":
				dir, err := handoffDir(false)
				must(t, err)
				record, err := readHandoff(dir, code, time.Now().UnixMilli())
				must(t, err)
				snapshot, ok := loadHandoffPatch(dir, code, record)
				if !ok {
					t.Fatal("expected snapshot")
				}
				snapshot.Version = hash([]byte("replacement"))
				snapshot.Digest = snapshot.digest(code, record)
				must(t, writeJSON(handoffReplyPath(dir, code), snapshot))
			}
			must(t, err)
			must(t, os.WriteFile(shim+".resume", nil, 0600))
			got := <-done
			if action == "restage" {
				must(t, got)
				var v handoffResult
				must(t, json.Unmarshal(buf.Bytes(), &v))
				if v.State != "changed" || v.WorkingState != "" || v.WorkingFiles != nil {
					t.Fatal("restaged files disclosed a comparison")
				}
				return
			}
			want := errHandoffPatch
			if action == "replace" {
				want = errPatchFile
			}
			if !errors.Is(got, want) || buf.Len() != 0 || ctx.Err() != nil {
				t.Fatal("stale comparison after concurrent change", got)
			}
		})
	}
}
