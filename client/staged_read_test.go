//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Each fixture uses a real, unrelated Git repository without the host's
// templates, hooks, identity, configuration, object store or transport.
func newStagedRepo(t *testing.T) {
	t.Helper()
	useHome(t)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(strings.ToUpper(key), "GIT_") {
			t.Setenv(key, "")
			must(t, os.Unsetenv(key))
		}
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_ATTR_NOSYSTEM", "1")
	t.Setenv("GIT_ALLOW_PROTOCOL", "")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("LC_ALL", "C")
	root := filepath.Join(t.TempDir(), "NO_EXPORT repository")
	must(t, os.Mkdir(root, 0700))
	t.Chdir(root)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required for staged review tests")
	}
	stagedGit(t, "init", "-q", "--template=")
}

func stagedGit(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture git %s: %v", args[0], err)
	}
	return strings.TrimSpace(string(out))
}

func stagedWrite(t *testing.T, name, body string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(name), 0700))
	must(t, os.WriteFile(name, []byte(body), 0600))
}

func stagedCommit(t *testing.T) {
	t.Helper()
	stagedGit(t, "add", "-A")
	stagedGit(t, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "baseline")
}

func stagedObjectPath(t *testing.T, revision string) string {
	t.Helper()
	oid := stagedGit(t, "rev-parse", "--verify", revision)
	return filepath.Join(".git", "objects", oid[:2], oid[2:])
}

func rejectStaged(t *testing.T, files ...string) {
	t.Helper()
	got, err := readStagedChanges(t.Context(), files)
	if err == nil || len(got) != 0 {
		t.Fatal("expected rejection with no partial changes")
	}
	if strings.Contains(err.Error(), "NO_EXPORT") {
		t.Fatal("error exposed a private path or file contents")
	}
}

func TestReadStagedChanges(t *testing.T) {
	newStagedRepo(t)
	const edit, add, deleted, last = "lib/草稿 [1].go", "docs/new file.txt", "docs/old file.txt", "other/old file.txt"
	const prefix = "// NO_EXPORT distant line\nfunc safe() {\n1\n2\n3\n4\n5\n6\n7\n"
	stagedWrite(t, edit, prefix+"before\n")
	stagedWrite(t, deleted, "removed\n")
	stagedWrite(t, last, "previous\n")
	stagedCommit(t)
	stagedWrite(t, edit, prefix+"修改\n")
	stagedWrite(t, add, "added\n")
	stagedWrite(t, last, "current\n")
	must(t, os.Remove(deleted))
	stagedGit(t, "add", "-A")
	files := []string{edit, add, deleted, last}
	first, err := readStagedChanges(t.Context(), files)
	must(t, err)
	want := map[string][]string{
		edit: {"M", "-before", "+修改"}, add: {"A", "+added"},
		deleted: {"D", "-removed"}, last: {"M", "-previous", "+current"},
	}
	for _, change := range first {
		spec, ok := want[change.Path]
		if !ok || change.Status != spec[0] || !strings.Contains(change.Patch, "@@") ||
			strings.Contains(change.Patch, "NO_EXPORT") {
			t.Fatal("wrong file, status, or hunk scope")
		}
		for _, line := range spec[1:] {
			if !strings.Contains(change.Patch, line) {
				t.Fatalf("missing %s hunk line", change.Status)
			}
		}
		delete(want, change.Path)
	}
	if len(want) != 0 {
		t.Fatal("partial selection")
	}

	// A similarly named path would also match a bracket expression.
	stagedWrite(t, "lib/草稿 1.go", "NO_EXPORT sibling\n")
	for n := range 200 {
		stagedWrite(t, fmt.Sprintf("unrelated/%03d.txt", n), "NO_EXPORT unrelated\n")
	}
	stagedGit(t, "add", "-A")
	stagedWrite(t, edit, "NO_EXPORT unstaged edit\n")
	stagedWrite(t, deleted, "NO_EXPORT unstaged recreation\n")
	must(t, os.Remove(add))
	index := filepath.Join(".git", "index")
	before, err := os.ReadFile(index)
	must(t, err)
	second, err := readStagedChanges(t.Context(), []string{last, deleted, add, edit})
	must(t, err)
	after, err := os.ReadFile(index)
	must(t, err)
	if !reflect.DeepEqual(first, second) || stagedVersion(first) != stagedVersion(second) || !bytes.Equal(before, after) {
		t.Fatal("selection order, unrelated files or working edits changed the evidence, or the reader changed the index")
	}
	stagedWrite(t, edit, prefix+"restaged\n")
	stagedGit(t, "add", "-A", "--", "lib")
	updated, err := readStagedChanges(t.Context(), files)
	must(t, err)
	if stagedVersion(first) == stagedVersion(updated) {
		t.Fatal("staging a selected change reused the old evidence")
	}
}

func TestReadStagedExactSelection(t *testing.T) {
	newStagedRepo(t)
	const one, two = "src/NO_EXPORT_one.txt", "src/NO_EXPORT_two.txt"
	stagedWrite(t, one, "before\n")
	stagedWrite(t, two, "before\n")
	stagedCommit(t)
	stagedWrite(t, one, "staged\n")
	stagedWrite(t, two, "working copy only\n")
	stagedWrite(t, ".hidden/NO_EXPORT_x", "hidden\n")
	stagedWrite(t, "NO_EXPORT_credentials.json", "sensitive\n")
	stagedGit(t, "add", "--", one, ".hidden/NO_EXPORT_x", "NO_EXPORT_credentials.json")
	got, err := readStagedChanges(t.Context(), []string{one})
	must(t, err)
	if len(got) != 1 || got[0].Path != one {
		t.Fatal("single approved change unavailable")
	}
	// Git diff succeeds, with the same bytes, for one alone and one plus two.
	rejectStaged(t, one, two)
	rejectStaged(t, two, one)
	rejectStaged(t, one, "NO_EXPORT_missing.txt")
	rejectStaged(t, one, one)
	rejectStaged(t)
	absolute, err := filepath.Abs(one)
	must(t, err)
	for _, name := range []string{"", "src", absolute, "./" + one, "src/../" + one, "../" + one,
		".hidden/NO_EXPORT_x", "NO_EXPORT_credentials.json", "src/NO_EXPORT_\n.txt", "src/NO_EXPORT_\xff"} {
		rejectStaged(t, name)
	}
	paths := []string{one, two, "NO_EXPORT_3", "NO_EXPORT_4", "NO_EXPORT_5"}
	for _, name := range paths[2:] {
		stagedWrite(t, name, "staged\n")
	}
	stagedGit(t, "add", "-A")
	rejectStaged(t, paths...)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if changes, err := readStagedChanges(ctx, []string{one}); err == nil || len(changes) != 0 {
		t.Fatal("returned evidence after cancellation")
	}
}

// Both requested paths are regular files in the working tree. A literal
// pathspec still matches an unapproved descendant on one side of the diff.
func stagedDirectorySwap(t *testing.T, inHead bool) ([]string, string) {
	t.Helper()
	newStagedRepo(t)
	const path, other = "src/NO_EXPORT_item", "NO_EXPORT_other.txt"
	const child = path + "/NO_EXPORT_child.txt"
	create := func(directory bool) {
		if directory {
			stagedWrite(t, child, "NO_EXPORT child contents\n")
		} else {
			stagedWrite(t, path, "approved\n")
		}
	}
	remove := func(directory bool) {
		if directory {
			must(t, os.Remove(child))
		}
		must(t, os.Remove(path))
	}
	create(inHead)
	stagedWrite(t, other, "before\n")
	stagedCommit(t)
	remove(inHead)
	create(!inHead)
	stagedWrite(t, other, "after\n")
	stagedGit(t, "add", "-A")
	revision := "HEAD:" + child
	if !inHead {
		remove(true)
		create(false)
		revision = ":" + child
	}
	return []string{other, path}, stagedObjectPath(t, revision)
}

func TestReadStagedDirectorySwap(t *testing.T) {
	for _, head := range []bool{true, false} {
		t.Run(fmt.Sprintf("directoryInHead=%t", head), func(t *testing.T) {
			files, _ := stagedDirectorySwap(t, head)
			rejectStaged(t, files...)
		})
	}
}

func TestReadStagedUnsupportedChanges(t *testing.T) {
	newStagedRepo(t)
	const mode, empty, deleted = "NO_EXPORT_mode", "NO_EXPORT_empty", "NO_EXPORT_deleted"
	stagedWrite(t, mode, "before\n")
	stagedWrite(t, deleted, "")
	stagedCommit(t)
	must(t, os.Remove(deleted))
	stagedWrite(t, empty, "")
	stagedWrite(t, "NO_EXPORT_binary", "a\x00b\n")
	stagedWrite(t, "NO_EXPORT_invalid", "a\xffb\n")
	stagedWrite(t, "NO_EXPORT_good", "approved\n")
	stagedWrite(t, "NO_EXPORT_missing", "object will be removed\n")
	stagedGit(t, "add", "-A")
	stagedGit(t, "update-index", "--chmod=+x", mode)
	stagedGit(t, "update-index", "--add", "--cacheinfo", "120000,"+stagedGit(t, "rev-parse", "HEAD:"+mode)+",NO_EXPORT_link")
	stagedGit(t, "update-index", "--add", "--cacheinfo", "160000,"+stagedGit(t, "rev-parse", "HEAD")+",NO_EXPORT_submodule")
	for _, name := range []string{mode, empty, deleted, "NO_EXPORT_binary", "NO_EXPORT_invalid", "NO_EXPORT_link", "NO_EXPORT_submodule"} {
		t.Run(strings.TrimPrefix(name, "NO_EXPORT_"), func(t *testing.T) {
			rejectStaged(t, "NO_EXPORT_good", name)
		})
	}
	must(t, os.Remove(stagedObjectPath(t, ":NO_EXPORT_missing")))
	rejectStaged(t, "NO_EXPORT_missing")
}

func TestReadStagedWholeText(t *testing.T) {
	newStagedRepo(t)
	// In the "both" case the malformed byte is unchanged, far from the
	// hunk and its heading. Validating only the patch would miss it.
	const contextLines = "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\n"
	cases := []struct{ name, before, after string }{
		{"old", "\xff", "valid"}, {"new", "valid", "\xff"}, {"both", "\xff", "\xff"},
		{"escape", "\x1b", "\x1b"},
	}
	for _, tc := range cases {
		stagedWrite(t, "NO_EXPORT_"+tc.name, tc.before+"\n"+contextLines+"before\n")
	}
	stagedCommit(t)
	for _, tc := range cases {
		stagedWrite(t, "NO_EXPORT_"+tc.name, tc.after+"\n"+contextLines+"after\n")
	}
	stagedGit(t, "add", "-A")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rejectStaged(t, "NO_EXPORT_"+tc.name)
		})
	}
}

func TestReadStagedPatchLimitAndNewline(t *testing.T) {
	newStagedRepo(t)
	const old, added = "NO_EXPORT_old", "NO_EXPORT_added"
	stagedWrite(t, old, "last old line")
	stagedCommit(t)
	must(t, os.Remove(old))
	stagedWrite(t, added, "first\nlast new line")
	stagedGit(t, "add", "-A")
	got, err := readStagedChanges(t.Context(), []string{old, added})
	must(t, err)
	if len(got) != 2 {
		t.Fatal("missing addition or deletion")
	}
	size := 0
	for _, change := range got {
		line := map[string]string{"A": "+first\n+last new line", "D": "-last old line"}[change.Status]
		if line == "" || !strings.HasSuffix(change.Patch, line+"\n\\ No newline at end of file\n") {
			t.Fatal("last line was dropped or gained a newline")
		}
		size += len(change.Patch)
	}
	// Padding the first line does not change either hunk's line count.
	const limit = 128 << 10
	padded := strings.Repeat("x", limit-size) + "first\nlast new line"
	stagedWrite(t, added, padded)
	stagedGit(t, "add", "--", added)
	got, err = readStagedChanges(t.Context(), []string{old, added})
	must(t, err)
	if len(got) != 2 || len(got[0].Patch)+len(got[1].Patch) != limit {
		t.Fatal("patch was truncated at the limit")
	}
	stagedWrite(t, added, "x"+padded)
	stagedGit(t, "add", "--", added)
	_, err = readStagedChanges(t.Context(), []string{added})
	must(t, err)
	rejectStaged(t, old, added)
}

func TestReadStagedPrivateDiagnostic(t *testing.T) {
	newStagedRepo(t)
	const name = "NO_EXPORT_script.sh"
	stagedWrite(t, name, "before\n")
	stagedCommit(t)
	stagedWrite(t, name, "after\n")
	stagedGit(t, "add", "--", name)
	// A malformed local config makes Git include the absolute repo path in
	// its diagnostic. Prove the fixture emits the marker without logging it.
	stagedWrite(t, ".git/config", "[broken\n")
	dir, err := filepath.Abs(".git")
	must(t, err)
	cmd := exec.CommandContext(t.Context(), "git", "--git-dir="+dir, "diff", "--cached", "--", name)
	cmd.Dir = t.TempDir()
	out, err := cmd.CombinedOutput()
	if err == nil || !bytes.Contains(out, []byte("NO_EXPORT")) {
		t.Fatal("expected Git diagnostic containing the local repository name")
	}
	rejectStaged(t, name)
}
