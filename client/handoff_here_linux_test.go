//go:build linux && !devicecheck

package main

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestHandoffHereRecreatedLinuxFolder(t *testing.T) {
	useHome(t)
	parent := t.TempDir()
	project := filepath.Join(parent, "project")
	// Keep the test cleanup's saved directory descriptor outside the
	// project. Retaining an open project descriptor prevents inode reuse.
	t.Chdir(parent)
	birth := func() unix.StatxTimestamp {
		var info unix.Statx_t
		if err := unix.Statx(unix.AT_FDCWD, project, 0, unix.STATX_BTIME, &info); err != nil || info.Mask&unix.STATX_BTIME == 0 {
			t.Skip("filesystem does not report directory birth time")
		}
		return info.Btime
	}
	must(t, os.Mkdir(project, 0700))
	before := birth()
	old, err := os.Stat(project)
	must(t, err)
	must(t, os.Chdir(project))
	must(t, os.WriteFile(hereTestFile, []byte("same contents"), 0600))
	files := saveHereNote(t, "files", true)
	// Keep the file's inode allocated while recycling just the directory.
	kept := filepath.Join(parent, "kept")
	must(t, os.Rename(hereTestFile, kept))
	// Writing files changes directory metadata but must not hide the list.
	expectHere(t, files)
	must(t, os.Chdir(parent))
	must(t, os.Remove(project))
	must(t, os.Mkdir(project, 0700))
	if before == birth() {
		t.Skip("directory birth times indistinguishable at this filesystem resolution")
	}
	current, err := os.Stat(project)
	must(t, err)
	t.Logf("reused directory ID: %v", os.SameFile(old, current))
	must(t, os.Chdir(project))
	expectHere(t)
	must(t, os.Rename(kept, hereTestFile))
	result, err := runHandoff(t, noteFilesInput(false, hereTestFile), "check", files.Code, "--approved")
	must(t, err)
	if result.VersionState != "different_folder" {
		t.Fatal("matched a recreated checkout at a recycled directory ID")
	}
}
