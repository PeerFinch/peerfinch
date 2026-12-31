//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func noteFilesInput(save bool, files ...string) string {
	list, _ := json.Marshal(files)
	prefix := "{"
	if save {
		prefix = strings.TrimSuffix(handoffFixture, "}") + ","
	}
	return prefix + `"files":` + string(list) + "}"
}

func saveNoteFiles(t *testing.T, files ...string) string {
	t.Helper()
	result, err := runHandoff(t, noteFilesInput(true, files...), "save", "--files", "--approved")
	must(t, err)
	if result.State != "saved" || !handoffCode.MatchString(result.Code) {
		t.Fatal("missing file handoff receipt")
	}
	return result.Code
}

func TestHandoffVersionSelection(t *testing.T) {
	useHome(t)
	project := filepath.Join(t.TempDir(), "PRIVATE_ROOT")
	must(t, os.Mkdir(project, 0700))
	t.Chdir(project)
	const left, right = "mobile/name.txt", "desktop/name.txt"
	for _, dir := range []string{"mobile", "desktop"} {
		must(t, os.Mkdir(dir, 0700))
		must(t, os.WriteFile(dir+"/name.txt", []byte("FILE_CONTENT_"+dir), 0600))
	}
	code := saveNoteFiles(t, left, right)
	dir, err := handoffDir(false)
	must(t, err)
	path := handoffPath(dir, code)
	stored, err := os.ReadFile(path)
	must(t, err)
	if bytes.Contains(stored, []byte("PRIVATE_ROOT")) || bytes.Contains(stored, []byte("FILE_CONTENT_")) {
		t.Fatal("stored an absolute path or file contents")
	}
	open, err := runHandoff(t, "", "open", code, "--approved")
	must(t, err)
	if open.Note == nil || open.VersionState != "unchecked" || len(open.Note.Versions) != 2 {
		t.Fatal("missing selected files")
	}
	labels := map[string]string{}
	for _, v := range open.Note.Versions {
		labels[v.Label] = v.SHA256
	}
	if labels[left] != hash([]byte("FILE_CONTENT_mobile")) || labels[right] != hash([]byte("FILE_CONTENT_desktop")) {
		t.Fatal("mixed up same-name files or fingerprints")
	}
	check := func(overall, first, second string) {
		t.Helper()
		got, err := runHandoff(t, noteFilesInput(false, right, left), "check", code, "--approved")
		must(t, err)
		rows := map[string]string{}
		for _, v := range got.Versions {
			rows[v.Label] = v.State
		}
		if got.State != "checked" || got.VersionState != overall || got.Note != nil || len(got.Versions) != 2 ||
			!maps.Equal(rows, map[string]string{left: first, right: second}) {
			t.Fatalf("expected %s, %s/%s. Got %s, %v", overall, first, second, got.VersionState, rows)
		}
	}
	check("unchanged", "unchanged", "unchanged")
	for _, bad := range []string{
		`{}`, `{"files":null}`, `{"files":[]}`, `{"files":["mobile/name.txt"],"files":["desktop/name.txt","mobile/name.txt"]}`,
		noteFilesInput(false, left), noteFilesInput(false, right, right), noteFilesInput(false, left, right, "other"),
		noteFilesInput(false, left, "Desktop/name.txt"), noteFilesInput(false, "./"+left, right), noteFilesInput(true, left, right),
		`{"files":["mobile/name.txt","desktop/name.txt"],"versions":[]}`,
	} {
		if _, err := runHandoff(t, bad, "check", code, "--approved"); err == nil {
			t.Fatal("accepted a different selection or extra data")
		}
	}
	// Equal length and mtime cannot substitute for rereading the approved bytes.
	info, err := os.Stat(left)
	must(t, err)
	must(t, os.WriteFile(left, []byte("FILE_CONTENT_MOBILE"), 0600))
	must(t, os.Chtimes(left, info.ModTime(), info.ModTime()))
	check("changed", "changed", "unchanged")
	must(t, os.Remove(right))
	check("incomplete", "changed", "missing")
	must(t, os.WriteFile(right, []byte("different"), 0600))
	must(t, os.Rename("mobile", "moved"))
	check("incomplete", "missing", "changed")
	must(t, os.Remove(right))
	check("incomplete", "missing", "missing")
	current, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(stored, current) {
		t.Fatal("checking rewrote saved versions")
	}
}

func TestHandoffFileInput(t *testing.T) {
	useHome(t)
	base := t.TempDir()
	project := filepath.Join(base, "project")
	must(t, os.Mkdir(project, 0700))
	must(t, os.WriteFile(filepath.Join(base, "a"), []byte("outside"), 0600))
	t.Chdir(project)
	must(t, os.Mkdir("src", 0700))
	must(t, os.Mkdir(".hidden", 0700))
	all := []string{"a", "b", "c", "d", "e", "src/file.txt", ".hidden/name", "src/.secret", "Ａ", "A", "café", "cafe\u0301"}
	for _, name := range all {
		must(t, os.WriteFile(name, []byte("fixture"), 0600))
	}
	if runtime.GOOS != "windows" {
		// These names can exist on disk here. A missing file must not be
		// the reason a non-portable or ambiguous spelling is rejected.
		for _, name := range []string{"src\\file.txt", "C:a", "NO_EXPORT\n.txt"} {
			must(t, os.WriteFile(name, []byte("fixture"), 0600))
		}
	}
	bad := []string{
		handoffFixture, strings.Replace(handoffFixture, "{", `{"files":[],`, 1),
		strings.Replace(handoffFixture, "{", `{"files":null,`, 1),
		strings.Replace(handoffFixture, "{", `{"files":["a"],"files":["b"],`, 1),
		strings.Replace(handoffFixture, "{", `{"files":["a"],"versions":[{"label":"a","sha256":"`+hash(nil)+`"}],`, 1),
		noteFilesInput(true, all[:5]...), noteFilesInput(true, "a", "a"), noteFilesInput(true, "a", "A"),
		noteFilesInput(true, "a", "Ａ"), noteFilesInput(true, "café", "cafe\u0301"),
	}
	for _, name := range []string{"", "a/", "src", "missing", ".hidden/name", "src/.secret", "src/./file.txt", "src//file.txt",
		"./a", "src/../a", "../a", filepath.Join(project, "a"), "src\\file.txt", "C:a", "C:/x", "NO_EXPORT\n.txt"} {
		bad = append(bad, noteFilesInput(true, name))
	}
	for i, input := range bad {
		if _, err := runHandoff(t, input, "save", "--files", "--approved"); err == nil {
			t.Fatalf("accepted invalid selection %d", i)
		}
	}
	if root, err := handoffDir(false); err == nil {
		saved, err := filepath.Glob(filepath.Join(root, "*.json"))
		must(t, err)
		if len(saved) != 0 {
			t.Fatal("created a record for invalid selection")
		}
	}
	for _, args := range [][]string{{"save", "--files"}, {"save", "--approved"}, {"save", "--files", "--files", "--approved"}} {
		if _, err := runHandoff(t, noteFilesInput(true, "a"), args...); err == nil {
			t.Fatal("missing or duplicate approval")
		}
	}
	saveNoteFiles(t, all[:4]...)
}

func TestHandoffDifferentFolder(t *testing.T) {
	useHome(t)
	// Same directory name, same relative path and identical file contents.
	var roots []string
	for range 2 {
		root := filepath.Join(t.TempDir(), "same")
		must(t, os.Mkdir(root, 0700))
		must(t, os.WriteFile(filepath.Join(root, "x"), []byte("same"), 0600))
		roots = append(roots, root)
	}
	t.Chdir(roots[0])
	code := saveNoteFiles(t, "x")
	t.Chdir(roots[1])
	check := func() {
		t.Helper()
		got, err := runHandoff(t, noteFilesInput(false, "x"), "check", code, "--approved")
		must(t, err)
		if got.State != "checked" || got.VersionState != "different_folder" || len(got.Versions) != 0 || got.Note != nil {
			t.Fatal("compared a different folder")
		}
	}
	check()
	must(t, os.Remove("x"))
	must(t, os.Mkdir("x", 0700))
	check()
}

func TestHandoffFileSizeAndLinks(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	const name = "src/file"
	must(t, os.Mkdir("src", 0700))
	must(t, os.WriteFile(name, nil, 0600))
	must(t, os.Truncate(name, 8<<20))
	code := saveNoteFiles(t, name)
	check := func(mustFail bool) {
		t.Helper()
		result, err := runHandoff(t, noteFilesInput(false, name), "check", code, "--approved")
		if !mustFail {
			must(t, err)
			if result.VersionState != "unchanged" {
				t.Fatal("wrong 8 MiB comparison")
			}
			return
		}
		if err == nil {
			t.Fatal("checked unsafe file")
		}
		if _, err = runHandoff(t, noteFilesInput(true, name), "save", "--files", "--approved"); err == nil {
			t.Fatal("saved unsafe file")
		}
	}
	check(false)
	must(t, os.Truncate(name, (8<<20)+1))
	check(true)
	must(t, os.Remove(name))
	must(t, os.Mkdir(name, 0700))
	check(true)
	if runtime.GOOS == "windows" {
		return
	}
	must(t, os.Remove(name))
	must(t, os.WriteFile("src/target", []byte("private"), 0600))
	must(t, os.Symlink("target", name))
	check(true)
	must(t, os.Remove(name))
	must(t, os.Rename("src/target", name))
	must(t, os.Rename("src", "data"))
	must(t, os.Symlink("data", "src"))
	check(true)
}
