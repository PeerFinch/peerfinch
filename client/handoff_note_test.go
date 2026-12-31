//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const handoffFixture = `{"goal":"NO_EXPORT","context":"保留两个草稿","next":"核对版本"}`

func runHandoff(t *testing.T, input string, args ...string) (handoffResult, error) {
	t.Helper()
	var out bytes.Buffer
	var result handoffResult
	err := handoffCommand(t.Context(), args, strings.NewReader(input), &out)
	if err != nil {
		if out.Len() != 0 || strings.Contains(err.Error(), "NO_EXPORT") {
			t.Error("failed command disclosed input")
		}
		return result, err
	}
	return result, json.Unmarshal(out.Bytes(), &result)
}

func TestHandoffCLI(t *testing.T) {
	// Run the actual CLI entry point in a fresh process for every operation.
	if len(os.Args) >= 4 && os.Args[2] == "--" && os.Args[3] == "handoff" && os.Getenv("PF_TEST_HANDOFF_CLI") == "1" {
		os.Args = append([]string{os.Args[0]}, os.Args[3:]...)
		main()
		os.Exit(0)
	}
	useHome(t)
	project := t.TempDir()
	t.Chdir(project)
	must(t, os.Mkdir("mobile", 0700))
	must(t, os.WriteFile("mobile/name.txt", []byte("NO_FILE_CONTENT"), 0600))
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	path, err := defaultPath()
	must(t, err)
	root := filepath.Dir(path)
	exe, err := os.Executable()
	must(t, err)
	call := func(input, expected string, args ...string) handoffResult {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), exe, append([]string{"-test.run=^TestHandoffCLI$", "--", "handoff"}, args...)...)
		cmd.Env = append(os.Environ(), "PF_TEST_HANDOFF_CLI=1")
		cmd.Stdin = strings.NewReader(input)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if expected == "" {
			if err == nil || cmd.ProcessState.ExitCode() != 1 || stdout.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), "NO_EXPORT") || strings.Contains(stderr.String(), project) {
				t.Fatal("missing or unsafe CLI failure")
			}
			return handoffResult{}
		}
		must(t, err)
		raw := stdout.String()
		if stderr.Len() != 0 || strings.Contains(raw, "NO_FILE_CONTENT") || strings.Contains(raw, project) || expected != "open" && (strings.Contains(raw, "NO_EXPORT") || strings.Contains(raw, hash([]byte("NO_FILE_CONTENT")))) {
			t.Fatal("private note or fingerprint outside open")
		}
		var result handoffResult
		must(t, json.Unmarshal(stdout.Bytes(), &result))
		if result.State != expected {
			t.Fatal("unexpected state")
		}
		return result
	}
	call(handoffFixture, "", "save")
	call("", "", "open", "NO_EXPORT", "--approved")
	if _, err = os.Lstat(root); !os.IsNotExist(err) {
		t.Fatal("invalid input wrote configuration")
	}
	v := `{"files":["mobile/name.txt"]}`
	input := strings.TrimSuffix(handoffFixture, "}") + "," + v[1:]
	call(input, "", "save", "--approved")
	call(input, "", "save", "--files")
	a := call(input, "saved", "save", "--files", "--approved")
	if !handoffCode.MatchString(a.Code) || a.Created <= 0 || a.Expires-a.Created != 7*24*60*60*1000 || a.Note != nil {
		t.Fatal("bad receipt")
	}
	for _, line := range []string{a.PasteZH, a.PasteEN} {
		if strings.Count(line, a.Code) != 1 || !strings.HasSuffix(line, " "+handoffGuide) || strings.ContainsAny(line, "\r\n") || strings.Contains(line, "mobile/") {
			t.Fatal("bad paste prompt")
		}
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	opened := call("", "open", "open", a.Code, "--approved")
	if opened.Note == nil || opened.Note.Goal != "NO_EXPORT" || len(opened.Note.Versions) != 1 || opened.Note.Versions[0].Label != "mobile/name.txt" || opened.VersionState != "unchecked" || opened.Notice == "" || opened.Created != a.Created || opened.Expires != a.Expires {
		t.Fatal("wrong note")
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	call(`{"versions":[{"label":"mobile/name.txt","sha256":"`+hash([]byte("NO_FILE_CONTENT"))+`"}]}`, "", "check", a.Code, "--approved")
	checked := call(v, "checked", "check", a.Code, "--approved")
	if checked.VersionState != "unchanged" || checked.Note != nil || checked.Notice == "" {
		t.Fatal("wrong check")
	}
	must(t, os.WriteFile("mobile/name.txt", []byte("NEW_FILE_BYTES"), 0600))
	if call(v, "checked", "check", a.Code, "--approved").VersionState != "changed" {
		t.Fatal("did not reread file")
	}
	must(t, os.Remove("mobile/name.txt"))
	if call(v, "checked", "check", a.Code, "--approved").VersionState != "incomplete" {
		t.Fatal("missed deletion")
	}
	if call("", "open", "open", a.Code, "--approved").VersionState != "unchecked" {
		t.Fatal("check changed the note")
	}
	call("", "", "forget", a.Code)
	call("", "forgotten", "forget", a.Code, "--approved")
	call("", "", "open", a.Code, "--approved")
	children, err := os.ReadDir(root)
	must(t, err)
	if len(children) != 1 || children[0].Name() != "handoffs-v1" {
		t.Fatal("created a profile or account")
	}
}

func TestHandoffValidation(t *testing.T) {
	useHome(t)
	code := "PFH-" + newReviewCode()
	for _, args := range [][]string{nil, {"save"}, {"save", "--approved", "--approved"}, {"save", code, "--approved"}, {"open", code}, {"open", "../NO_EXPORT", "--approved"}, {"check", code}, {"forget", code}, {"forget", code, "--approved", "--approved"}, {"list", "--approved"}} {
		if _, err := runHandoff(t, handoffFixture, args...); !errors.Is(err, errHandoffInput) {
			t.Fatalf("accepted %q", args)
		}
	}
	bad := []string{"", handoffFixture + "{}", handoffFixture + "\xff", strings.Repeat(" ", handoffLimit) + handoffFixture,
		`{"goal":"x","context":"y"}`, `{"goal":"x","context":"y","next":" "}`,
		strings.Replace(handoffFixture, "NO_EXPORT", strings.Repeat("x", 8192), 1),
		strings.Replace(handoffFixture, "{", `{"goal":"other",`, 1),
		strings.Replace(handoffFixture, "{", `{"Goal":"other",`, 1),
		strings.Replace(handoffFixture, "{", `{"versions":null,`, 1),
		strings.Replace(handoffFixture, "{", `{"files":[],`, 1),
		strings.Replace(handoffFixture, "{", `{"versions":[{"label":"name","sha256":"`+hash(nil)+`"}],`, 1)}
	for i, input := range bad {
		if _, err := runHandoff(t, input, "save", "--approved"); err == nil {
			t.Fatalf("bad note %d accepted", i)
		}
	}
	if _, err := handoffDir(false); !errors.Is(err, errHandoffUnavailable) {
		t.Fatal("invalid input had side effects")
	}
	input := strings.Replace(handoffFixture, "NO_EXPORT", strings.Repeat("<", 8192-len("保留两个草稿核对版本")), 1)
	a, err := runHandoff(t, input, "save", "--approved")
	must(t, err)
	_, err = runHandoff(t, "", "open", a.Code, "--approved")
	must(t, err)
}

func TestHandoffExpiry(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		a, err := runHandoff(t, handoffFixture, "save", "--approved")
		must(t, err)
		time.Sleep(7*24*time.Hour - time.Millisecond)
		got, err := runHandoff(t, "", "open", a.Code, "--approved")
		must(t, err)
		if got.VersionState != "none" {
			t.Fatal("invented a version")
		}
		if _, err = runHandoff(t, `{"files":["a.txt"]}`, "check", a.Code, "--approved"); err == nil {
			t.Fatal("compared absent versions")
		}
		time.Sleep(time.Millisecond)
		for _, op := range []string{"open", "check"} {
			if _, err = runHandoff(t, `{"files":["a.txt"]}`, op, a.Code, "--approved"); !errors.Is(err, errHandoffExpired) {
				t.Fatal("read an expired note")
			}
		}
		_, err = runHandoff(t, "", "forget", a.Code, "--approved")
		must(t, err)
	})
}

func TestHandoffPrivateStorage(t *testing.T) {
	useHome(t)
	a, err := runHandoff(t, handoffFixture, "save", "--approved")
	must(t, err)
	b, err := runHandoff(t, handoffFixture, "save", "--approved")
	must(t, err)
	dir, err := handoffDir(false)
	must(t, err)
	x, y := handoffPath(dir, a.Code), handoffPath(dir, b.Code)
	raw, err := os.ReadFile(x)
	must(t, err)
	if bytes.Contains(raw, []byte(a.Code)) || strings.Contains(x, a.Code) {
		t.Fatal("stored the locator")
	}
	must(t, os.WriteFile(x, bytes.ReplaceAll(raw, []byte("NO_EXPORT"), []byte("tampered")), 0600))
	reject := func() {
		t.Helper()
		for _, op := range []string{"open", "forget"} {
			if _, err := runHandoff(t, "", op, a.Code, "--approved"); err == nil {
				t.Fatal("accepted unsafe record")
			}
		}
	}
	reject()
	_, err = runHandoff(t, "", "open", b.Code, "--approved")
	must(t, err)
	other, err := os.ReadFile(y)
	must(t, err)
	must(t, os.WriteFile(x, other, 0600))
	reject()
	must(t, os.WriteFile(x, raw, 0600))
	if runtime.GOOS != "windows" {
		for _, path := range []string{x, dir, filepath.Dir(dir)} {
			st, err := os.Lstat(path)
			must(t, err)
			if !privateAccountDir(st) {
				t.Fatal("not private")
			}
			must(t, os.Chmod(path, st.Mode().Perm()|0044))
			reject()
			must(t, os.Chmod(path, st.Mode().Perm()))
		}
		must(t, os.Rename(x, x+".old"))
		must(t, os.Symlink(x+".old", x))
		reject()
		must(t, os.Remove(x))
		must(t, os.Rename(dir, dir+".old"))
		must(t, os.Symlink(dir+".old", dir))
		if _, err = runHandoff(t, handoffFixture, "save", "--approved"); err == nil {
			t.Fatal("followed a directory link")
		}
		if _, err = runHandoff(t, "", "open", b.Code, "--approved"); err == nil {
			t.Fatal("followed a directory link")
		}
	}
}

func TestHandoffConcurrent(t *testing.T) {
	useHome(t)
	type saved struct {
		id     int
		result handoffResult
		err    error
	}
	const n = 8
	ch := make(chan saved, n)
	for i := range n {
		go func() {
			r, err := runHandoff(t, strings.Replace(handoffFixture, "NO_EXPORT", fmt.Sprint(i), 1), "save", "--approved")
			ch <- saved{i, r, err}
		}()
	}
	notes := map[string]string{}
	for range n {
		item := <-ch
		must(t, item.err)
		notes[item.result.Code] = fmt.Sprint(item.id)
	}
	if len(notes) != n {
		t.Fatal("lost a concurrent note")
	}
	for code, want := range notes {
		r, err := runHandoff(t, "", "open", code, "--approved")
		must(t, err)
		if r.Note == nil || r.Note.Goal != want {
			t.Fatal("notes crossed")
		}
	}
}
