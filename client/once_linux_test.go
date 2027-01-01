//go:build linux && !devicecheck

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnceLocalPrivateScope(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	path, err := defaultPath()
	must(t, err)
	agents := filepath.Join(filepath.Dir(path), "agents")
	for _, dir := range []string{path, agents, filepath.Join(path, "inbox")} {
		must(t, os.MkdirAll(dir, 0700))
	}
	var reads []func(bool)
	for _, name := range []string{"work.txt", filepath.Join(path, "identity.json"),
		filepath.Join(path, "inbox", "message.json"), filepath.Join(agents, "account.json")} {
		must(t, os.WriteFile(name, []byte("unrelated"), 0600))
		reads = append(reads, watchNoteFile(t, name))
	}
	checkWrites := watchPatchWrites(t, ".", path, agents)
	read, result, _ := askOnce(t, "zh", onceTestQuestion)
	q := checkOnce(t, "read", read, nil)
	checkOnce(t, "reply", `{"answer_code":"`+q.AnswerCode+`","text":"ok"}`, nil)
	checkOnce(t, "result", result, nil)
	// Returning to a different question must not scan other records or
	// add a copy, index or new claim to the local store.
	dir, err := onceDir(false)
	must(t, err)
	other := onceRequest{op: "result", dir: dir}
	must(t, other.parse(strings.NewReader(result)))
	p := answeredOncePair(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	checkOther, checkStore := watchNoteFile(t, other.recordPath()), watchPatchWrites(t, dir)
	checkOnce(t, "result --with-question", p.result, nil)
	checkOther(false)
	checkStore()
	checkOnce(t, "forget", p.result, nil)
	t.Setenv("CODEX_THREAD_ID", "")
	checkOnce(t, "forget", result, nil)
	for _, check := range reads {
		check(false)
	}
	checkWrites()
}

func TestOnceLocalPrivatePermissions(t *testing.T) {
	useHome(t)
	_, result, _ := askOnce(t, "en", onceTestQuestion)
	dir, err := onceDir(false)
	must(t, err)
	entries, err := os.ReadDir(dir)
	must(t, err)
	for _, path := range []string{dir, filepath.Join(dir, ".lock"), filepath.Join(dir, entries[1].Name())} {
		info, err := os.Lstat(path)
		must(t, err)
		if !privateAccountDir(info) {
			t.Fatal("non-private storage")
		}
		mode := info.Mode().Perm()
		must(t, os.Chmod(path, mode|0040))
		if _, err := invokeOnce(t.Context(), "result", result); err != errOnceStore && err != errOnceLocal {
			t.Fatal("accepted shared storage")
		}
		must(t, os.Chmod(path, mode))
	}
}
