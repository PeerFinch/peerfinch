//go:build linux && !devicecheck

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHandoffOpinionReadScope(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	f := opinionFixture(t, opinionB, opinionC)
	another := newTwoFixture(t)
	dir, err := onceDir(false)
	must(t, err)
	record := func(receipt string) string {
		q := onceRequest{op: "result", dir: dir}
		must(t, q.parse(strings.NewReader(receipt)))
		return q.recordPath()
	}
	selected := watchNoteFile(t, record(f.owner))
	other := watchNoteFile(t, record(another.owner))
	path, err := defaultPath()
	must(t, err)
	must(t, os.Mkdir(path, 0700))
	var denied []func(bool)
	for _, file := range []string{"work.txt", filepath.Join(path, "identity.json"), filepath.Join(path, "inbox.json")} {
		must(t, os.WriteFile(file, []byte("private"), 0600))
		denied = append(denied, watchNoteFile(t, file))
	}
	noWrites := watchPatchWrites(t, ".", path, dir)
	saved, err := runHandoff(t, f.opinionInput("C", opinionC), strings.Fields(opinionSave)...)
	must(t, err)
	selected(true)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	expectHere(t, saved)
	_, err = runHandoff(t, "", "open", saved.Code, "--approved")
	must(t, err)
	_, err = runHandoff(t, "", "forget", saved.Code, "--approved")
	must(t, err)
	selected(false)
	other(false)
	for _, check := range denied {
		check(false)
	}
	noWrites()
}
