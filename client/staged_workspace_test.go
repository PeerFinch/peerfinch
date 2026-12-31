//go:build !devicecheck

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadStagedLinkedWorktree(t *testing.T) {
	newStagedRepo(t)
	const name = "cart.go"
	stagedWrite(t, name, "old\n")
	stagedCommit(t)
	stagedWrite(t, name, "PRIVATE_OTHER_WORKTREE\n")
	stagedGit(t, "add", "--", name)
	linked := filepath.Join(t.TempDir(), "checkout 2")
	stagedGit(t, "worktree", "add", "--detach", "-q", linked, "HEAD")
	t.Chdir(linked)
	// There is no staged change in this worktree yet.
	rejectStaged(t, name)
	stagedWrite(t, name, "retry\n")
	stagedGit(t, "add", "--", name)
	stagedWrite(t, name, "unrelated\n")
	changes, err := readStagedChanges(t.Context(), []string{name})
	must(t, err)
	if len(changes) != 1 || changes[0].Patch != "@@ -1 +1 @@\n-old\n+retry\n" {
		t.Fatal("read a different checkout or the wrong index")
	}
	marker, err := os.ReadFile(".git")
	must(t, err)
	// Pasting a worktree pointer into a different folder cannot grant access.
	fake := t.TempDir()
	t.Chdir(fake)
	must(t, os.WriteFile(".git", marker, 0600))
	rejectStaged(t, name)
	// A relative link that really does point back here is accepted too.
	t.Chdir(linked)
	dir := strings.TrimSpace(strings.TrimPrefix(string(marker), "gitdir: "))
	rel, err := filepath.Rel(linked, filepath.FromSlash(dir))
	must(t, err)
	must(t, os.WriteFile(".git", []byte("gitdir: "+filepath.ToSlash(rel)+"\n"), 0600))
	again, err := readStagedChanges(t.Context(), []string{name})
	must(t, err)
	if stagedVersion(again) != stagedVersion(changes) {
		t.Fatal("same worktree should give an identical version")
	}
}

func TestReadStagedRootOnly(t *testing.T) {
	newStagedRepo(t)
	stagedWrite(t, "src/calc", "total\n")
	stagedGit(t, "add", "src/calc")
	t.Chdir("src")
	rejectStaged(t, "calc")
}
