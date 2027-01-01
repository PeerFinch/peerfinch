//go:build linux && !devicecheck

package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// Observe the actual files, including a second checkout with matching names.
// A correct JSON reply alone cannot establish that the wrong file stayed closed.
func watchNoteFile(t *testing.T, name string) func(bool) {
	t.Helper()
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM) {
		t.Skip("inotify unavailable")
	}
	must(t, err)
	t.Cleanup(func() { _ = unix.Close(fd) })
	_, err = unix.InotifyAddWatch(fd, name, unix.IN_ACCESS|unix.IN_OPEN)
	must(t, err)
	return func(want bool) {
		t.Helper()
		var buf [4096]byte
		n, err := unix.Read(fd, buf[:])
		if err != nil && !errors.Is(err, unix.EAGAIN) {
			t.Fatal(err)
		}
		if (n > 0) != want {
			t.Fatalf("unexpected access to %s, expected access %t", name, want)
		}
	}
}

func TestHandoffReadScope(t *testing.T) {
	useHome(t)
	project, other := t.TempDir(), t.TempDir()
	t.Chdir(project)
	for _, name := range []string{"x", "y", filepath.Join(other, "x")} {
		must(t, os.WriteFile(name, []byte("same"), 0600))
	}
	selected := watchNoteFile(t, "x")
	neighbor := watchNoteFile(t, "y")
	second := watchNoteFile(t, filepath.Join(other, "x"))
	for _, args := range [][]string{{"save", "--files"}, {"save", "--approved"}} {
		if _, err := runHandoff(t, noteFilesInput(true, "x"), args...); err == nil {
			t.Fatal("implicit read grant")
		}
	}
	selected(false)
	code := saveNoteFiles(t, "x")
	selected(true)
	_, err := runHandoff(t, "", "open", code, "--approved")
	must(t, err)
	if _, err = runHandoff(t, noteFilesInput(false, "x"), "check", code); err == nil {
		t.Fatal("implicit check grant")
	}
	if _, err = runHandoff(t, noteFilesInput(false, "y"), "check", code, "--approved"); err == nil {
		t.Fatal("wrong selected file")
	}
	selected(false)
	_, err = runHandoff(t, noteFilesInput(false, "x"), "check", code, "--approved")
	must(t, err)
	selected(true)
	t.Chdir(other)
	result, err := runHandoff(t, noteFilesInput(false, "x"), "check", code, "--approved")
	must(t, err)
	if result.VersionState != "different_folder" {
		t.Fatal("did not stop at the workspace boundary")
	}
	_, err = runHandoff(t, "", "forget", code, "--approved")
	must(t, err)
	selected(false)
	second(false)
	neighbor(false)
}

func TestHandoffExactReplyReadScope(t *testing.T) {
	f := exactFriendExchange(t, Send)
	later := f.r
	later.Message.ID, later.Message.Text = randomID(), "later response"
	storePageEntry(t, f.a, "inbox", later)
	broken := f.a.file("sent", randomID())
	must(t, os.WriteFile(broken, []byte("unrelated"), 0600))
	question := watchNoteFile(t, f.a.file("sent", f.q.Message.ID))
	answer := watchNoteFile(t, f.a.file("inbox", f.r.Message.ID))
	other := watchNoteFile(t, f.a.file("inbox", later.Message.ID))
	unrelated := watchNoteFile(t, broken)
	labels := watchNoteFile(t, filepath.Join(f.a.aliasDir(), aliasFile))
	friend := watchNoteFile(t, f.b.file("sent", f.r.Message.ID))
	check := func(selected bool) {
		t.Helper()
		question(selected)
		answer(selected)
		other(false)
		unrelated(false)
		labels(false)
		friend(false)
	}
	code := f.save(t)
	check(true)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	_, err := runHandoff(t, "", "here", "--approved")
	must(t, err)
	_, err = runHandoff(t, "", "open", code, "--approved")
	must(t, err)
	if _, err := runHandoff(t, "", "open", code, "--reply", "--approved"); err == nil {
		t.Fatal("exact answer selected as latest")
	}
	check(false)
	f.check(t, code, true)
	check(true)
	must(t, f.a.policy(f.b.self.Name, Free))
	f.check(t, code, false)
	check(false)
}

func TestHandoffReportReadScope(t *testing.T) {
	useHome(t)
	project, other := t.TempDir(), t.TempDir()
	t.Chdir(project)
	for _, name := range []string{"x", "y", "z", filepath.Join(other, "x"), filepath.Join(other, "y")} {
		must(t, os.WriteFile(name, []byte("same"), 0600))
	}
	note, err := runHandoff(t, noteFilesInput(true, "x", "y"), "save", "--here", "--files", "--approved")
	must(t, err)
	private := saveNoteFiles(t, "x", "y")
	x, y := watchNoteFile(t, "x"), watchNoteFile(t, "y")
	neighbor := watchNoteFile(t, "z")
	otherX, otherY := watchNoteFile(t, filepath.Join(other, "x")), watchNoteFile(t, filepath.Join(other, "y"))
	pin := pinHandoff(t, note.Code, "x", "y")
	x(true)
	y(true)
	neighbor(false)
	body := pin.testInput("x", "y")
	deny := func(input, code string, args ...string) {
		t.Helper()
		if _, err := runHandoff(t, input, append([]string{"report", code}, args...)...); err == nil {
			t.Fatal("accepted invalid report or file scope")
		}
		x(false)
		y(false)
		neighbor(false)
		otherX(false)
		otherY(false)
	}
	before := reportStore(t)
	for _, flag := range [][]string{{"--pin"}, {"--pin", "--pin", "--approved"}, {"--files", "--approved"}} {
		if _, err := runHandoff(t, noteFilesInput(false, "x", "y"), append([]string{"check", note.Code}, flag...)...); err == nil {
			t.Fatal("pin accepted invalid flags")
		}
	}
	if _, err := runHandoff(t, noteFilesInput(false, "x", "y"), "check", private, "--pin", "--approved"); err == nil {
		t.Fatal("pin accepted an unindexed note")
	}
	deny(reportInput(0, "x", "y"), note.Code, "--files", "--approved")
	deny(body, note.Code, "--files")
	deny(body, note.Code, "--approved")
	deny(body, private, "--files", "--approved")
	for _, input := range []string{
		reportFixture, reportInput(0, "x"), pin.testInput("x", "z"), pin.testInput("x", "y", "z"),
		reportInput(0, "x", "x"), reportInput(0, "x", "./y"), reportInput(1, "x", "y"),
		strings.Replace(body, "NO_EXPORT_evidence", " ", 1), `{"files":["z"],` + body[1:],
	} {
		deny(input, note.Code, "--files", "--approved")
	}
	t.Chdir(other)
	deny(body, note.Code, "--files", "--approved")
	deny(reportFixture, note.Code, "--approved")
	t.Chdir(project)
	if !reflect.DeepEqual(before, reportStore(t)) {
		t.Fatal("rejected requests changed the handoff store")
	}
	first, err := runHandoff(t, body, "report", note.Code, "--files", "--approved")
	must(t, err)
	x(true)
	y(true)
	neighbor(false)
	_, err = runHandoff(t, reportInput(1), "report", note.Code, "--approved")
	must(t, err)
	x(false)
	y(false)
	before = reportStore(t)
	retry, err := runHandoff(t, pin.testInput("y", "x"), "report", note.Code, "--files", "--approved")
	must(t, err)
	if retry.State != "already_reported" || retry.Revision != first.Revision || retry.ReportedAt != first.ReportedAt {
		t.Fatal("lost original receipt when retrying the same selection")
	}
	x(false)
	y(false)
	deny(strings.Replace(body, pin.ExpectedSnapshot, strings.Repeat("b", 64), 1), note.Code, "--files", "--approved")
	deny(strings.Replace(body, "NO_EXPORT_done", "different", 1), note.Code, "--files", "--approved")
	deny(reportInput(1, "x", "y"), note.Code, "--files", "--approved")
	t.Chdir(other)
	deny(body, note.Code, "--files", "--approved")
	if !reflect.DeepEqual(before, reportStore(t)) {
		t.Fatal("a replay or conflict rewrote stored history")
	}
}

func TestHandoffHereFilesReadScope(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	must(t, os.Mkdir(".git", 0700))
	for _, file := range []string{"report", "appendix", "other", ".git/index"} {
		must(t, os.WriteFile(file, []byte("fixture"), 0600))
	}
	saved, err := runHandoff(t, noteFilesInput(true, "report", "appendix"), "save", "--here", "--files", "--approved")
	must(t, err)
	listing, err := runHandoff(t, "", "here", "--approved")
	must(t, err)
	if len(listing.Choices) != 1 || listing.Choices[0].Code != saved.Code {
		t.Fatal("missing fixture")
	}
	report := watchNoteFile(t, "report")
	extra := watchNoteFile(t, "appendix")
	other := watchNoteFile(t, "other")
	index := watchNoteFile(t, ".git/index")
	expectHereFiles(t, []string{"report"}, listing.Choices[0])
	expectHereFiles(t, []string{"other"})
	report(false)
	extra(false)
	other(false)
	index(false)
}

func TestHandoffHereFilesMissingFolder(t *testing.T) {
	useHome(t)
	project := t.TempDir()
	t.Chdir(project)
	must(t, os.Remove(project))
	_, err := runHandoff(t, noteFilesInput(false, "NO_EXPORT.md"), "here", "--files", "--approved")
	if err == nil || !strings.Contains(err.Error(), "folder") || errors.Is(err, errHandoffFile) {
		t.Fatalf("a list-only search should explain the missing folder, got %v", err)
	}
}

func TestHandoffReportRevisionReadScope(t *testing.T) {
	useHome(t)
	project, other := t.TempDir(), t.TempDir()
	t.Chdir(project)
	for _, name := range []string{"x", "y", "z", filepath.Join(other, "x")} {
		must(t, os.WriteFile(name, []byte("same"), 0600))
	}
	note, err := runHandoff(t, noteFilesInput(true, "x", "y"), "save", "--here", "--files", "--approved")
	must(t, err)
	pin := pinHandoff(t, note.Code, "x", "y")
	_, err = runHandoff(t, pin.testInput("x", "y"), "report", note.Code, "--files", "--approved")
	must(t, err)
	_, err = runHandoff(t, reportInput(1), "report", note.Code, "--approved")
	must(t, err)
	x, y := watchNoteFile(t, "x"), watchNoteFile(t, "y")
	neighbor, elsewhere := watchNoteFile(t, "z"), watchNoteFile(t, filepath.Join(other, "x"))
	const input = `{"files":["x","y"],"revision":1}`
	deny := func(body string, args ...string) {
		t.Helper()
		if _, err := runHandoff(t, body, args...); err == nil {
			t.Fatal("accepted an invalid revision, scope or operation")
		}
		x(false)
		y(false)
		neighbor(false)
		elsewhere(false)
	}
	for _, value := range []string{"0", "-1", "2", "3", "1.0", "1e0", "null", "false", `"1"`, "18446744073709551616", `1,"revision":1`, `1,"Revision":1`} {
		deny(strings.Replace(input, ":1}", ":"+value+"}", 1), "check", note.Code, "--approved")
	}
	for _, files := range []string{`"x"`, `"x","z"`, `"x","x"`, `"x","y","z"`} {
		deny(strings.Replace(input, `"x","y"`, files, 1), "check", note.Code, "--approved")
	}
	deny(input, "check", note.Code)
	deny(input, "check", note.Code, "--pin", "--approved")
	deny(input, "check", note.Code, "--patch", "--approved")
	deny(input, "here", "--files", "--approved")
	deny(`{"revision":1,`+noteFilesInput(true, "x", "y")[1:], "save", "--here", "--files", "--approved")
	t.Chdir(other)
	deny(input, "check", note.Code, "--approved")
	t.Chdir(project)
	_, err = runHandoff(t, input, "check", note.Code, "--approved")
	must(t, err)
	x(true)
	y(true)
	neighbor(false)
	elsewhere(false)
}

func TestHandoffHerePatchReadScope(t *testing.T) {
	in, payload := verifiedDayRequest(t, patchNeighbor)
	saved, err := runHandoff(t, payload, "save", "--here", "--patch", "--approved")
	must(t, err)
	found, err := runHandoff(t, "", "here", "--approved")
	must(t, err)
	rows := found.Choices
	if len(rows) != 1 || rows[0].Code != saved.Code {
		t.Fatal("missing staged review")
	}
	file := watchNoteFile(t, patchDoc)
	neighbor := watchNoteFile(t, patchNeighbor)
	index := watchNoteFile(t, ".git/index")
	expectHandoffPaths(t, "--patch", in.Files[:1], rows[0])
	expectHandoffPaths(t, "--patch", []string{"lib/other.go"})
	file(false)
	neighbor(false)
	index(false)
}
