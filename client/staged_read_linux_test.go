//go:build linux && !devicecheck

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestReadStagedIgnoresWorktreeLink(t *testing.T) {
	newStagedRepo(t)
	const name = "NO_EXPORT_selected.txt"
	stagedWrite(t, name, "before\n")
	stagedCommit(t)
	stagedWrite(t, name, "after\n")
	stagedGit(t, "add", "--", name)
	first, err := readStagedChanges(t.Context(), []string{name})
	must(t, err)
	target := filepath.Join(t.TempDir(), "NO_EXPORT_unapproved")
	stagedWrite(t, target, "NO_EXPORT outside\n")
	must(t, os.Remove(name))
	must(t, os.Symlink(target, name))
	opened := watchNoteFile(t, target)
	second, err := readStagedChanges(t.Context(), []string{name})
	must(t, err)
	opened(false)
	if stagedVersion(first) != stagedVersion(second) {
		t.Fatal("unstaged symlink changed staged evidence")
	}
}

func TestReadStagedRejectBeforeOpeningChild(t *testing.T) {
	for _, head := range []bool{true, false} {
		t.Run(fmt.Sprintf("directoryInHead=%t", head), func(t *testing.T) {
			files, object := stagedDirectorySwap(t, head)
			child := watchNoteFile(t, object)
			rejectStaged(t, files...)
			child(false)
		})
	}
}

func TestReadStagedNoWorktreeOrWrites(t *testing.T) {
	newStagedRepo(t)
	const selected, neighbor = "NO_EXPORT_selected.txt", "NO_EXPORT_neighbor.txt"
	stagedWrite(t, selected, "before\n")
	stagedCommit(t)
	stagedWrite(t, selected, "approved\n")
	stagedWrite(t, neighbor, "NO_EXPORT unrelated\n")
	stagedGit(t, "add", "-A")
	stagedWrite(t, selected, "NO_EXPORT unstaged\n")
	stagedWrite(t, ".gitattributes", "*.txt -diff\n")
	approved := watchNoteFile(t, stagedObjectPath(t, ":"+selected))
	unrelated := watchNoteFile(t, stagedObjectPath(t, ":"+neighbor))
	working := watchNoteFile(t, selected)
	other := watchNoteFile(t, neighbor)
	attributes := watchNoteFile(t, ".gitattributes")

	// Detect even a transient lock or a rewrite of identical index bytes.
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	must(t, err)
	t.Cleanup(func() { _ = unix.Close(fd) })
	for _, dir := range []string{".", ".git", ".git/objects"} {
		_, err := unix.InotifyAddWatch(fd, dir, unix.IN_MODIFY|unix.IN_CREATE|unix.IN_DELETE|unix.IN_MOVED_FROM|unix.IN_MOVED_TO|unix.IN_CLOSE_WRITE)
		must(t, err)
	}
	changes, err := readStagedChanges(t.Context(), []string{selected})
	must(t, err)
	if len(changes) != 1 || changes[0].Path != selected {
		t.Fatal("missing selected file")
	}
	approved(true)
	unrelated(false)
	working(false)
	other(false)
	attributes(false)
	var events [4096]byte
	if n, err := unix.Read(fd, events[:]); n > 0 || !errors.Is(err, unix.EAGAIN) {
		t.Fatalf("unexpected repository write or failed observation: %d, %v", n, err)
	}
}

// Older Git can interpret the fsmonitor setting as an executable. A
// self-contained Git installation should not need a shell or coreutils.
func TestReadStagedWithOnlyGitOnPath(t *testing.T) {
	newStagedRepo(t)
	const name = "cart.js"
	stagedWrite(t, name, "original\n")
	stagedCommit(t)
	stagedWrite(t, name, "approved\n")
	stagedGit(t, "add", "--", name)
	stagedGit(t, "config", "core.fsmonitor", "/absent/monitor")
	git, err := exec.LookPath("git")
	must(t, err)
	data, err := os.ReadFile(git)
	must(t, err)
	if len(data) < 4 || string(data[:4]) != "\x7fELF" {
		t.Skip("needs a standalone Linux Git executable")
	}
	bin := t.TempDir()
	must(t, os.WriteFile(filepath.Join(bin, "git"), data, 0700))
	t.Setenv("PATH", bin)
	got, err := readStagedChanges(t.Context(), []string{name})
	must(t, err)
	if len(got) != 1 || got[0].Path != name || got[0].Status != "M" {
		t.Fatal("failed to verify selection using Git alone")
	}
}
