//go:build linux && !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func watchPatchWrites(t *testing.T, folders ...string) func() {
	t.Helper()
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	must(t, err)
	t.Cleanup(func() { unix.Close(fd) })
	for _, folder := range folders {
		_, err := unix.InotifyAddWatch(fd, folder, unix.IN_MODIFY|unix.IN_CREATE|unix.IN_DELETE|unix.IN_MOVED_FROM|unix.IN_MOVED_TO|unix.IN_CLOSE_WRITE)
		must(t, err)
	}
	return func() {
		t.Helper()
		var events [4096]byte
		if n, err := unix.Read(fd, events[:]); n > 0 || !errors.Is(err, unix.EAGAIN) {
			t.Fatal("unexpected write to watched folder")
		}
	}
}

func TestPatchReadScopeAndHooks(t *testing.T) {
	ask := patchFixture(t)
	selected := watchNoteFile(t, stagedObjectPath(t, ":"+patchDoc))
	neighboring := watchNoteFile(t, stagedObjectPath(t, ":"+patchNeighbor))
	work := watchNoteFile(t, patchDoc)
	// Hooks and external diff drivers must not run, even for the approved subject.
	hook := filepath.Join(t.TempDir(), "NO_EXPORT-hook")
	must(t, os.WriteFile(hook, []byte("#!/bin/sh\nprintf invoked > \"$0.ran\"\nexit 1\n"), 0700))
	stagedGit(t, "config", "diff.external", hook)
	stagedGit(t, "config", "core.fsmonitor", hook)
	t.Setenv("GIT_EXTERNAL_DIFF", hook)
	checkRepo := watchPatchWrites(t, ".", ".git", ".git/objects", "lib")
	var out bytes.Buffer
	if err := patchCommand(t.Context(), []string{"ask"}, stagedTrapReader{}, &out); err != errPatchInput {
		t.Fatal("missing consent")
	}
	selected(false)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result := askPatch(t, ask)
	selected(true)
	path, _ := patchLocation(t, read)
	checkStore := watchPatchWrites(t, filepath.Dir(path))
	inviteLine(t, result, "en", false, nil)
	checkStore()
	selected(true)
	refusePatch(t, read, "read", errPatchUnavailable)
	selected(false)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	inviteLine(t, result, "zh", true, errPatchUnavailable)
	selected(false)
	other := read
	other.Files = []string{patchNeighbor}
	expectPatch(t, other, patchResult{State: "changed"}, "read")
	selected(false)
	reply := readPatch(t, read)
	selected(true)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	inviteLine(t, result, "zh", true, errPatchUnavailable)
	selected(false)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	expectPatch(t, reply, patchResult{State: "answered"}, "reply")
	selected(true)
	refusePatch(t, result, "result", errPatchUnavailable)
	selected(false)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	expectPatch(t, result, patchResult{State: "answered", Verdict: reply.Verdict, Text: reply.Text}, "result")
	selected(true)
	expectPatch(t, patchInput{ResultCode: result.ResultCode}, patchResult{State: "forgotten"}, "forget")
	selected(false)
	neighboring(false)
	work(false)
	if _, err := os.Stat(hook + ".ran"); !os.IsNotExist(err) {
		t.Fatal("invoked repository program")
	}
	checkRepo()
}

func TestPatchCompareWorkingReadScope(t *testing.T) {
	ask := patchFixture(t)
	stagedWrite(t, patchDoc, "NO_EXPORT staged\n")
	must(t, os.Chmod(patchDoc, 0700))
	stagedGit(t, "update-index", "--chmod=+x", "--", patchDoc)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result := askPatch(t, ask)
	selected := watchNoteFile(t, patchDoc)
	neighbor := watchNoteFile(t, patchNeighbor)
	expectPatch(t, result, patchResult{State: "waiting"}, "compare")
	selected(false)
	neighbor(false)

	t.Setenv("CODEX_THREAD_ID", resumeThread)
	expectPatch(t, readPatch(t, read), patchResult{State: "answered"}, "reply")
	refusePatch(t, result, "compare", errPatchUnavailable)
	selected(false)
	neighbor(false)

	t.Setenv("CODEX_THREAD_ID", testChatID)
	other := patchInput{Files: []string{patchNeighbor}, ResultCode: result.ResultCode}
	expectPatch(t, other, patchResult{State: "changed"}, "compare")
	selected(false)
	neighbor(false)

	path, _ := patchLocation(t, read)
	checkWrites := watchPatchWrites(t, ".", "lib", ".git", ".git/objects", filepath.Dir(path))
	// A local permission change leaves the reviewed bytes intact.
	for _, mode := range []os.FileMode{0700, 0600} {
		must(t, os.Chmod(patchDoc, mode))
		expectPatch(t, result, patchResult{State: "same_files", Files: []patchFileState{{patchDoc, "same_bytes"}}}, "compare")
		selected(true)
		neighbor(false)
		checkWrites()
	}

	// Staging the same permission change invalidates the review. Start fresh
	// watches so Git's own file accesses don't count against the comparison.
	stagedGit(t, "update-index", "--chmod=-x", "--", patchDoc)
	selected = watchNoteFile(t, patchDoc)
	neighbor = watchNoteFile(t, patchNeighbor)
	expectPatch(t, result, patchResult{State: "changed"}, "compare")
	selected(false)
	neighbor(false)
}

func TestPatchRefusesRedirectedStore(t *testing.T) {
	read, result := askPatch(t, patchFixture(t))
	path, _ := patchLocation(t, read)
	dir := filepath.Dir(path)
	lock := filepath.Join(dir, ".lock")
	must(t, os.Chmod(dir, 0755))
	refusePatch(t, result, "result", errPatchStore)
	must(t, os.Chmod(dir, 0700))
	must(t, os.Chmod(path, 0644))
	refusePatch(t, result, "result", errPatchUnavailable)
	must(t, os.Chmod(path, 0600))
	must(t, os.Rename(path, path+".saved"))
	must(t, os.Symlink(path+".saved", path))
	refusePatch(t, result, "result", errPatchUnavailable)
	must(t, os.Rename(path+".saved", path))
	must(t, os.Remove(lock))
	must(t, os.Symlink(path, lock))
	refusePatch(t, result, "result", errPatchStore)
	must(t, os.Remove(lock))
	expectPatch(t, result, patchResult{State: "waiting"}, "result")
}

// Start the exact same client tests with isolated host sessions. Each child
// gets the same approved selector via stdin. Only one reviewer may claim it.
func TestPatchCompetingReviewers(t *testing.T) {
	const helper = "PEERFINCH_TEST_PATCH_CHILD"
	if os.Getenv(helper) == "1" {
		var out bytes.Buffer
		err := patchCommand(t.Context(), []string{"read", "--approved"}, os.Stdin, &out)
		if err == errPatchUnavailable && out.Len() == 0 {
			fmt.Println("refused")
			return
		}
		must(t, err)
		var r patchResult
		must(t, json.Unmarshal(out.Bytes(), &r))
		if r.State != "match" || !validPatchCode(r.AnswerCode, "PFA-") {
			t.Fatal("invalid claim")
		}
		fmt.Println("claimed")
		return
	}
	read, _ := askPatch(t, patchFixture(t))
	data, err := json.Marshal(read)
	must(t, err)
	exe, err := os.Executable()
	must(t, err)
	reviewers := []string{testChatID, resumeThread}
	var cmds [2]*exec.Cmd
	var outputs [2]bytes.Buffer
	for i, id := range reviewers {
		c := exec.CommandContext(t.Context(), exe, "-test.run=^TestPatchCompetingReviewers$")
		c.Env = append(os.Environ(), helper+"=1", "CODEX_THREAD_ID="+id)
		c.Stdin, c.Stdout = bytes.NewReader(data), &outputs[i]
		must(t, c.Start())
		cmds[i] = c
	}
	count := 0
	for i, c := range cmds {
		must(t, c.Wait())
		if bytes.Contains(outputs[i].Bytes(), []byte("claimed\n")) {
			count++
		} else if !bytes.Contains(outputs[i].Bytes(), []byte("refused\n")) {
			t.Fatal("missing reviewer decision")
		}
	}
	if count != 1 {
		t.Fatal("expected exactly one reviewer")
	}
}

// A pending replacement is metadata to B until a newly approved exact read.
// Observe the staged blob directly, even if a command returns no output.
func TestPatchReplacePendingReadScope(t *testing.T) {
	a, b, old, expiry := patchOpened(t)
	stagePatchFix(t, "fixed")
	stagedWrite(t, patchDoc, "private working file\n")
	selected := watchNoteFile(t, stagedObjectPath(t, ":"+patchDoc))
	neighbor := watchNoteFile(t, stagedObjectPath(t, ":"+patchNeighbor))
	working := watchNoteFile(t, patchDoc)
	expectPatch(t, patchReplacement(a, 2), patchResult{State: "waiting", Round: 2, ExpiresAt: expiry}, "recheck", "--replace-pending")
	selected(true) // A verified the staged version.
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	expectPatchKnown(t, b, 2, false, false, expiry)
	refusePatch(t, b, "read", errPatchRound)
	refusePatch(t, old, "reply", errPatchRound)
	b.Round = 2
	var out bytes.Buffer
	if patchCommand(t.Context(), []string{"read"}, stagedTrapReader{}, &out) != errPatchInput || out.Len() != 0 {
		t.Fatal("a replacement obtained consent from a prior round")
	}
	selected(false)
	readPatchFix(t, b)
	selected(true)
	neighbor(false)
	working(false)
}
