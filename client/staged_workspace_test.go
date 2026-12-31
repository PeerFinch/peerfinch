//go:build !devicecheck

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadStagedLinkedWorktree(t *testing.T) {
	testReadStagedLinkedWorktree(t, t.TempDir())
}

func TestReadStagedLinkedWorktreeAliasedParent(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("Windows symlinks may require elevated permissions")
	}
	root := t.TempDir()
	target := filepath.Join(root, "physical", "extra", "tmp")
	must(t, os.MkdirAll(target, 0700))
	alias := filepath.Join(root, "tmp")
	must(t, os.Symlink(target, alias))
	testReadStagedLinkedWorktree(t, alias)
}

func testReadStagedLinkedWorktree(t *testing.T, parent string) {
	t.Helper()
	newStagedRepo(t)
	const name = "cart.go"
	stagedWrite(t, name, "old\n")
	stagedCommit(t)
	stagedWrite(t, name, "PRIVATE_OTHER_WORKTREE\n")
	stagedGit(t, "add", "--", name)
	linked := filepath.Join(parent, "checkout 2")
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
	// Git resolves the relative marker from the directory on disk. TempDir
	// may use a shorter alias, such as /var for /private/var on macOS.
	base, err := filepath.EvalSymlinks(linked)
	must(t, err)
	admin := filepath.FromSlash(dir)
	if !filepath.IsAbs(admin) {
		admin = filepath.Join(base, admin)
	}
	admin, err = filepath.EvalSymlinks(admin)
	must(t, err)
	rel, err := filepath.Rel(base, admin)
	must(t, err)
	must(t, os.WriteFile(".git", []byte("gitdir: "+filepath.ToSlash(rel)+"\n"), 0600))
	if stagedGit(t, "show", ":"+name) != "retry" {
		t.Fatal("Git cannot read this worktree's selected change through the relative marker")
	}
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
