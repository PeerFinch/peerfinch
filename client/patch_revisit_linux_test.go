//go:build linux && !devicecheck

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPatchRevisitReadScope(t *testing.T) {
	in, note := revisitFixture(t)
	dir, err := patchDir(false)
	must(t, err)
	handoffs, err := handoffDir(false)
	must(t, err)
	checkWrites := watchPatchWrites(t, dir, handoffs, ".", ".git", ".git/objects", "lib")
	selected := watchNoteFile(t, stagedObjectPath(t, ":"+patchDoc))
	other := watchNoteFile(t, stagedObjectPath(t, ":"+patchNeighbor))
	working := watchNoteFile(t, patchDoc)
	unselected := watchNoteFile(t, patchNeighbor)
	old, _ := patchLocation(t, patchInput{ReviewCode: patchReviewCode(in.ResultCode)})
	checkOld := watchNoteFile(t, old)
	checkNote := watchNoteFile(t, handoffPath(handoffs, note.NoteCode))
	for _, request := range []patchInput{in, note} {
		wrong := request
		wrong.Files = []string{patchNeighbor}
		refusePatchHelper(t, wrong, errPatchRevisit, revisitFlags("en")...)
		selected(false)
		other(false)
		expectPatch(t, request, patchResult{State: "unchanged"}, revisitFlags("en")...)
		checkOld(request.ResultCode != "")
		checkNote(request.NoteCode != "")
		selected(true)
		other(false)
		working(false)
		unselected(false)
		checkWrites()
	}
}

// Stop before the final index check. Both stores must be available for
// withdrawal, and any intervening change must prevent a new invitation.
func TestPatchRevisitConcurrentChange(t *testing.T) {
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
	for _, action := range []string{"forget", "replace", "restage", "cancel", "note-forget", "note-report", "note-snapshot", "note-busy"} {
		t.Run(action, func(t *testing.T) {
			in, note := revisitFixture(t)
			stagePatchFix(t, "approved")
			dir, err := patchDir(false)
			must(t, err)
			handoffs, err := handoffDir(false)
			must(t, err)
			git, err := exec.LookPath("git")
			must(t, err)
			bin := t.TempDir()
			shim := filepath.Join(bin, "git")
			must(t, os.Symlink(git, shim+".real"))
			must(t, os.WriteFile(shim, []byte(pause), 0700))
			t.Setenv("PATH", bin)
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			request := in
			if strings.HasPrefix(action, "note-") {
				request = note
			}
			done := asyncPatch(ctx, request, revisitFlags("en")...)
			for {
				if _, err := os.Stat(shim + ".paused"); err == nil {
					break
				}
				select {
				case <-done:
					t.Fatal("revisit ended before Git verification")
				case <-ctx.Done():
					t.Fatal("timed out waiting for verification")
				case <-time.After(5 * time.Millisecond):
				}
			}
			want := errPatchRevisit
			switch action {
			case "forget":
				_, err = invokePatch(ctx, patchInput{ResultCode: in.ResultCode}, "forget")
			case "replace":
				path, key := patchLocation(t, patchInput{ReviewCode: patchReviewCode(in.ResultCode)})
				var rec patchRecord
				must(t, exchangeRecord(path, handoffLimit, &rec))
				rec.Text = "Different finding."
				rec.Digest = rec.digest(key)
				err = writeJSON(path, rec)
			case "restage":
				stagePatchFix(t, "different")
				want = errPatchGit
			case "cancel":
				cancel()
				want = context.Canceled
			case "note-forget":
				_, err = runHandoff(t, "", "forget", note.NoteCode, "--approved")
			case "note-report":
				_, err = runHandoff(t, reportFixture, "report", note.NoteCode, "--approved")
			case "note-snapshot":
				rec, err := readHandoff(handoffs, note.NoteCode, time.Now().UnixMilli())
				must(t, err)
				p, ok := loadHandoffPatch(handoffs, note.NoteCode, rec)
				if !ok {
					t.Fatal("expected saved selection")
				}
				p.Version = hash([]byte("different"))
				p.Digest = p.digest(note.NoteCode, rec)
				must(t, writeJSON(handoffReplyPath(handoffs, note.NoteCode), p))
			case "note-busy":
				lock, err := ownerLock(ctx, handoffs)
				must(t, err)
				defer lock.Close()
			}
			must(t, err)
			checkNoWrite := watchPatchWrites(t, dir)
			must(t, os.WriteFile(shim+".resume", nil, 0600))
			got := <-done
			if got.err != want || got.result.State != "" {
				t.Fatalf("wanted %v after interruption, got %v", want, got.err)
			}
			checkNoWrite()
		})
	}
}
