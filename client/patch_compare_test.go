//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPatchCompareConsent(t *testing.T) {
	useHome(t)
	var out bytes.Buffer
	for _, flags := range []string{"compare", "compare --approved --approved", "compare --wait 1 --approved",
		"compare --share-paths --approved", "compare PFR-private --approved"} {
		if err := patchCommand(t.Context(), strings.Fields(flags), stagedTrapReader{}, &out); err != errPatchInput || out.Len() != 0 {
			t.Fatal("invalid arguments consumed stdin or returned data")
		}
	}
	code := "PFR-" + randomID()
	for _, body := range []string{
		`{"result_code":"` + code + `"}`,
		`{"files":["a"],"result_code":"` + code + `","text":""}`,
		`{"files":["a"],"files":["b"],"result_code":"` + code + `"}`,
		`{"files":["a"],"result_code":"` + patchReviewCode(code) + `"}`,
		`{"files":["a"],"result_code":"` + patchAnswerCode(patchReviewCode(code)) + `"}`,
		`{"files":["../a"],"result_code":"` + code + `"}`,
	} {
		if err := patchCommand(t.Context(), []string{"compare", "--approved"}, strings.NewReader(body), &out); err != errPatchInput || out.Len() != 0 {
			t.Fatal("accepted invalid selection, code or extra fields")
		}
	}
	for _, name := range []string{code + ".go", "test/12345678-1234-1234-1234-123456789abc.json", strings.Repeat("1", 40)} {
		body := `{"files":["` + name + `"],"result_code":"` + code + `"}`
		err := patchCommand(t.Context(), []string{"compare", "--approved"}, strings.NewReader(body), &out)
		if err != errPatchCompareName || strings.Contains(err.Error(), name) || out.Len() > 0 {
			t.Fatal("sensitive filename should produce a fixed explanation without data")
		}
	}
}

func TestPatchCompareWholeFiles(t *testing.T) {
	newStagedRepo(t)
	const added, deleted, restored = "a/added.txt", "removed/old.txt", "z.txt"
	const contextLines = "far away\n1\n2\n3\n4\n5\n6\n7\n"
	const after = contextLines + "NO_EXPORT staged\n"
	stagedWrite(t, patchDoc, contextLines+"base\n")
	stagedWrite(t, deleted, "removed\n")
	stagedWrite(t, restored, "old\n")
	stagedCommit(t)
	stagedWrite(t, patchDoc, after)
	stagedWrite(t, added, "NO_EXPORT addition")
	must(t, os.Remove(deleted))
	must(t, os.Remove("removed"))
	must(t, os.Remove(restored))
	stagedGit(t, "add", "-A")
	ask := patchInput{Files: []string{restored, patchDoc, deleted, added}, Text: patchQuestionText}
	read, result := askPatch(t, ask)
	reply := readPatch(t, read)
	reply.Verdict, reply.Text = "unverified", patchGap
	expectPatch(t, reply, patchResult{State: "answered"}, "reply")
	result.Files = []string{added, deleted, patchDoc, restored}
	path, _ := patchLocation(t, read)
	before, err := os.ReadFile(path)
	must(t, err)
	check := func(state, a, m, d string) {
		t.Helper()
		expectPatch(t, result, patchResult{State: state, Files: []patchFileState{
			{added, a}, {patchDoc, m}, {deleted, "both_absent"}, {restored, d},
		}}, "compare")
	}
	check("same_files", "same_bytes", "same_bytes", "both_absent")
	// A same-size edit outside the reviewed hunk still changes the file.
	info, err := os.Stat(patchDoc)
	must(t, err)
	stagedWrite(t, patchDoc, strings.Replace(after, "far", "FAR", 1))
	must(t, os.Chtimes(patchDoc, info.ModTime(), info.ModTime()))
	must(t, os.Remove(added))
	stagedWrite(t, restored, "")
	check("different_files", "missing_local", "different_bytes", "present_local")
	// A filter, line-ending conversion or invalid UTF-8 must not alter the comparison.
	stagedGit(t, "config", "core.autocrlf", "true")
	stagedWrite(t, patchDoc, strings.ReplaceAll(after, "\n", "\r\n"))
	stagedWrite(t, added, "\x00\xff")
	check("different_files", "different_bytes", "different_bytes", "present_local")
	expectPatch(t, result, patchResult{State: "answered", Verdict: reply.Verdict, Text: reply.Text}, "result")
	current, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(before, current) {
		t.Fatal("comparison changed the review")
	}
}

func TestPatchCompareGatesWorkingFiles(t *testing.T) {
	ask := patchFixture(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result := askPatch(t, ask)
	// A directory at the selected path would be rejected if inspected.
	must(t, os.Remove(patchDoc))
	must(t, os.Mkdir(patchDoc, 0700))
	expectPatch(t, result, patchResult{State: "waiting"}, "compare")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	reply := readPatch(t, read)
	expectPatch(t, reply, patchResult{State: "answered"}, "reply")
	refusePatch(t, result, "compare", errPatchUnavailable)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	other := patchInput{Files: []string{patchNeighbor}, ResultCode: result.ResultCode}
	expectPatch(t, other, patchResult{State: "changed"}, "compare")
	refusePatch(t, result, "compare", errPatchFile)
	stagedGit(t, "reset", "-q", "HEAD", "--", patchDoc)
	expectPatch(t, result, patchResult{State: "changed"}, "compare")
	expectPatch(t, patchInput{ResultCode: result.ResultCode}, patchResult{State: "forgotten"}, "forget")
	refusePatch(t, result, "compare", errPatchUnavailable)
}

func TestPatchCompareUnsafeSelection(t *testing.T) {
	ask := patchFixture(t)
	ask.Files = append(ask.Files, patchNeighbor)
	read, result := askPatch(t, ask)
	expectPatch(t, readPatch(t, read), patchResult{State: "answered"}, "reply")
	must(t, os.Truncate(patchNeighbor, handoffFileLimit+1))
	refusePatch(t, result, "compare", errPatchFile)
	must(t, os.Remove(patchNeighbor))
	if os.Link(patchDoc, patchNeighbor) == nil {
		refusePatch(t, result, "compare", errPatchFile)
		must(t, os.Remove(patchNeighbor))
	}
	if os.Symlink("missing", patchNeighbor) == nil {
		refusePatch(t, result, "compare", errPatchFile)
		must(t, os.Remove(patchNeighbor))
	}
	// An unexpected parent file is never evidence of an absent child.
	must(t, os.Rename("lib", "saved"))
	stagedWrite(t, "lib", "NO_EXPORT not a directory")
	refusePatch(t, result, "compare", errPatchFile)
	must(t, os.Remove("lib"))
	if os.Symlink("saved", "lib") == nil {
		refusePatch(t, result, "compare", errPatchFile)
	}
	path, _ := patchLocation(t, read)
	lock := filepath.Join(filepath.Dir(path), ".lock")
	must(t, os.Remove(lock))
	refusePatch(t, result, "compare", errPatchStore)
	if _, err := os.Lstat(lock); !os.IsNotExist(err) {
		t.Fatal("comparison recreated a missing lock")
	}
}

func TestPatchCompareDigestIsPrivate(t *testing.T) {
	ask := patchFixture(t)
	changes, err := patchChanges(t.Context(), ask.Files)
	must(t, err)
	digest := hash([]byte("NO_EXPORT staged\n"))
	if changes[0].afterSHA256 != digest {
		t.Fatal("missing private digest of pinned bytes")
	}
	raw, err := json.Marshal(changes)
	must(t, err)
	version := stagedVersion(changes)
	changes[0].afterSHA256 = ""
	if bytes.Contains(raw, []byte(digest)) || stagedVersion(changes) != version {
		t.Fatal("comparison changed the published hunks or existing version identity")
	}
}

func TestPatchCompareDuringRecheck(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell")
	}
	// Two raw metadata reads bracket the first staged capture. Pause at the
	// next one, after the first working snapshot, without timing a file read.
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
	for _, change := range []string{"edit", "restage", "record", "forget"} {
		t.Run(change, func(t *testing.T) {
			read, result := askPatch(t, patchFixture(t))
			expectPatch(t, readPatch(t, read), patchResult{State: "answered"}, "reply")
			git, err := exec.LookPath("git")
			must(t, err)
			bin := t.TempDir()
			shim := filepath.Join(bin, "git")
			must(t, os.Symlink(git, shim+".real"))
			must(t, os.WriteFile(shim, []byte(pause), 0700))
			t.Setenv("PATH", bin)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			pending := asyncPatch(ctx, result, "compare")
			for {
				if _, err := os.Stat(shim + ".paused"); err == nil {
					break
				}
				select {
				case <-pending:
					t.Fatal("comparison ended before checking Git again")
				case <-ctx.Done():
					t.Fatal("timed out waiting for Git recheck")
				case <-time.After(5 * time.Millisecond):
				}
			}
			var want error
			var state string
			switch change {
			case "edit":
				stagedWrite(t, patchDoc, "new working bytes\n")
				want = errPatchFile
			case "restage":
				stagedGit(t, "add", "--", patchDoc)
				state = "changed"
			case "record":
				// Even a replacement that passes all individual record checks
				// must not finish a comparison started for a different answer.
				path, key := patchLocation(t, read)
				var record patchRecord
				must(t, exchangeRecord(path, handoffLimit, &record))
				record.Text = "A different answer."
				record.Digest = record.digest(key)
				must(t, writeJSON(path, record))
				want = errPatchUnavailable
			case "forget":
				_, err := invokePatch(ctx, patchInput{ResultCode: result.ResultCode}, "forget")
				must(t, err)
				want = errPatchUnavailable
			}
			must(t, os.WriteFile(shim+".resume", nil, 0600))
			got := <-pending
			if got.err != want || got.result.State != state || len(got.result.Files) != 0 {
				t.Fatal("comparison disclosed details after a concurrent change")
			}
		})
	}
}
