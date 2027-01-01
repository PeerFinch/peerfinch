//go:build linux && !devicecheck

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Observe opens as well as command output. An omitted working_state alone
// would not demonstrate that the working files stayed closed.
func TestHandoffPatchWorkingReadScope(t *testing.T) {
	_, payload := verifiedDayRequest(t)
	code := saveForNextChat(t, payload)
	input := noteFilesInput(false, patchDoc)
	selected := watchNoteFile(t, patchDoc)
	neighbor := watchNoteFile(t, patchNeighbor)
	old, err := runHandoff(t, input, "check", code, "--patch", "--approved")
	must(t, err)
	if old.State != "same_staged_changes" || old.WorkingState != "" || old.WorkingFiles != nil {
		t.Fatal("staged-only check returned a working comparison")
	}
	selected(false)
	neighbor(false)
	dir, err := handoffDir(false)
	must(t, err)
	noWrites := watchPatchWrites(t, dir, ".", "lib", ".git", ".git/objects")
	check := func(body string) (handoffResult, error) {
		t.Helper()
		return runHandoff(t, body, "check", code, "--patch", "--working", "--approved")
	}
	if _, err := check(noteFilesInput(false, patchNeighbor)); err == nil {
		t.Fatal("substituted a different file")
	}
	selected(false)
	neighbor(false)
	v, err := check(input)
	must(t, err)
	if v.WorkingState != "different_files" || len(v.WorkingFiles) != 1 || v.WorkingFiles[0] != (patchFileState{patchDoc, "different_bytes"}) {
		t.Fatal("missed the unstaged edit")
	}
	selected(true)
	neighbor(false)
	noWrites()

	// Git may refresh other index entries during add. Observe only the check.
	stagedGit(t, "add", "--", patchDoc)
	selected = watchNoteFile(t, patchDoc)
	neighbor = watchNoteFile(t, patchNeighbor)
	v, err = check(input)
	must(t, err)
	if v.State != "changed" || v.WorkingState != "" || v.WorkingFiles != nil {
		t.Fatal("stale selection disclosed disk details")
	}
	selected(false)
	neighbor(false)

	other := t.TempDir()
	must(t, os.Mkdir(filepath.Join(other, "lib"), 0700))
	must(t, os.WriteFile(filepath.Join(other, patchDoc), []byte("NO_EXPORT staged\n"), 0600))
	otherRead := watchNoteFile(t, filepath.Join(other, patchDoc))
	t.Chdir(other)
	if _, err := check(input); err == nil {
		t.Fatal("checked a different folder")
	}
	otherRead(false)
}
