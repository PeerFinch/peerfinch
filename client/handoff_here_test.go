//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const hereTestFile = "NO_EXPORT_file.txt"

func hereInput(goal string, files bool) string {
	input := map[string]any{"goal": goal, "context": "NO_EXPORT_context", "next": "NO_EXPORT_next"}
	if files {
		input["files"] = []string{hereTestFile}
	}
	raw, _ := json.Marshal(input)
	return string(raw)
}

func saveHereNote(t *testing.T, goal string, files bool) handoffResult {
	t.Helper()
	args := []string{"save", "--here"}
	if files {
		args = append(args, "--files")
	}
	got, err := runHandoff(t, hereInput(goal, files), append(args, "--approved")...)
	must(t, err)
	if got.State != "saved" || !got.Here || !handoffCode.MatchString(got.Code) {
		t.Fatal("missing local discovery receipt")
	}
	return got
}

// Check the actual JSON keys so a newly added body, path or digest cannot
// escape unnoticed through a permissive decoder in a future client.
func hereChoices(t *testing.T) []handoffChoice {
	t.Helper()
	var out bytes.Buffer
	must(t, handoffCommand(t.Context(), []string{"here", "--approved"}, nil, &out))
	var result handoffResult
	fields := strictInputFields(out.Bytes(), 1<<20, &result)
	if fields == nil || !fields.only("state", "choices", "source_notice") || bytes.Contains(out.Bytes(), []byte("NO_EXPORT")) {
		t.Fatal("unexpected data in discovery result")
	}
	if len(result.Choices) == 0 {
		if result.State != "empty" {
			t.Fatal("unexpected empty state")
		}
		return nil
	}
	if result.State != "found" || result.Notice == "" {
		t.Fatal("missing discovery guidance")
	}
	var raw []json.RawMessage
	must(t, json.Unmarshal(fields["choices"], &raw))
	seen := map[string]bool{}
	for _, row := range raw {
		var v handoffChoice
		f := strictInputFields(row, 4096, &v)
		if len(f) != 4 || !f.only("code", "goal", "created", "expires") || !handoffCode.MatchString(v.Code) || seen[v.Code] ||
			v.Created <= 0 || v.Expires-v.Created != handoffTTL || v.Goal == "" {
			t.Fatal("invalid or overbroad discovery row")
		}
		seen[v.Code] = true
	}
	return result.Choices
}

func expectHere(t *testing.T, notes ...handoffResult) []handoffChoice {
	t.Helper()
	got := hereChoices(t)
	if len(got) != len(notes) {
		t.Fatalf("found %d choices, expected %d", len(got), len(notes))
	}
	for i, note := range notes {
		row := got[i]
		if row.Code != note.Code || row.Created != note.Created || row.Expires != note.Expires {
			t.Fatal("wrong task or timestamps")
		}
	}
	return got
}

func TestHandoffHereFirstUse(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"here"}, {"here", "--approved", "--approved"}, {"here", "--files", "--approved"}, {"save", "--here"}, {"save", "--here", "--here", "--approved"}} {
		if _, err := runHandoff(t, hereInput("one", false), args...); err == nil {
			t.Fatal("missing or duplicate approval accepted")
		}
	}
	expectHere(t)
	path, err := defaultPath()
	must(t, err)
	if _, err = os.Lstat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("created a profile root on first lookup")
	}
	dir, err := handoffDir(true)
	must(t, err)
	expectHere(t)
	files, err := os.ReadDir(dir)
	must(t, err)
	if len(files) != 0 {
		t.Fatal("empty lookup created lock or data")
	}
}

func TestHandoffHereTitlesAndForget(t *testing.T) {
	useHome(t)
	project := t.TempDir()
	t.Chdir(project)
	must(t, os.WriteFile(hereTestFile, []byte("NO_EXPORT_content"), 0600))
	ordinary, err := runHandoff(t, hereInput("NO_EXPORT_plain", false), "save", "--approved")
	must(t, err)
	fileOnly, err := runHandoff(t, hereInput("NO_EXPORT_files", true), "save", "--files", "--approved")
	must(t, err)
	expectHere(t)
	a := saveHereNote(t, "  发布\n  核对\t ", false)
	b := saveHereNote(t, "发布 核对", true)
	c := saveHereNote(t, strings.Repeat("进", 97), false)
	must(t, os.Remove(hereTestFile))
	choices := expectHere(t, c, b, a)
	if choices[0].Goal != strings.Repeat("进", 95)+"…" || choices[1].Goal != "发布 核对" || choices[2].Goal != choices[1].Goal {
		t.Fatal("lost a duplicate title or truncated by bytes")
	}
	dir, err := handoffDir(false)
	must(t, err)
	indexes, err := filepath.Glob(filepath.Join(dir, "here-*.json"))
	must(t, err)
	if len(indexes) != 1 {
		t.Fatal("expected exactly one folder index")
	}
	before, err := os.ReadFile(indexes[0])
	must(t, err)
	for _, private := range []string{"NO_EXPORT", project, "发布", ordinary.Code, fileOnly.Code} {
		if bytes.Contains(before, []byte(private)) {
			t.Fatal("extra data in discovery index")
		}
	}
	expectHere(t, c, b, a)
	after, err := os.ReadFile(indexes[0])
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("discovery rewrote the index")
	}

	// An explicit code can still be used from a different working directory.
	t.Chdir(t.TempDir())
	other := saveHereNote(t, "other", false)
	_, err = runHandoff(t, "", "forget", b.Code, "--approved")
	must(t, err)
	expectHere(t, other)
	t.Chdir(project)
	expectHere(t, c, a)
	if _, err = runHandoff(t, "", "open", b.Code, "--approved"); err == nil {
		t.Fatal("forgotten note still available")
	}
	for _, v := range []handoffResult{c, a} {
		_, err = runHandoff(t, "", "forget", v.Code, "--approved")
		must(t, err)
	}
	expectHere(t)
	if _, err = os.Lstat(indexes[0]); !os.IsNotExist(err) {
		t.Fatal("empty index left behind")
	}
	for _, v := range []handoffResult{ordinary, fileOnly, other} {
		_, err = runHandoff(t, "", "open", v.Code, "--approved")
		must(t, err)
	}
}

func TestHandoffHereDirectoryIdentity(t *testing.T) {
	useHome(t)
	base := t.TempDir()
	original := filepath.Join(base, "project")
	renamed := filepath.Join(base, "renamed")
	copyPath := filepath.Join(base, "copy")
	must(t, os.Mkdir(original, 0700))
	t.Chdir(original)
	must(t, os.WriteFile(hereTestFile, []byte("same"), 0600))
	plain := saveHereNote(t, "private", false)
	files := saveHereNote(t, "versioned", true)
	expectHere(t, files, plain)
	// A second t.Chdir would keep original open for cleanup, blocking its
	// rename on Windows. The first t.Chdir already restores the working directory.
	must(t, os.Chdir(base))
	must(t, os.CopyFS(copyPath, os.DirFS(original)))
	t.Chdir(copyPath)
	expectHere(t)
	must(t, os.Rename(original, renamed))
	t.Chdir(renamed)
	expectHere(t)
	must(t, os.Mkdir(original, 0700))
	t.Chdir(original)
	expectHere(t)
	for _, v := range []handoffResult{plain, files} {
		result, err := runHandoff(t, "", "open", v.Code, "--approved")
		must(t, err)
		if result.State != "different_folder" || result.Note != nil || result.Code != "" || result.Created != 0 || len(result.Choices) != 0 {
			t.Fatal("a matching path must not show a different folder's work")
		}
		for _, args := range [][]string{
			{"open", v.Code, "--moved"},
			{"open", v.Code, "--moved", "--moved", "--approved"},
			{"open", v.Code, "--approved", "--moved"},
			{"check", v.Code, "--moved", "--approved"},
			{"forget", v.Code, "--moved", "--approved"},
		} {
			if _, err := runHandoff(t, "", args...); err == nil {
				t.Fatal("invalid recovery accepted")
			}
		}
		result, err = runHandoff(t, "", "open", v.Code, "--moved", "--approved")
		must(t, err)
		if result.State != "open" || result.Note == nil {
			t.Fatal("lost exact code after rename")
		}
	}
}

func TestHandoffHereExpiry(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		first := saveHereNote(t, "first", false)
		time.Sleep(24 * time.Hour)
		last := saveHereNote(t, "second", false)
		time.Sleep(6*24*time.Hour - time.Millisecond)
		expectHere(t, last, first)
		time.Sleep(time.Millisecond)
		expectHere(t, last)
		if _, err := runHandoff(t, "", "open", first.Code, "--moved", "--approved"); err != errHandoffExpired {
			t.Fatal("manual recovery must respect expiry")
		}
		_, err := runHandoff(t, "", "forget", first.Code, "--approved")
		must(t, err)
		expectHere(t, last)
		time.Sleep(24 * time.Hour)
		expectHere(t)
		fresh := saveHereNote(t, "new", false)
		expectHere(t, fresh)
	})
}

func TestHandoffHereMisplacedIndex(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	first := saveHereNote(t, "NO_EXPORT_source", false)
	dir, err := handoffDir(false)
	must(t, err)
	paths, err := filepath.Glob(filepath.Join(dir, "here-*.json"))
	must(t, err)
	if len(paths) != 1 {
		t.Fatal("missing index")
	}
	src := paths[0]
	t.Chdir(t.TempDir())
	second := saveHereNote(t, "current", false)
	// This unlisted note has the correct folder marker from --files, but
	// its owner did not grant discovery. The marker alone must not suffice.
	must(t, os.WriteFile(hereTestFile, []byte("fixture"), 0600))
	ordinary, err := runHandoff(t, hereInput("NO_EXPORT_unlisted", true), "save", "--files", "--approved")
	must(t, err)
	paths, err = filepath.Glob(filepath.Join(dir, "here-*.json"))
	must(t, err)
	if len(paths) != 2 {
		t.Fatal("index not scoped by directory")
	}
	dest := paths[0]
	if dest == src {
		dest = paths[1]
	}
	foreign, err := os.ReadFile(src)
	must(t, err)
	original, err := os.ReadFile(dest)
	must(t, err)
	var local handoffIndex
	must(t, json.Unmarshal(original, &local))
	// A wrong pointer after a valid local row must not leak a partial result.
	indexBytes := func(codes ...string) []byte {
		data, err := json.Marshal(handoffIndex{Marker: local.Marker, Codes: codes})
		must(t, err)
		return data
	}
	initial, err := os.ReadDir(dir)
	must(t, err)
	for _, data := range [][]byte{
		foreign, indexBytes(first.Code, second.Code), indexBytes(ordinary.Code, second.Code),
		indexBytes(second.Code, second.Code), indexBytes("PFH-" + newReviewCode()), []byte("{"),
	} {
		must(t, os.WriteFile(dest, data, 0600))
		if _, err = runHandoff(t, "", "here", "--approved"); err == nil {
			t.Error("accepted misplaced or damaged index")
		}
		if _, err = runHandoff(t, hereInput("new", false), "save", "--here", "--approved"); err == nil {
			t.Error("claimed successful discovery against an unusable index")
		}
		got, err := os.ReadFile(dest)
		must(t, err)
		after, err := os.ReadDir(dir)
		must(t, err)
		if !bytes.Equal(got, data) || len(initial) != len(after) {
			t.Error("overwrote bad index or left an inaccessible note")
		}
	}
	must(t, os.WriteFile(dest, original, 0600))
	expectHere(t, second)
}

func TestHandoffHereForgetDamagedIndex(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	a := saveHereNote(t, "NO_EXPORT_private", false)
	b := saveHereNote(t, "second", false)
	dir, err := handoffDir(false)
	must(t, err)
	paths, err := filepath.Glob(filepath.Join(dir, "here-*.json"))
	must(t, err)
	if len(paths) != 1 {
		t.Fatal("missing index")
	}
	must(t, os.WriteFile(paths[0], []byte("{"), 0600))
	var out bytes.Buffer
	must(t, handoffCommand(t.Context(), []string{"forget", a.Code, "--approved"}, nil, &out))
	var fields map[string]any
	must(t, json.Unmarshal(out.Bytes(), &fields))
	if fields["state"] != "forgotten" || fields["index_warning"] != true || strings.Contains(out.String(), "NO_EXPORT") {
		t.Fatal("missing safe index warning")
	}
	if _, err = os.Lstat(handoffPath(dir, a.Code)); !os.IsNotExist(err) {
		t.Fatal("approved record still on disk")
	}
	_, err = runHandoff(t, "", "open", b.Code, "--approved")
	must(t, err)
}

func TestHandoffHereConcurrent(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	type outcome struct {
		result  handoffResult
		context string
		err     error
	}
	const n = 8
	done := make(chan outcome, n)
	write := func(i int) {
		body := fmt.Sprintf("NO_EXPORT_%d", i)
		input := strings.Replace(hereInput("same goal", false), "NO_EXPORT_context", body, 1)
		v, err := runHandoff(t, input, "save", "--here", "--approved")
		done <- outcome{v, body, err}
	}
	want := map[string]string{}
	for i := range n {
		go write(i)
	}
	for range n {
		r := <-done
		must(t, r.err)
		want[r.result.Code] = r.context
	}
	first := hereChoices(t)
	if len(first) != n || len(want) != n {
		t.Fatal("lost a concurrent save")
	}
	for i := range n / 2 {
		go write(i + n)
		delete(want, first[i].Code)
		go func(code string) {
			v, err := runHandoff(t, "", "forget", code, "--approved")
			done <- outcome{v, "", err}
		}(first[i].Code)
	}
	for range n {
		r := <-done
		must(t, r.err)
		if r.result.State == "saved" {
			want[r.result.Code] = r.context
		}
	}
	choices := hereChoices(t)
	if len(choices) != n || len(want) != n {
		t.Fatal("concurrent deletion lost another save")
	}
	for _, row := range choices {
		v, err := runHandoff(t, "", "open", row.Code, "--approved")
		must(t, err)
		if row.Goal != "same goal" || v.Note == nil || v.Note.Context != want[row.Code] {
			t.Fatal("stale or unexpected code")
		}
	}
}
