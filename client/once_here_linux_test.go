//go:build linux && !devicecheck

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// Observe actual access. A correct answer is insufficient if finding it
// also opened a legacy record, another chat's file or an expired question.
func TestOnceHereFileScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		_, ordinary, _ := askOnce(t, "en", onceTestQuestion)
		dir, err := onceDir(false)
		must(t, err)
		files, err := os.ReadDir(dir)
		must(t, err)
		old := filepath.Join(dir, files[1].Name())
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		askOnceHere(t, onceTestQuestion, false)
		otherIndex, other := onceHerePaths(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		askOnceHere(t, onceTestQuestion, false)
		_, expired := onceHerePaths(t)
		time.Sleep(time.Hour)
		askOnceHere(t, "Another question?", false)
		_, neighbor := onceHerePaths(t)
		time.Sleep(time.Millisecond)
		selected := askOnceHere(t, onceTestQuestion, false)
		index, record := onceHerePaths(t)
		checkIndex := watchNoteFile(t, index)
		checkRecord := watchNoteFile(t, record)
		checkOnce(t, "result", ordinary, nil)
		checkIndex(false)
		checkRecord(false)
		time.Sleep(23*time.Hour - time.Millisecond)
		var denied []func(bool)
		for _, path := range []string{old, other, otherIndex, expired} {
			denied = append(denied, watchNoteFile(t, path))
		}
		checkNeighbor := watchNoteFile(t, neighbor)
		noWrites := watchPatchWrites(t, dir)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
		checkOnceHere(t, "", `{"keyword":"点击"}`, errOnceHereChat)
		t.Setenv("CODEX_THREAD_ID", "")
		checkOnceHere(t, "", `{"keyword":"点击"}`, errOnceHere)
		checkIndex(false)
		checkRecord(false)
		t.Setenv("CLAUDE_CODE_SESSION_ID", "")
		t.Setenv("CODEX_THREAD_ID", testChatID)
		checkOnceHere(t, "--with-question", fmt.Sprintf(`{"created_at":%d}`, selected.expires-patchTTL), nil)
		checkNeighbor(false)
		checkIndex(true)
		checkRecord(true)
		checkOnceHere(t, "", `{"keyword":"点击"}`, nil)
		for _, check := range denied {
			check(false)
		}
		noWrites()
	})
}

func TestOnceHerePrivateFiles(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	askOnceHere(t, onceTestQuestion, false)
	index, record := onceHerePaths(t)
	dir := filepath.Dir(record)
	for _, path := range []string{index, record, filepath.Join(dir, ".lock"), dir} {
		info, err := os.Lstat(path)
		must(t, err)
		if !privateAccountDir(info) {
			t.Fatal("not a private file")
		}
		mode := info.Mode().Perm()
		must(t, os.Chmod(path, mode|0040))
		checkOnceHere(t, "", `{"keyword":"点击"}`, errOnceHere)
		must(t, os.Chmod(path, mode))
		must(t, os.Rename(path, path+".original"))
		must(t, os.Symlink(path+".original", path))
		checkOnceHere(t, "", `{"keyword":"点击"}`, errOnceHere)
		must(t, os.Remove(path))
		must(t, os.Rename(path+".original", path))
	}
	checkOnceHere(t, "", `{"keyword":"点击"}`, nil)
}
