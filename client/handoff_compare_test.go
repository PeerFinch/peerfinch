//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestHandoffStagedReportNoHistory(t *testing.T) {
	newStagedRepo(t)
	const code, test = "src/票 [1].py", "test/票 [1].py"
	stagedWrite(t, code, "NO_EXPORT v1\n")
	stagedWrite(t, test, "NO_EXPORT test\n")
	stagedWrite(t, "extra", "NO_EXPORT extra\n")
	stagedCommit(t)
	in := noteFilesInput(false, test, code)
	check := func(want string, state string, endings ...string) {
		t.Helper()
		indexBefore, err := os.ReadFile(".git/index")
		must(t, err)
		var out bytes.Buffer
		must(t, handoffCommand(t.Context(), []string{"compare", "--approved"}, strings.NewReader(in), &out))
		var v handoffResult
		fields := strictInputFields(out.Bytes(), handoffLimit, &v)
		expect := []patchFileState{{code, state}, {test, "same_bytes"}}
		if len(endings) != 0 {
			if len(fields) != 4 || !reflect.DeepEqual(v.LineEndingsOnly, endings) || !strings.Contains(v.Notice, "CRLF") {
				t.Fatal("missing line ending explanation")
			}
			delete(fields, "line_endings_only")
		}
		if len(fields) != 3 || !fields.only("working_files", "state", "source_notice") || !reflect.DeepEqual(v.WorkingFiles, expect) || v.State != want ||
			strings.Contains(v.Notice, "Line endings may differ") || strings.Contains(out.String(), "NO_EXPORT") || stagedObjectText.MatchString(out.String()) {
			t.Fatal("wrong byte comparison or private data in output")
		}
		indexAfter, err := os.ReadFile(".git/index")
		must(t, err)
		if !bytes.Equal(indexBefore, indexAfter) {
			t.Fatal("Git index changed")
		}
		contents, err := os.ReadDir(os.Getenv("HOME"))
		must(t, err)
		if len(contents) > 0 {
			t.Fatal("one-off disk comparison created local state")
		}
	}
	check("same_files", "same_bytes")
	stagedGit(t, "update-index", "--chmod=+x", "--", code)
	check("same_files", "same_bytes")
	stagedGit(t, "update-index", "--chmod=-x", "--", code)
	stagedWrite(t, code, "NO_EXPORT fix\n")
	stagedWrite(t, "extra", "NO_EXPORT changed\n")
	stagedGit(t, "add", "--", "extra")
	check("different_files", "different_bytes")
	stagedGit(t, "add", "--", code)
	check("same_files", "same_bytes")
	stagedWrite(t, code, "NO_EXPORT later\n")
	check("different_files", "different_bytes")
	stagedWrite(t, code, "NO_EXPORT fix\r\n")
	check("different_files", "different_bytes", code)
	must(t, os.Remove(test))
	if _, err := runHandoff(t, in, "compare", "--approved"); err == nil {
		t.Fatal("compared a partial working set")
	}
}

func TestHandoffStagedReportLineEndings(t *testing.T) {
	newStagedRepo(t)
	stagedGit(t, "config", "core.autocrlf", "false")
	const added, content, modified, unchanged = "a/新增 [1].txt", "b", "c", "d"
	// Start CRLF at the last byte of the working reader's 32 KiB block.
	prefix := strings.Repeat("x", (32<<10)-1)
	stagedWrite(t, content, "NO_EXPORT original\n")
	stagedWrite(t, modified, "NO_EXPORT old\n")
	stagedWrite(t, unchanged, prefix+"\nNO_EXPORT end")
	stagedCommit(t)
	stagedWrite(t, added, "NO_EXPORT added\r\n\r\n")
	stagedWrite(t, modified, "NO_EXPORT new\r\nnext\n")
	stagedGit(t, "add", "--", added, modified)
	stagedWrite(t, added, "NO_EXPORT added\n\n")
	stagedWrite(t, content, "NO_EXPORT changed\r\n")
	stagedWrite(t, modified, "NO_EXPORT new\nnext\r\n")
	stagedWrite(t, unchanged, prefix+"\r\nNO_EXPORT end")
	in := noteFilesInput(false, unchanged, modified, content, added)
	var out bytes.Buffer
	must(t, handoffCommand(t.Context(), []string{"compare", "--approved"}, strings.NewReader(in), &out))
	var got handoffResult
	fields := strictInputFields(out.Bytes(), handoffLimit, &got)
	want, err := json.Marshal([]patchFileState{{added, "different_bytes"}, {content, "different_bytes"}, {modified, "different_bytes"}, {unchanged, "different_bytes"}})
	must(t, err)
	if len(fields) != 4 || !fields.only("state", "working_files", "line_endings_only", "source_notice") ||
		got.State != "different_files" || !bytes.Equal(fields["working_files"], want) ||
		!reflect.DeepEqual(got.LineEndingsOnly, []string{added, modified, unchanged}) ||
		strings.Contains(out.String(), "NO_EXPORT") || stagedObjectText.MatchString(out.String()) {
		t.Fatal("wrong per-path line ending comparison, order or disclosure")
	}
}

func TestHandoffStagedReportOtherByteDifferences(t *testing.T) {
	newStagedRepo(t)
	stagedGit(t, "config", "core.autocrlf", "false")
	stagedWrite(t, "a", "NO_EXPORT first\nlast\n")
	stagedWrite(t, "b", "NO_EXPORT first\nlast")
	stagedWrite(t, "c", "NO_EXPORT bare\rCR\n")
	stagedWrite(t, "d", "NO_EXPORT text\n")
	stagedCommit(t)
	check := func(a, b, c, d string) {
		t.Helper()
		stagedWrite(t, "a", a)
		stagedWrite(t, "b", b)
		stagedWrite(t, "c", c)
		stagedWrite(t, "d", d)
		var out bytes.Buffer
		in := noteFilesInput(false, "d", "c", "b", "a")
		must(t, handoffCommand(t.Context(), []string{"compare", "--approved"}, strings.NewReader(in), &out))
		var got handoffResult
		fields := strictInputFields(out.Bytes(), handoffLimit, &got)
		want := []patchFileState{{"a", "different_bytes"}, {"b", "different_bytes"}, {"c", "different_bytes"}, {"d", "different_bytes"}}
		if len(fields) != 3 || !fields.only("state", "working_files", "source_notice") ||
			got.State != "different_files" || !reflect.DeepEqual(got.WorkingFiles, want) || strings.Contains(got.Notice, "line_endings_only") {
			t.Fatal("other byte differences reported as line endings")
		}
	}
	check("NO_EXPORT first\r\nlast", "NO_EXPORT first\r\nlast\n", "NO_EXPORT bare\rCR\r\n", "NO_EXPORT text\x00\xff\r\n")
	check("NO_EXPORT first \r\nlast\r\n", "NO_EXPORT first\r\nlast\r", "NO_EXPORT bareCR\r\n", "NO_EXPORT text\r\r\n")
}

func TestHandoffStagedReportLineEndingChunks(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"\r\n\n\r\nend", hash([]byte("\n\n\nend"))},
		{"\r\n\r\n", hash([]byte("\n\n"))},
		{"a\rb\r\n", ""},
		{"a\r\r\n", ""},
		{"a\r\n\r", ""},
	} {
		for i := 0; i <= len(tc.raw); i++ {
			d := newLFDigest()
			for _, chunk := range []string{tc.raw[:i], "", tc.raw[i:]} {
				if n, err := d.Write([]byte(chunk)); err != nil || n != len(chunk) {
					t.Fatal("normalization interrupted raw byte comparison")
				}
			}
			if d.sum() != tc.want {
				t.Fatalf("incorrect CRLF handling at byte %d of %q", i, tc.raw)
			}
		}
	}
}

func TestHandoffStagedReportNoHistoryUnverified(t *testing.T) {
	newStagedRepo(t)
	stagedWrite(t, "a", "a\n")
	stagedWrite(t, "b", "b\n")
	stagedCommit(t)
	stagedWrite(t, "a", "a\r\n")
	check := func() {
		t.Helper()
		var out bytes.Buffer
		must(t, handoffCommand(t.Context(), []string{"compare", "--approved"}, strings.NewReader(noteFilesInput(false, "a", "b")), &out))
		var v handoffResult
		fields := strictInputFields(out.Bytes(), handoffLimit, &v)
		if len(fields) != 2 || !fields.only("state", "source_notice") || v.State != "unverified" || len(v.WorkingFiles) != 0 {
			t.Fatal("reported a partial match")
		}
	}
	stagedWrite(t, "b", "")
	stagedGit(t, "add", "b")
	check()
	stagedWrite(t, "b", "NO_EXPORT\x00\n")
	stagedGit(t, "add", "b")
	check()
	stagedGit(t, "rm", "-f", "--cached", "b")
	check()
}

func TestHandoffStagedReportNoHistoryConsent(t *testing.T) {
	newStagedRepo(t)
	for _, args := range [][]string{
		{"compare"}, {"compare", "--working", "--approved"},
		{"compare", "--files", "--approved"}, {"compare", "--approved", "--approved"},
		{"compare", "unrelated", "--approved"},
	} {
		var out bytes.Buffer
		if handoffCommand(t.Context(), args, stagedTrapReader{}, &out) == nil || out.Len() != 0 {
			t.Fatal("unexpected flag or approval")
		}
	}
	for _, body := range []string{
		"{}", "{\"Files\":[\"a\"]}", "{\"files\":[]}", "{\"files\":[\"a\"],\"files\":[\"b\"]}",
		stagedReportInput(1, "a"), noteFilesInput(false, "a", "a"), noteFilesInput(false, "b", "B"),
		noteFilesInput(false, "src/.private"), noteFilesInput(false, ".env"), noteFilesInput(false, "credentials.json"),
		noteFilesInput(false, "src/a.pem"), noteFilesInput(false, "../c"), noteFilesInput(false, ".git/HEAD"),
		noteFilesInput(false, strings.Repeat("f", 40)), noteFilesInput(false, "a", "b", "c", "d", "e"),
	} {
		if _, err := runHandoff(t, body, "compare", "--approved"); err == nil {
			t.Fatal("unexpected scope accepted")
		}
	}
}
