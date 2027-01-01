//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Filtered rows may reveal exactly the same preview fields as a plain lookup.
// Compare the actual wire format so new fields cannot escape via decoding.
func expectHereFiles(t *testing.T, paths []string, want ...handoffChoice) {
	t.Helper()
	expectHandoffPaths(t, "--files", paths, want...)
}

func expectHandoffPaths(t *testing.T, flag string, paths []string, want ...handoffChoice) {
	t.Helper()
	var out bytes.Buffer
	input := strings.NewReader(noteFilesInput(false, paths...))
	must(t, handoffCommand(t.Context(), []string{"here", flag, "--approved"}, input, &out))
	var got handoffResult
	fields := strictInputFields(out.Bytes(), 1<<20, &got)
	if fields == nil || !fields.only("state", "choices", "source_notice") ||
		!strings.Contains(got.Notice, "every requested") || !strings.Contains(got.Notice, "versions") {
		t.Fatal("missing file search scope or unexpected output")
	}
	if flag == "--patch" && (!strings.Contains(got.Notice, "staged") || bytes.Contains(out.Bytes(), []byte("NO_EXPORT"))) {
		t.Fatal("unexpected disclosure or missing staged search scope")
	}
	if len(want) == 0 {
		if got.State != "empty" || fields["choices"] != nil {
			t.Fatal("unrelated handoff surfaced")
		}
		return
	}
	raw, err := json.Marshal(want)
	must(t, err)
	if got.State != "found" || !bytes.Equal(raw, fields["choices"]) || !strings.Contains(got.Notice, "ask which") {
		t.Fatal("wrong or overbroad choices, or missing ambiguity guidance")
	}
}

func TestHandoffHereFiles(t *testing.T) {
	useHome(t)
	project := t.TempDir()
	t.Chdir(project)
	const client = "客户/周报.md"
	const team = "内部/周报.md"
	const extra = "客户/NO_EXPORT.csv"
	const title = "周五周报复核"
	for _, dir := range []string{"客户", "内部"} {
		must(t, os.Mkdir(dir, 0700))
	}
	all := []string{client, extra, "明细.csv", "café.txt"}
	for _, name := range append(all, team) {
		must(t, os.WriteFile(name, []byte("NO_EXPORT_data"), 0600))
	}
	save := func(files ...string) handoffResult {
		t.Helper()
		body := strings.Replace(noteFilesInput(true, files...), "NO_EXPORT", title, 1)
		note, err := runHandoff(t, body, "save", "--here", "--files", "--approved")
		must(t, err)
		return note
	}
	first := save(all...)
	internal := save(team, extra)
	later := save(client)
	plain := saveHereNote(t, title, false)
	saveNoteFiles(t, client)
	choices := expectHere(t, plain, later, internal, first)
	before := reportStore(t)
	// A renamed or missing file must remain discoverable by its original name.
	must(t, os.Remove(client))
	expectHereFiles(t, []string{client}, choices[1], choices[3])
	expectHereFiles(t, []string{extra, client}, choices[3])
	expectHereFiles(t, []string{all[3], all[2], all[1], all[0]}, choices[3])
	for _, names := range [][]string{{client, team}, {"周报.md"}, {"客户/周报.MD"}, {"客户/周报"}, {"cafe\u0301.txt"}} {
		expectHereFiles(t, names)
	}
	if _, err := runHandoff(t, noteFilesInput(false, client), "check", first.Code, "--approved"); err != errHandoffVersions {
		t.Fatal("discovery weakened full selection for check")
	}
	if !maps.Equal(before, reportStore(t)) {
		t.Fatal("search changed stored notes or index")
	}
	t.Chdir(t.TempDir())
	expectHereFiles(t, []string{client})
	t.Chdir(project)
	_, err := runHandoff(t, reportFixture, "report", first.Code, "--approved")
	must(t, err)
	list, err := runHandoff(t, "", "here", "--approved")
	must(t, err)
	expectHereFiles(t, []string{client, extra}, list.Choices[3])
	_, err = runHandoff(t, "", "forget", first.Code, "--approved")
	must(t, err)
	expectHereFiles(t, []string{client}, choices[1])
}

func TestHandoffHereFilesInput(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"here", "--files"}, {"here", "--approved", "--files"}, {"here", "--files", "--files", "--approved"},
		{"here", "--files", "--patch", "--approved"}, {"here", "--files", "--approved", "--approved"},
	} {
		if _, err := runHandoff(t, noteFilesInput(false, hereTestFile), args...); err == nil {
			t.Fatal("accepted missing approval or mixed flags")
		}
	}
	for _, in := range []string{
		"", "{}", `{"files":[]}`, `{"files":null}`, `{"files":["x"],"goal":"y"}`, `{"Files":["x"]}`,
		`{"files":["x"],"files":["y"]}`, `{"files":["x"]}{}`, `{"files":["x",null]}`,
		noteFilesInput(false, "a", "b", "c", "d", "e"), noteFilesInput(false, "a", "Ａ"),
		noteFilesInput(false, "../NO_EXPORT"), noteFilesInput(false, ".hidden"), noteFilesInput(false, "/x"),
		noteFilesInput(false, "./x"), noteFilesInput(false, "d\\x"), strings.Repeat(" ", handoffLimit) + noteFilesInput(false, "x"),
	} {
		if _, err := runHandoff(t, in, "here", "--files", "--approved"); err == nil {
			t.Fatal("invalid file lookup")
		}
	}
	expectHereFiles(t, []string{hereTestFile})
	path, err := defaultPath()
	must(t, err)
	if _, err := os.Lstat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("first lookup created local state")
	}
}

func TestHandoffHereFilesExpiry(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	must(t, os.WriteFile(hereTestFile, []byte("fixture"), 0600))
	synctest.Test(t, func(t *testing.T) {
		original := saveHereNote(t, "one", true)
		time.Sleep(7*24*time.Hour - time.Millisecond)
		row := expectHere(t, original)[0]
		expectHereFiles(t, []string{hereTestFile}, row)
		time.Sleep(time.Millisecond)
		expectHereFiles(t, []string{hereTestFile})
	})
}

func TestHandoffHereFilesExcludesPatch(t *testing.T) {
	in, payload := verifiedDayRequest(t)
	code := saveForNextChat(t, payload)
	t.Setenv("PATH", t.TempDir())
	list, err := runHandoff(t, "", "here", "--approved")
	must(t, err)
	if len(list.Choices) != 1 || !list.Choices[0].HasPatchSnapshot || list.Choices[0].Code != code {
		t.Fatal("missing staged handoff in the default list")
	}
	expectHereFiles(t, in.Files)
}

func TestHandoffHerePatch(t *testing.T) {
	in, payload := verifiedDayRequest(t, patchNeighbor)
	save := func() string {
		h, err := runHandoff(t, payload, "save", "--here", "--patch", "--approved")
		must(t, err)
		if !h.HasPatchSnapshot || h.FileCount != 2 {
			t.Fatal("need two staged files")
		}
		return h.Code
	}
	a := save()
	note, err := runHandoff(t, noteFilesInput(true, in.Files...), "save", "--here", "--files", "--approved")
	must(t, err)
	b := save()
	items, err := runHandoff(t, "", "here", "--approved")
	must(t, err)
	if len(items.Choices) != 3 || items.Choices[0].Code != b || items.Choices[1].Code != note.Code || items.Choices[2].Code != a {
		t.Fatal("three separate local notes expected")
	}
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("PATH", t.TempDir())
	first, second := items.Choices[0], items.Choices[2]
	must(t, os.Remove(patchDoc))
	for _, names := range [][]string{{patchDoc}, {patchNeighbor}, {patchNeighbor, patchDoc}, in.Files} {
		expectHandoffPaths(t, "--patch", names, first, second)
		expectHereFiles(t, names, items.Choices[1])
	}
	for _, names := range [][]string{{filepath.Base(patchDoc)}, {strings.ToLower(patchDoc)}, {patchDoc, "other"}, {patchNeighbor, "other"}} {
		expectHandoffPaths(t, "--patch", names)
	}
	if _, err := runHandoff(t, noteFilesInput(false, patchDoc), "check", a, "--patch", "--working", "--approved"); err == nil {
		t.Fatal("finding by a subset cannot authorize a partial comparison")
	}
	_, err = runHandoff(t, "", "forget", b, "--approved")
	must(t, err)
	expectHandoffPaths(t, "--patch", in.Files, second)
	dir, err := handoffDir(false)
	must(t, err)
	must(t, os.WriteFile(handoffReplyPath(dir, a), []byte("{}"), 0600))
	expectHandoffPaths(t, "--patch", in.Files)
}

func TestHandoffHerePatchScope(t *testing.T) {
	in, payload := verifiedDayRequest(t)
	code := saveForNextChat(t, payload)
	dir, err := handoffDir(false)
	must(t, err)
	record, err := readHandoff(dir, code, time.Now().UnixMilli())
	must(t, err)
	q := handoffSearch{files: in.Files, patch: true}
	expired, err := q.list(dir, record.Workspace, record.Expires)
	must(t, err)
	if expired.State != "empty" {
		t.Fatal("expired review discoverable")
	}
	t.Chdir(t.TempDir())
	expectHandoffPaths(t, "--patch", in.Files)
}

func TestHandoffHerePatchInput(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	expectHandoffPaths(t, "--patch", []string{"src/order.go"})
	valid := noteFilesInput(false, patchDoc)
	for _, args := range [][]string{
		{"here", "--patch"}, {"here", "--patch", "--patch", "--approved"}, {"here", "--approved", "--patch"},
		{"here", "--patch", "--files", "--approved"}, {"here", "--patch", "--working", "--approved"},
	} {
		if _, err := runHandoff(t, valid, args...); err == nil {
			t.Fatal("mixed flags or absent consent")
		}
	}
	for _, bad := range []string{"", "{}", `{"files":[]}`, `{"files":["x"],"files":["x"]}`, `{"files":["x"],"revision":1}`,
		valid + valid, noteFilesInput(false, "a", "b", "c", "d", "e"), noteFilesInput(false, ".secret"),
		noteFilesInput(false, "keys/app.pem"), noteFilesInput(false, "credentials.json"),
		noteFilesInput(false, "x", "X"), noteFilesInput(false, "../NO_EXPORT")} {
		if _, err := runHandoff(t, bad, "here", "--patch", "--approved"); err == nil {
			t.Fatal("accepted invalid or sensitive input")
		}
	}
}
