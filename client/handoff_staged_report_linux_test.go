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
	stagedWrite(t, "src/a", "NO_EXPORT a\n")
	stagedWrite(t, "src/b", "NO_EXPORT b\n")
	stagedGit(t, "add", "-A")
	code := saveStagedReportFixture(t, "src/a")
	stagedWrite(t, "src/a", "NO_EXPORT newer working bytes\n")
	dir, err := handoffDir(false)
	must(t, err)
	work := watchNoteFile(t, "src/a")
	other := watchNoteFile(t, "src/b")
	selected := watchNoteFile(t, stagedObjectPath(t, ":src/a"))
	neighbor := watchNoteFile(t, stagedObjectPath(t, ":src/b"))
	index := watchNoteFile(t, ".git/index")
	noWrites := watchPatchWrites(t, dir, ".", "src", ".git", ".git/objects")
	for _, body := range []string{stagedReportInput(1, "src/b"), stagedReportInput(2, "src/a")} {
		if _, err := runHandoff(t, body, "check", code, "--staged-report", "--approved"); err == nil {
			t.Fatal("unapproved selection returned a comparison")
		}
	}
	index(false)
	selected(false)
	expectStagedReport(t, code, stagedReportInput(1, "src/a"), "same_staged_bytes", 1, handoffComparison{"src/a", "same_bytes"})
	index(true)
	selected(true)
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
  else
    : > "$0.paused"
    while [ ! -e "$0.resume" ]; do /bin/sleep 0.01; done
  fi ;;
esac
exec "$0.real" "$@"
`
	for _, action := range []string{"report", "forget", "restage", "busy"} {
		t.Run(action, func(t *testing.T) {
			newStagedRepo(t)
			stagedWrite(t, "a", "NO_EXPORT\n")
			stagedGit(t, "add", "--", "a")
			code := saveStagedReportFixture(t, "a")
			git, err := exec.LookPath("git")
			must(t, err)
			bin := t.TempDir()
			shim := filepath.Join(bin, "git")
			must(t, os.Symlink(git, shim+".real"))
			must(t, os.WriteFile(shim, []byte(pause), 0700))
			t.Setenv("PATH", bin)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var out bytes.Buffer
			done := make(chan error, 1)
			go func() {
				done <- handoffCommand(ctx, []string{"check", code, "--staged-report", "--approved"}, strings.NewReader(stagedReportInput(1, "a")), &out)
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
			case "report":
				_, err = runHandoff(t, reportInput(1), "report", code, "--approved")
			case "forget":
				_, err = runHandoff(t, "", "forget", code, "--approved")
			case "restage":
				stagedWrite(t, "a", "NO_EXPORT new staged version\n")
				stagedGit(t, "add", "--", "a")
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
			if action == "restage" {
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
