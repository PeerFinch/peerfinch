//go:build linux && !devicecheck

package main

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestOnceCleanupFileScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		askOnce(t, "en", onceTestQuestion)
		dir, err := onceDir(false)
		must(t, err)
		files, err := os.ReadDir(dir)
		must(t, err)
		ordinary := filepath.Join(dir, files[1].Name())
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		askOnceHere(t, onceTestQuestion, false)
		foreignIndex, foreign := onceHerePaths(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		askOnceHere(t, onceTestQuestion, false)
		_, old := onceHerePaths(t)
		time.Sleep(25 * time.Hour)
		fresh := askOnceHere(t, onceSecondQuestion, false)
		_, neighbor := onceHerePaths(t)
		blocked := []func(bool){watchNoteFile(t, ordinary), watchNoteFile(t, foreign), watchNoteFile(t, foreignIndex)}
		noWrites := watchPatchWrites(t, dir)
		checkOld := watchNoteFile(t, old)
		checkOnceHere(t, "", `{"keyword":"连续点击"}`, errOnceHere)
		checkOld(false)
		rows := cleanupPreview(t, nil)
		if len(rows) != 2 || !rows[1].Expired {
			t.Fatal("missing older item")
		}
		noWrites()
		skip := watchNoteFile(t, neighbor)
		confirmCleanup(t, rows[1], nil)
		skip(false)
		for _, check := range blocked {
			check(false)
		}
		checkOnce(t, "result", fresh.result, nil)
	})
}

func TestOnceCleanupRejectsRedirectedFiles(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	f := askOnceHere(t, onceTestQuestion, false)
	row := singleCleanup(t)
	index, record := onceHerePaths(t)
	dir := filepath.Dir(record)
	for _, path := range []string{index, record, filepath.Join(dir, ".lock"), dir} {
		info, err := os.Lstat(path)
		must(t, err)
		mode := info.Mode().Perm()
		must(t, os.Chmod(path, mode|0040))
		cleanupPreview(t, errOnceCleanup)
		confirmCleanup(t, row, errOnceCleanup)
		must(t, os.Chmod(path, mode))
		must(t, os.Rename(path, path+".original"))
		must(t, os.Symlink(path+".original", path))
		cleanupPreview(t, errOnceCleanup)
		confirmCleanup(t, row, errOnceCleanup)
		must(t, os.Remove(path))
		must(t, os.Rename(path+".original", path))
	}
	checkOnce(t, "result", f.result, nil)
	confirmCleanup(t, row, nil)
}

func TestOnceCleanupOpensOnlyCurrentPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		var watched []func(bool)
		for n := range 17 {
			if n == 9 {
				time.Sleep(25 * time.Hour)
			}
			askOnceHere(t, onceTestQuestion, false)
			_, file := onceHerePaths(t)
			watched = append(watched, watchNoteFile(t, file))
			time.Sleep(time.Millisecond)
		}
		dir, err := onceDir(false)
		must(t, err)
		unchanged := watchPatchWrites(t, dir)
		var before int64
		for pageNo := range 3 {
			page := cleanupPage(t, before, nil)
			before = page.NextBefore
			for n, check := range watched {
				check((16-n)/8 == pageNo)
			}
			unchanged()
		}
	})
}
