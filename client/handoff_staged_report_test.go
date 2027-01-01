//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func saveStagedReportFixture(t *testing.T, files ...string) string {
	t.Helper()
	note, err := runHandoff(t, noteFilesInput(true, files...), "save", "--here", "--files", "--approved")
	must(t, err)
	pin := pinHandoff(t, note.Code, files...)
	_, err = runHandoff(t, pin.testInput(files...), "report", note.Code, "--files", "--approved")
	must(t, err)
	return note.Code
}

func stagedReportInput(revision int, files ...string) string {
	raw, _ := json.Marshal(handoffFileCheck{Files: files, Revision: revision})
	return string(raw)
}

func expectStagedReport(t *testing.T, code, input, state string, revision int, want ...handoffComparison) {
	t.Helper()
	var out bytes.Buffer
	must(t, handoffCommand(t.Context(), []string{"check", code, "--staged-report", "--approved"}, strings.NewReader(input), &out))
	var got handoffResult
	fields := strictInputFields(out.Bytes(), handoffLimit, &got)
	versions, err := json.Marshal(want)
	must(t, err)
	if len(fields) != 4 || !fields.only("state", "revision", "versions", "source_notice") ||
		got.Revision != revision || got.State != state || !bytes.Equal(fields["versions"], versions) ||
		!strings.Contains(got.Notice, "tests") || strings.Contains(out.String(), code) ||
		strings.Contains(out.String(), "NO_EXPORT") || stagedObjectText.MatchString(out.String()) {
		t.Fatalf("unexpected staged comparison or extra data, wanted %s at revision %d", state, revision)
	}
}

func TestHandoffStagedReportSelectedBytes(t *testing.T) {
	newStagedRepo(t)
	const source, test = "src/购物车 [2].go", "checks/cart_test.go"
	stagedWrite(t, source, "NO_EXPORT old\n")
	stagedWrite(t, test, "NO_EXPORT tests\n")
	stagedWrite(t, "unrelated", "NO_EXPORT extra\n")
	stagedGit(t, "add", "-A")
	// The original note and index both have the old source. Only the
	// selected report records the fix. A later text update has no bytes.
	note, err := runHandoff(t, noteFilesInput(true, source, test), "save", "--here", "--files", "--approved")
	must(t, err)
	stagedWrite(t, source, "NO_EXPORT fixed\n")
	pin := pinHandoff(t, note.Code, source, test)
	_, err = runHandoff(t, pin.testInput(source, test), "report", note.Code, "--files", "--approved")
	must(t, err)
	_, err = runHandoff(t, reportInput(1), "report", note.Code, "--approved")
	must(t, err)

	t.Setenv("CODEX_THREAD_ID", resumeThread)
	compare := func(revision int, state, file string) {
		t.Helper()
		expectStagedReport(t, note.Code, stagedReportInput(revision, test, source), state, revision,
			handoffComparison{source, file}, handoffComparison{test, "same_bytes"})
	}
	compare(1, "different_staged_bytes", "different_bytes")
	stagedGit(t, "add", "--", "src")
	compare(1, "same_staged_bytes", "same_bytes")
	stagedWrite(t, source, "NO_EXPORT unrelated later edit\n")
	pin = pinHandoff(t, note.Code, source, test)
	_, err = runHandoff(t, pin.testInput(test, source), "report", note.Code, "--files", "--approved")
	must(t, err)
	// Even a directory replacing the file in the working tree is irrelevant.
	must(t, os.Remove(source))
	must(t, os.Mkdir(source, 0700))
	before := reportStore(t)
	compare(1, "same_staged_bytes", "same_bytes")
	compare(3, "different_staged_bytes", "different_bytes")
	if !reflect.DeepEqual(before, reportStore(t)) {
		t.Fatal("read changed report storage")
	}
}

func TestHandoffStagedReportIncomplete(t *testing.T) {
	newStagedRepo(t)
	stagedWrite(t, "a", "NO_EXPORT saved\n")
	stagedWrite(t, "b", "NO_EXPORT another\n")
	code := saveStagedReportFixture(t, "a", "b")
	check := func() {
		t.Helper()
		expectStagedReport(t, code, stagedReportInput(1, "a", "b"), "unverified", 1,
			handoffComparison{"a", "unverified"}, handoffComparison{"b", "unverified"})
	}
	stagedGit(t, "add", "--", "a")
	check() // No index entry for b. No partial match for a.
	for _, content := range []string{"", "NO_EXPORT\x00binary", strings.Repeat("z", stagedLimit+1), strings.Repeat("y", handoffFileLimit+1)} {
		stagedWrite(t, "b", content)
		stagedGit(t, "add", "--", "b")
		check()
	}
	stagedWrite(t, "b", "NO_EXPORT another\n")
	stagedGit(t, "add", "--", "b")
	must(t, os.Remove(stagedObjectPath(t, ":b")))
	check()
	t.Setenv("PATH", t.TempDir())
	check()
}

func TestHandoffStagedReportDeletion(t *testing.T) {
	v := handoffVersion{Label: "a", SHA256: hash([]byte("NO_EXPORT"))}
	report := handoffReport{Revision: 1, Versions: []handoffVersion{v}}
	for _, change := range []stagedChange{
		{Path: "a", Status: "D"}, {Path: "a", Status: "D", afterSHA256: v.SHA256},
		{Path: "a", Status: "M"}, {Path: "b", Status: "M", afterSHA256: v.SHA256},
	} {
		got := stagedReportComparison(report, []stagedChange{change})
		if got.State != "unverified" || len(got.Versions) != 1 || got.Versions[0].State != "unverified" {
			t.Fatal("missing staged bytes produced a comparison")
		}
	}
}

func TestHandoffStagedReportConsent(t *testing.T) {
	newStagedRepo(t)
	stagedWrite(t, "a", "NO_EXPORT\n")
	stagedGit(t, "add", "--", "a")
	code := saveStagedReportFixture(t, "a")
	input := stagedReportInput(1, "a")
	for _, cmd := range []string{
		"check " + code + " --staged-report", "check invalid --staged-report --approved",
		"check " + code + " --staged-report --pin --approved", "check " + code + " --patch --staged-report --approved",
		"check " + code + " --staged-report --staged-report --approved", "open " + code + " --staged-report --approved",
	} {
		var out bytes.Buffer
		if handoffCommand(t.Context(), strings.Fields(cmd), stagedTrapReader{}, &out) == nil || out.Len() != 0 {
			t.Fatal("accepted invalid approval or flags")
		}
	}
	reject := func(id, body string) {
		t.Helper()
		_, err := runHandoff(t, body, "check", id, "--staged-report", "--approved")
		if err == nil || strings.Contains(err.Error(), id) {
			t.Fatal("accepted unavailable selection or exposed code")
		}
	}
	for _, body := range []string{
		"", "{}", input + "{}", input + "\xff", strings.Repeat(" ", handoffLimit) + input,
		noteFilesInput(false, "a"), stagedReportInput(1, "A"), stagedReportInput(1, "a", "b"),
		stagedReportInput(1, "a", "a"), stagedReportInput(1, "a", "b", "c", "d", "e"),
		stagedReportInput(1, "../a"), stagedReportInput(1, "secrets.txt"), stagedReportInput(1, ".git/index"),
		`{"files":["a"],"revision":1,"revision":1}`, `{"files":["a"],"revision":1,"\u0066iles":["a"]}`,
		`{"files":["a"],"Revision":1}`, `{"files":["a"],"revision":1,"working":false}`,
		`{"files":null,"revision":1}`, `{"files":[],"revision":1}`, `{"files":[null],"revision":1}`,
	} {
		reject(code, body)
	}
	for _, rev := range []string{"0", "-1", "2", "null", "true", "1.0", "1e0", `"1"`, "18446744073709551616"} {
		reject(code, `{"files":["a"],"revision":`+rev+"}")
	}
	for _, name := range []string{code + ".go", "PFR-" + strings.Repeat("1", 32), strings.Repeat("a", 64)} {
		_, err := runHandoff(t, stagedReportInput(1, name), "check", code, "--staged-report", "--approved")
		if !errors.Is(err, errPatchCompareName) {
			t.Fatal("code or digest in filename not rejected before lookup")
		}
	}
	unlisted := saveNoteFiles(t, "a")
	reject(unlisted, input)
	plain := saveHereNote(t, "NO_EXPORT", false)
	_, err := runHandoff(t, reportFixture, "report", plain.Code, "--approved")
	must(t, err)
	reject(plain.Code, input)
	_, err = runHandoff(t, reportInput(1), "report", code, "--approved")
	must(t, err)
	reject(code, stagedReportInput(2, "a")) // Never substitute revision 1.
	t.Run("other folder", func(t *testing.T) {
		t.Chdir(t.TempDir())
		reject(code, input)
	})
	dir, err := handoffDir(false)
	must(t, err)
	attachment := handoffReplyPath(dir, code)
	must(t, os.WriteFile(attachment, []byte("NO_EXPORT"), 0600))
	reject(code, input)
	must(t, os.Remove(attachment))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	if handoffCommand(ctx, []string{"check", code, "--staged-report", "--approved"}, stagedTrapReader{}, &out) == nil || out.Len() != 0 {
		t.Fatal("canceled comparison returned data")
	}
	lock := filepath.Join(dir, ".members.lock")
	must(t, os.Remove(lock))
	reject(code, input)
	if _, err := os.Lstat(lock); !os.IsNotExist(err) {
		t.Fatal("comparison recreated a missing lock")
	}
}

func TestHandoffStagedReportExpiryAndForget(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	stagedWrite(t, "a", "NO_EXPORT\n")
	synctest.Test(t, func(t *testing.T) {
		code := saveStagedReportFixture(t, "a")
		time.Sleep(7 * 24 * time.Hour)
		check := func(want error) {
			t.Helper()
			_, err := runHandoff(t, stagedReportInput(1, "a"), "check", code, "--staged-report", "--approved")
			if !errors.Is(err, want) {
				t.Fatal("unavailable note returned a comparison", err)
			}
		}
		check(errHandoffExpired)
		_, err := runHandoff(t, "", "forget", code, "--approved")
		must(t, err)
		check(errHandoffUnavailable)
	})
}

func TestHandoffStagedReportEmptiedFile(t *testing.T) {
	newStagedRepo(t)
	stagedWrite(t, "second", "NO_EXPORT old\n")
	stagedCommit(t)
	stagedWrite(t, "first", "NO_EXPORT normal\n")
	stagedWrite(t, "second", "")
	code := saveStagedReportFixture(t, "first", "second")
	stagedGit(t, "add", "--", "first", "second")
	// Removing every byte is an M, not a D. Empty text is outside this
	// comparison's scope even if the report also recorded an empty file.
	expectStagedReport(t, code, stagedReportInput(1, "first", "second"), "unverified", 1,
		handoffComparison{"first", "unverified"}, handoffComparison{"second", "unverified"})
}

// Unchanged tests are part of what would be committed even when only the
// implementation has a staged diff. Working-tree edits are never evidence.
func TestHandoffStagedReportUnchangedCompanion(t *testing.T) {
	newStagedRepo(t)
	const source, test = "payment.py", "test_payment.py"
	stagedWrite(t, source, "NO_EXPORT old\n")
	stagedWrite(t, test, "NO_EXPORT test\n")
	stagedCommit(t)
	stagedWrite(t, source, "NO_EXPORT fix\n")
	code := saveStagedReportFixture(t, source, test)
	in := stagedReportInput(1, test, source)
	check := func(state, file string) {
		t.Helper()
		expectStagedReport(t, code, in, state, 1,
			handoffComparison{source, file}, handoffComparison{test, "same_bytes"})
	}
	check("different_staged_bytes", "different_bytes") // Neither path changed in the index.
	stagedGit(t, "add", "--", source)
	check("same_staged_bytes", "same_bytes")
	stagedWrite(t, source, "NO_EXPORT unstaged\n")
	must(t, os.Remove(test))
	check("same_staged_bytes", "same_bytes")
	if _, err := patchChanges(t.Context(), []string{source, test}); err == nil {
		t.Fatal("patch review accepted an unchanged companion")
	}
	rejectStaged(t, source, test)
	stagedGit(t, "reset", "-q", "HEAD", "--", source)
	check("different_staged_bytes", "different_bytes")
}

// The changed implementation and the unchanged companion must both be
// verifiable. A healthy working copy must never substitute for index bytes.
func TestHandoffStagedReportUnsupportedIndex(t *testing.T) {
	const source, test = "payment.py", "test_payment.py"
	for _, tc := range []struct{ name, indexed string }{
		{"empty", ""}, {"binary", "x\x00y"}, {"escape", "x\x1by"}, {"invalid-utf8", "x\xffy"},
		{"over-limit", strings.Repeat("b", handoffFileLimit+1)},
		{"symlink", "target"}, {"submodule", "placeholder"}, {"missing", "missing"},
		{"deleted", "deleted"}, {"untracked", ""}, {"intent", ""}, {"conflict", "conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newStagedRepo(t)
			stagedWrite(t, source, "NO_EXPORT old\n")
			if tc.name != "untracked" && tc.name != "intent" {
				stagedWrite(t, test, tc.indexed)
			}
			stagedCommit(t)
			stagedWrite(t, test, "NO_EXPORT healthy working file\n")
			switch tc.name {
			case "symlink", "submodule":
				entry := "120000," + stagedGit(t, "rev-parse", ":"+test)
				if tc.name == "submodule" {
					entry = "160000," + stagedGit(t, "rev-parse", "HEAD")
				}
				stagedGit(t, "update-index", "--cacheinfo", entry+","+test)
				stagedGit(t, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "mode")
			case "deleted":
				stagedGit(t, "rm", "-q", "--cached", "--", test)
			case "intent":
				stagedGit(t, "add", "-N", "--", test)
			case "conflict":
				id := stagedGit(t, "rev-parse", ":"+test)
				other := stagedGit(t, "rev-parse", ":"+source)
				cmd := exec.CommandContext(t.Context(), "git", "update-index", "--index-info")
				cmd.Stdin = strings.NewReader("0 " + strings.Repeat("0", len(id)) + "\t" + test + "\n100644 " + id + " 2\t" + test + "\n100644 " + other + " 3\t" + test + "\n")
				must(t, cmd.Run())
			}
			stagedWrite(t, source, "NO_EXPORT fixed\n")
			stagedGit(t, "add", "--", source)
			if tc.name == "missing" {
				must(t, os.Remove(stagedObjectPath(t, ":"+test)))
			}
			code := saveStagedReportFixture(t, source, test)
			expectStagedReport(t, code, stagedReportInput(1, source, test), "unverified", 1,
				handoffComparison{source, "unverified"}, handoffComparison{test, "unverified"})
		})
	}
}

func TestHandoffStagedReportUnchangedLargeLiteral(t *testing.T) {
	newStagedRepo(t)
	const path = "checks/支付 [2].py"
	stagedWrite(t, path, strings.Repeat("a", stagedLimit+1))
	stagedWrite(t, "checks/支付 2.py", "NO_EXPORT sibling\n")
	stagedCommit(t)
	stagedWrite(t, "payment.py", "NO_EXPORT implementation\n")
	stagedGit(t, "add", "--", "payment.py")
	code := saveStagedReportFixture(t, path, "payment.py")
	expectStagedReport(t, code, stagedReportInput(1, "payment.py", path), "same_staged_bytes", 1,
		handoffComparison{path, "same_bytes"}, handoffComparison{"payment.py", "same_bytes"})
}

func TestReportIndexRecords(t *testing.T) {
	for _, size := range []int{40, 64} {
		otherSize := 40
		if size == 40 {
			otherSize = 64
		}
		a, b := strings.Repeat("a", size), strings.Repeat("b", size)
		first, second := "100644 "+a+" 0\ta\x00", "100755 "+b+" 0\tb\x00"
		raw := ":100644 100644 " + b + " " + a + " M\x00a\x00"
		parse := func(diff, index string) ([]stagedChange, error) {
			return reportIndexRecords([]byte(diff), []byte(index), []string{"b", "a"})
		}
		entries, err := parse(raw, first+second)
		must(t, err)
		if len(entries) != 2 || entries[0].Status != "M" || entries[1].Status != reportUnchanged || entries[1].after != b {
			t.Fatal("failed to bind the exact selected index entries")
		}
		mode := ":100755 100644 " + a + " " + a + " M\x00a\x00"
		if entries, err := parse(mode, first+second); err != nil || len(entries) != 2 || entries[0].AfterMode != "100644" || entries[0].before != entries[0].after {
			t.Fatal("mode-only change should compare bytes")
		}
		for _, view := range []stagedView{stagedConnected, stagedNearby} {
			if _, err := stagedRecords([]byte(mode), []string{"a"}, view); err == nil {
				t.Fatal("accepted a mode-only patch")
			}
		}
		for _, bad := range []string{mode + mode, strings.Replace(mode, "100755", "100644", 1), strings.Replace(mode, "100755", "120000", 1), strings.Replace(mode, " M", " D", 1)} {
			if got, err := parse(bad, first+second); err == nil || got != nil {
				t.Fatal("accepted a duplicate or invalid mode-only change")
			}
		}
		for _, bad := range []string{first, first + second + second, first + first, second + first, first + strings.TrimSuffix(second, "\x00"),
			first + strings.Replace(second, "\tb", "\tb/child", 1), first + strings.Replace(second, " 0\t", " 1\t", 1),
			first + strings.Replace(second, "100755", "120000", 1), first + strings.Replace(second, b, strings.Repeat("0", size), 1),
			first + strings.Replace(second, b, b[:8], 1), first + strings.Replace(second, b, strings.Repeat("b", otherSize), 1)} {
			if got, err := parse(raw, bad); err == nil || got != nil {
				t.Fatal("accepted malformed or unexpected index entries")
			}
		}
		for _, bad := range []string{raw + raw, strings.TrimSuffix(raw, "\x00"), strings.Replace(raw, "\x00a\x00", "\x00other\x00", 1),
			strings.Replace(raw, " 100644 ", " 100755 ", 1), strings.Replace(raw, a, strings.Repeat("c", size), 1),
			":100644 000000 " + b + " " + strings.Repeat("0", size) + " D\x00a\x00"} {
			if got, err := parse(bad, first+second); err == nil || got != nil {
				t.Fatal("accepted a diff inconsistent with the selected index")
			}
		}
	}
}
