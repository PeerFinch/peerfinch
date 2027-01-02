//go:build !devicecheck

package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const branchReadMain = "refs/heads/main"

func branchReadRepo(t *testing.T) {
	t.Helper()
	newStagedRepo(t)
	// A detached Git maintenance job can remove its lock during a full checkout snapshot.
	stagedGit(t, "config", "maintenance.auto", "false")
	stagedGit(t, "symbolic-ref", "HEAD", branchReadMain)
	stagedGit(t, "config", "user.name", "Fixture")
	stagedGit(t, "config", "user.email", "fixture@example.invalid")
}

func branchReadFixture(t *testing.T) {
	t.Helper()
	branchReadRepo(t)
	stagedWrite(t, "file", "before\n")
	stagedWrite(t, "same", "unchanged\n")
	stagedCommit(t)
	stagedGit(t, "checkout", "-qb", "topic/nested")
	stagedWrite(t, "file", "after\n")
	stagedCommit(t)
}

func branchReadOK(t *testing.T, base string, files ...string) ([]stagedChange, string) {
	t.Helper()
	list, version, err := readBranchChanges(t.Context(), files, base)
	must(t, err)
	if len(list) != len(files) || !validHash.MatchString(version) || version == stagedVersion(list) {
		t.Fatal("incomplete or unversioned branch selection")
	}
	return list, version
}

func branchReadReject(t *testing.T, base string, files ...string) {
	t.Helper()
	got, version, err := readBranchChanges(t.Context(), files, base)
	if err == nil || got != nil || version != "" || strings.Contains(err.Error(), "NO_EXPORT") {
		t.Fatal("expected rejection without partial changes or private information")
	}
}

func TestBranchReadBase(t *testing.T) {
	for _, ref := range []string{branchReadMain, "refs/heads/release/v1.2-rc_3", "refs/heads/功能/示例", "refs/remotes/origin/main", "refs/remotes/up-stream/release/nested"} {
		if !validBranchBase(ref) {
			t.Fatalf("rejected local ref %q", ref)
		}
	}
	for _, ref := range []string{"", "main", "HEAD", "origin/main", "refs/tags/v1", "refs/remotes/origin",
		"refs/heads/", "refs/remotes//main", "refs/remotes/origin/HEAD", "refs/heads/HEAD", "refs/heads/-main",
		"refs/heads/main/", "refs/heads/.main", "refs/heads/main.lock", "refs/heads/a./b", "refs/heads/a..b",
		"refs/heads/a//b", "refs/heads/../b", "refs/heads/main~2", "refs/heads/main^", "refs/heads/main@{1}",
		"refs/heads/m*", "refs/heads/main:foo", "refs/heads/main\n", "refs/heads/x y", "refs/heads/a\\b",
		"https://example.invalid/a", "refs/remotes/https://example.invalid/a", "git@example.invalid:main",
		strings.Repeat("a", 40), "refs/heads/" + strings.Repeat("F", 64), "refs/heads/" + strings.Repeat("x", 512)} {
		if validBranchBase(ref) {
			t.Errorf("accepted %q", ref)
		}
	}
}

// Include the index, objects, refs, logs and working files in the comparison.
func branchReadCheckout(t *testing.T) map[string]string {
	t.Helper()
	result := make(map[string]string)
	must(t, filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		result[path] = hash(data)
		return err
	}))
	return result
}

func TestBranchReadDivergenceAndIndex(t *testing.T) {
	branchReadRepo(t)
	const edit, add, del, last = "src/文 [1].go", "docs/new file", "docs/old file", "last"
	const prefix = "func NO_EXPORT() {\n1\n2\n3\n4\n5\n6\n7\n"
	stagedWrite(t, edit, prefix+"before\n")
	stagedWrite(t, del, "deleted\n")
	stagedWrite(t, last, "previous\n")
	stagedCommit(t)
	stagedGit(t, "branch", "topic/NO_EXPORT")
	stagedWrite(t, edit, "NO_EXPORT upstream only\n")
	stagedCommit(t)
	stagedGit(t, "checkout", "-q", "topic/NO_EXPORT")
	stagedWrite(t, edit, prefix+"after\n")
	stagedWrite(t, add, "added\n")
	stagedWrite(t, "src/文 1.go", "NO_EXPORT neighboring file\n")
	must(t, os.Remove(del))
	stagedCommit(t)
	stagedWrite(t, last, "current\n")
	stagedCommit(t)
	files := []string{last, edit, add, del}
	before := branchReadCheckout(t)
	first, version := branchReadOK(t, branchReadMain, files...)
	if !reflect.DeepEqual(before, branchReadCheckout(t)) {
		t.Fatal("reader modified checkout")
	}
	patches := map[string]string{edit: "-before\n+after\n", add: "+added\n", del: "-deleted\n", last: "-previous\n+current\n"}
	for _, c := range first {
		if patch := patches[c.Path]; patch == "" || !strings.HasSuffix(c.Patch, patch) || c.nearbyHunks != "" {
			t.Fatal("wrong branch changes or expanded context")
		}
		delete(patches, c.Path)
	}
	raw, err := json.Marshal(first)
	must(t, err)
	if strings.Contains(string(raw), "NO_EXPORT") || strings.Contains(string(raw), stagedGit(t, "rev-parse", "HEAD")) {
		t.Fatal("exposed an unselected file, distant line, branch or commit")
	}
	stagedWrite(t, edit, "NO_EXPORT index\n")
	stagedWrite(t, del, "NO_EXPORT staged recreation\n")
	stagedWrite(t, ".gitattributes", "*.go -diff\n")
	stagedGit(t, "add", "-A")
	stagedWrite(t, edit, "NO_EXPORT working tree\n")
	must(t, os.Remove(add))
	stagedGit(t, "config", "diff.external", "/absent/diff")
	stagedGit(t, "config", "core.fsmonitor", "/absent/monitor")
	for _, index := range []string{"dirty", "empty", "absent"} {
		switch index {
		case "empty":
			stagedWrite(t, ".git/index", "")
		case "absent":
			must(t, os.Remove(".git/index"))
		}
		before := branchReadCheckout(t)
		again, next := branchReadOK(t, branchReadMain, edit, add, del, last)
		if !reflect.DeepEqual(first, again) || version != next || !reflect.DeepEqual(before, branchReadCheckout(t)) {
			t.Fatalf("selection or checkout changed with %s index", index)
		}
	}
	rejectStaged(t, edit)
}

func TestBranchReadExactSelection(t *testing.T) {
	branchReadFixture(t)
	for _, files := range [][]string{nil, {"file", "same"}, {"file", "file"}, {"file", "NO_EXPORT_missing"}, {".hidden"}, {"../file"}, {"credentials.json"}} {
		branchReadReject(t, branchReadMain, files...)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, version, err := readBranchChanges(ctx, []string{"file"}, branchReadMain); err == nil || got != nil || version != "" {
		t.Fatal("returned evidence after cancellation")
	}
	branchReadReject(t, "refs/heads/NO_EXPORT_missing", "file")
	branchReadReject(t, "refs/heads/topic/nested", "file")
	stagedGit(t, "update-ref", "refs/remotes/origin/blob", "HEAD:file")
	branchReadReject(t, "refs/remotes/origin/blob", "file")
	stagedGit(t, "symbolic-ref", "refs/remotes/origin/alias", branchReadMain)
	branchReadReject(t, "refs/remotes/origin/alias", "file")
	stagedGit(t, "checkout", "--detach", "-q", "HEAD")
	branchReadReject(t, branchReadMain, "file")
}

func TestBranchReadOnlySelectedObjects(t *testing.T) {
	branchReadFixture(t)
	stagedWrite(t, "neighbor", "NO_EXPORT unrelated\n")
	stagedCommit(t)
	first, version := branchReadOK(t, branchReadMain, "file")
	// A whole-tree patch would now fail. The selected blobs are still
	// available and the real history is independent of local grafts.
	selected := stagedObjectPath(t, "HEAD:file")
	must(t, os.Remove(stagedObjectPath(t, "HEAD:neighbor")))
	stagedWrite(t, ".git/info/grafts", stagedGit(t, "rev-parse", "HEAD")+"\n")
	again, next := branchReadOK(t, branchReadMain, "file")
	if !reflect.DeepEqual(first, again) || version != next {
		t.Fatal("unrelated object or local graft changed the selection")
	}
	must(t, os.Remove(selected))
	branchReadReject(t, branchReadMain, "file")
}

func TestBranchReadVersion(t *testing.T) {
	branchReadFixture(t)
	first, prior := branchReadOK(t, branchReadMain, "file")
	seen := map[string]bool{prior: true}
	check := func(base string) {
		t.Helper()
		got, version := branchReadOK(t, base, "file")
		if !reflect.DeepEqual(first, got) || seen[version] {
			t.Fatal("same patch failed to bind to the new branch context")
		}
		seen[version] = true
	}
	const remote = "refs/remotes/origin/main"
	stagedGit(t, "update-ref", remote, branchReadMain)
	stagedGit(t, "pack-refs", "--all")
	check(remote)
	if _, v := branchReadOK(t, branchReadMain, "file"); v != prior {
		t.Fatal("unrelated ref or storage format changed the version")
	}
	stagedGit(t, "checkout", "-qb", "other/topic")
	check(branchReadMain)
	stagedWrite(t, "unselected", "new on topic\n")
	stagedCommit(t)
	check(branchReadMain)
	stagedGit(t, "checkout", "-q", "main")
	stagedWrite(t, "upstream", "new upstream\n")
	stagedCommit(t)
	stagedGit(t, "checkout", "-q", "other/topic")
	check(branchReadMain)
	stagedGit(t, "rebase", "-q", "main")
	check(branchReadMain)
}

func TestBranchReadLinkedWorktree(t *testing.T) {
	branchReadFixture(t)
	linked := filepath.Join(t.TempDir(), "linked")
	stagedGit(t, "worktree", "add", "-q", "-b", "review/here", linked)
	t.Chdir(linked)
	stagedWrite(t, "file", "linked\n")
	stagedCommit(t)
	got, _ := branchReadOK(t, branchReadMain, "file")
	if got[0].Patch != "@@ -1 +1 @@\n-before\n+linked\n" {
		t.Fatal("used the wrong checkout's HEAD")
	}
}

func TestBranchReadSHA256(t *testing.T) {
	branchReadRepo(t)
	// Use a second, unrelated checkout when this build of Git supports it.
	t.Chdir(t.TempDir())
	cmd := exec.CommandContext(t.Context(), "git", "init", "-q", "--template=", "--object-format=sha256")
	if cmd.Run() != nil {
		t.Skip("Git lacks SHA-256 support")
	}
	stagedGit(t, "symbolic-ref", "HEAD", branchReadMain)
	stagedWrite(t, "file", "before\n")
	stagedCommit(t)
	stagedGit(t, "checkout", "-qb", "topic")
	stagedWrite(t, "file", "after\n")
	stagedCommit(t)
	got, _ := branchReadOK(t, branchReadMain, "file")
	if len(got[0].before) != 64 || len(got[0].after) != 64 {
		t.Fatal("truncated SHA-256 object ID")
	}
}

func TestBranchReadIncompleteHistory(t *testing.T) {
	for _, mode := range []string{"shallow", "partial", "missing", "unrelated", "multiple"} {
		t.Run(mode, func(t *testing.T) {
			branchReadFixture(t)
			base := stagedGit(t, "rev-parse", branchReadMain)
			tip := stagedGit(t, "rev-parse", "HEAD")
			tree := stagedGit(t, "rev-parse", "HEAD^{tree}")
			switch mode {
			case "shallow":
				// There is still a common ancestor in this shallow history.
				stagedWrite(t, ".git/shallow", base+"\n")
			case "partial":
				stagedGit(t, "config", "remote.origin.promisor", "true")
			case "missing":
				must(t, os.Remove(stagedObjectPath(t, branchReadMain)))
			case "unrelated":
				root := stagedGit(t, "commit-tree", tree, "-m", "unrelated")
				stagedGit(t, "update-ref", branchReadMain, root)
			case "multiple":
				// Criss-cross merges with two best ancestors.
				other := stagedGit(t, "commit-tree", base+"^{tree}", "-p", base, "-m", "other")
				a := stagedGit(t, "commit-tree", tree, "-p", tip, "-p", other, "-m", "first")
				b := stagedGit(t, "commit-tree", base+"^{tree}", "-p", other, "-p", tip, "-m", "second")
				stagedGit(t, "update-ref", "HEAD", a)
				stagedGit(t, "update-ref", branchReadMain, b)
				if len(strings.Fields(stagedGit(t, "merge-base", "--all", a, b))) != 2 {
					t.Fatal("expected two common ancestors")
				}
			}
			branchReadReject(t, branchReadMain, "file")
		})
	}
}

func TestBranchReadUnsupportedSelection(t *testing.T) {
	branchReadFixture(t)
	stagedWrite(t, "binary", "bad\x00data\n")
	stagedWrite(t, "largeA", strings.Repeat("a", stagedLimit/2))
	stagedWrite(t, "largeB", strings.Repeat("b", stagedLimit/2))
	stagedWrite(t, "directory/NO_EXPORT", "child\n")
	stagedGit(t, "add", "-A")
	stagedGit(t, "update-index", "--chmod=+x", "same")
	stagedGit(t, "update-index", "--add", "--cacheinfo", "120000,"+stagedGit(t, "rev-parse", "HEAD:file")+",link")
	stagedGit(t, "update-index", "--add", "--cacheinfo", "160000,"+stagedGit(t, "rev-parse", "HEAD")+",submodule")
	stagedGit(t, "commit", "-qm", "unsupported modes")
	for _, name := range []string{"same", "binary", "link", "submodule", "directory"} {
		branchReadReject(t, branchReadMain, "file", name)
	}
	branchReadReject(t, branchReadMain, "largeA", "largeB")
}

// Change the fixture between the hunk read and the second metadata pass.
// Both pinned trees, and every selected line, remain identical.
func TestBranchReadMovement(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("the Git wrapper requires a POSIX shell")
	}
	for _, mode := range []string{"head", "base", "branch", "detach"} {
		t.Run(mode, func(t *testing.T) {
			branchReadFixture(t)
			var move string
			switch mode {
			case "head", "base":
				name := "HEAD"
				if mode == "base" {
					name = branchReadMain
				}
				next := stagedGit(t, "commit-tree", name+"^{tree}", "-p", name, "-m", "new commit")
				move = "update-ref " + name + " " + next
			case "branch":
				stagedGit(t, "branch", "different")
				move = "symbolic-ref HEAD refs/heads/different"
			case "detach":
				move = "update-ref --no-deref HEAD " + stagedGit(t, "rev-parse", "HEAD")
			}
			git, err := exec.LookPath("git")
			must(t, err)
			bin := t.TempDir()
			shim := filepath.Join(bin, "git")
			must(t, os.Symlink(git, shim+".real"))
			script := `#!/bin/sh
case " $* " in
 *" --raw "*)
   if [ -f "$0.first" ]; then
     "$0.real" "$1" ` + move + ` || exit 1
     : > "$0.moved"
   else
     : > "$0.first"
   fi ;;
esac
exec "$0.real" "$@"
`
			must(t, os.WriteFile(shim, []byte(script), 0700))
			t.Setenv("PATH", bin)
			got, version, err := readBranchChanges(t.Context(), []string{"file"}, branchReadMain)
			if _, e := os.Stat(shim + ".moved"); e != nil {
				t.Fatal("fixture did not move")
			}
			if err != errStagedChanged || got != nil || version != "" {
				t.Fatal("ref movement returned stale evidence")
			}
		})
	}
}
