//go:build linux && !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHandoffStagedReportReadScope(t *testing.T) {
	newStagedRepo(t)
	stagedWrite(t, "src/c", "NO_EXPORT unchanged\n")
	stagedWrite(t, ".gitattributes", "src/* filter=disabled diff=disabled\n")
	stagedCommit(t)
	stagedWrite(t, "src/a", "NO_EXPORT a\n")
	stagedWrite(t, "src/b", "NO_EXPORT b\n")
	stagedGit(t, "add", "-A")
	code := saveStagedReportFixture(t, "src/a", "src/c")
	stagedWrite(t, "src/a", "NO_EXPORT newer working bytes\n")
	stagedWrite(t, "src/c", "NO_EXPORT edited after the report\n")
	// None of these unavailable helpers is needed to read pinned raw bytes.
	stagedGit(t, "config", "filter.disabled.required", "true")
	stagedGit(t, "config", "filter.disabled.clean", "/absent/clean")
	stagedGit(t, "config", "filter.disabled.smudge", "/absent/smudge")
	stagedGit(t, "config", "diff.disabled.textconv", "/absent/textconv")
	stagedGit(t, "config", "diff.external", "/absent/diff")
	dir, err := handoffDir(false)
	must(t, err)
	work := watchNoteFile(t, "src/a")
	other := watchNoteFile(t, "src/b")
	workUnchanged := watchNoteFile(t, "src/c")
	unchanged := watchNoteFile(t, stagedObjectPath(t, ":src/c"))
	selected := watchNoteFile(t, stagedObjectPath(t, ":src/a"))
	neighbor := watchNoteFile(t, stagedObjectPath(t, ":src/b"))
	stagedGit(t, "config", "core.fsmonitor", "/absent/monitor")
	index := watchNoteFile(t, ".git/index")
	noWrites := watchPatchWrites(t, dir, ".", "src", ".git", ".git/objects")
	for _, body := range []string{stagedReportInput(1, "src/b", "src/c"), stagedReportInput(1, "src/a"), stagedReportInput(2, "src/a", "src/c")} {
		if _, err := runHandoff(t, body, "check", code, "--staged-report", "--approved"); err == nil {
			t.Fatal("unapproved selection returned a comparison")
		}
	}
	index(false)
	selected(false)
	unchanged(false)
	expectStagedReport(t, code, stagedReportInput(1, "src/a", "src/c"), "same_staged_bytes", 1,
		handoffComparison{"src/a", "same_bytes"}, handoffComparison{"src/c", "same_bytes"})
	index(true)
	selected(true)
	unchanged(true)
	workUnchanged(false)
	neighbor(false)
	work(false)
	other(false)
	noWrites()
}

// Pause immediately before the final index metadata read. A stale result
// must not survive a concurrent note edit, forget or index change.
func TestHandoffStagedReportConcurrentChange(t *testing.T) {
	const pause = `#!/bin/sh
case " $* " in
 *" --raw "*)
  if [ ! -e "$0.first" ]; then : > "$0.first"
  elif [ -e "$0.disk" ] && [ ! -e "$0.second" ]; then : > "$0.second"
  else
    : > "$0.paused"
    while [ ! -e "$0.resume" ]; do /bin/sleep 0.01; done
  fi ;;
esac
exec "$0.real" "$@"
`
	for _, action := range []string{"report", "forget", "restage", "replace-unchanged", "busy",
		"working-report", "working-forget", "working-disk", "working-index", "working-replace"} {
		t.Run(action, func(t *testing.T) {
			newStagedRepo(t)
			stagedWrite(t, "a", "NO_EXPORT\n")
			stagedGit(t, "add", "--", "a")
			if action == "replace-unchanged" {
				stagedCommit(t)
			}
			code := saveStagedReportFixture(t, "a")
			git, err := exec.LookPath("git")
			must(t, err)
			bin := t.TempDir()
			shim := filepath.Join(bin, "git")
			must(t, os.Symlink(git, shim+".real"))
			must(t, os.WriteFile(shim, []byte(pause), 0700))
			t.Setenv("PATH", bin)
			args := []string{"check", code, "--staged-report", "--approved"}
			if strings.HasPrefix(action, "working-") {
				// Stop at the first metadata read of the second Git pass,
				// after reading the working files once.
				args = []string{"check", code, "--staged-report", "--working", "--approved"}
				must(t, os.WriteFile(shim+".disk", nil, 0600))
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var out bytes.Buffer
			done := make(chan error, 1)
			go func() {
				done <- handoffCommand(ctx, args, strings.NewReader(stagedReportInput(1, "a")), &out)
			}()
			for {
				if _, err := os.Stat(shim + ".paused"); err == nil {
					break
				}
				select {
				case err := <-done:
					t.Fatal("staged check ended before index recheck", err)
				case <-ctx.Done():
					t.Fatal("Git did not reach final metadata read")
				case <-time.After(5 * time.Millisecond):
				}
			}
			switch action {
			case "report", "working-report":
				_, err = runHandoff(t, reportInput(1), "report", code, "--approved")
			case "forget", "working-forget":
				_, err = runHandoff(t, "", "forget", code, "--approved")
			case "working-disk":
				stagedWrite(t, "a", "NO_EXPORT changed after disk read\n")
			case "working-replace":
				must(t, os.Rename("a", "previous"))
				stagedWrite(t, "a", "NO_EXPORT\n")
			case "restage", "working-index":
				stagedWrite(t, "a", "NO_EXPORT new staged version\n")
				stagedGit(t, "add", "--", "a")
			case "replace-unchanged":
				// Both cached diffs are empty. Only the index entry changed.
				stagedWrite(t, "a", "NO_EXPORT replacement\n")
				stagedCommit(t)
			case "busy":
				dir, err := handoffDir(false)
				must(t, err)
				lock, err := ownerLock(ctx, dir)
				must(t, err)
				defer lock.Close()
			}
			must(t, err)
			must(t, os.WriteFile(shim+".resume", nil, 0600))
			got := <-done
			must(t, ctx.Err())
			if action == "restage" || action == "replace-unchanged" {
				must(t, got)
				var v handoffResult
				must(t, json.Unmarshal(out.Bytes(), &v))
				if v.State != "unverified" || len(v.Versions) != 1 || v.Versions[0].State != "unverified" {
					t.Fatal("restaged files returned a stale result")
				}
			} else if got == nil || out.Len() != 0 {
				t.Fatal("changed or locked note returned a comparison")
			}
		})
	}
}

func TestHandoffStagedReportWorkingReadScope(t *testing.T) {
	newStagedRepo(t)
	stagedWrite(t, "src/a", "NO_EXPORT old\n")
	stagedWrite(t, "src/test", "NO_EXPORT companion\n")
	stagedWrite(t, "src/other", "NO_EXPORT private\n")
	stagedCommit(t)
	stagedWrite(t, "src/a", "NO_EXPORT fix\n")
	code := saveStagedReportFixture(t, "src/test", "src/a")
	dir, err := handoffDir(false)
	must(t, err)
	compare := func(in string) (handoffResult, error) {
		return runHandoff(t, in, "check", code, "--staged-report", "--working", "--approved")
	}
	valid := stagedReportInput(1, "src/a", "src/test")
	work := watchNoteFile(t, "src/a")
	test := watchNoteFile(t, "src/test")
	other := watchNoteFile(t, "src/other")
	noWrites := watchPatchWrites(t, dir, ".", "src", ".git", ".git/objects")
	if _, err := compare(stagedReportInput(1, "src/a", "src/other")); err == nil {
		t.Fatal("substituted path")
	}
	work(false)
	test(false)
	other(false)
	v, err := compare(valid)
	must(t, err)
	if v.State != "different_staged_bytes" || len(v.WorkingReport) != 2 {
		t.Fatal("no comparison")
	}
	work(true)
	test(true)
	other(false)
	noWrites()

	// An incomplete index must not trigger any reads of working files.
	stagedGit(t, "rm", "--cached", "--", "src/test")
	work = watchNoteFile(t, "src/a")
	test = watchNoteFile(t, "src/test")
	v, err = compare(valid)
	must(t, err)
	if v.State != "unverified" || len(v.WorkingReport) != 0 {
		t.Fatal("partial comparison")
	}
	work(false)
	test(false)
}
