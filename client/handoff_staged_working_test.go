//go:build !devicecheck

package main

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestHandoffStagedReportWorking(t *testing.T) {
	newStagedRepo(t)
	const file, other = "src/票 [1].py", "test/票 [1].py"
	stagedWrite(t, file, "NO_EXPORT old\n")
	stagedWrite(t, other, "NO_EXPORT companion\n")
	stagedCommit(t)
	stagedWrite(t, file, "NO_EXPORT fix\n")
	code := saveStagedReportFixture(t, file, other)
	_, err := runHandoff(t, reportInput(1), "report", code, "--approved")
	must(t, err)
	// Reopen from another chat. A later text report has no file versions.
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	before := reportStore(t)
	check := func(state, first, second string) {
		t.Helper()
		var out bytes.Buffer
		in := stagedReportInput(1, other, file)
		must(t, handoffCommand(t.Context(), []string{"check", code, "--staged-report", "--working", "--approved"}, strings.NewReader(in), &out))
		var v handoffResult
		fields := strictInputFields(out.Bytes(), handoffLimit, &v)
		want := []handoffComparison{{file, first}, {other, second}}
		if len(fields) != 5 || !fields.only("state", "revision", "versions", "working_report", "source_notice") ||
			v.State != state || v.Revision != 1 || !reflect.DeepEqual(v.WorkingReport, want) ||
			len(v.Versions) != 2 || strings.Contains(out.String(), "NO_EXPORT") ||
			strings.Contains(out.String(), code) || stagedObjectText.MatchString(out.String()) {
			t.Fatalf("wrong report, order or disclosure, got %s and %v", v.State, v.WorkingReport)
		}
	}
	check("different_staged_bytes", "working_only", "all_same")
	stagedGit(t, "update-index", "--chmod=+x", "--", other)
	check("different_staged_bytes", "working_only", "all_same")
	stagedGit(t, "add", "--", file)
	check("same_staged_bytes", "all_same", "all_same")
	stagedWrite(t, file, "NO_EXPORT new\n")
	check("same_staged_bytes", "index_only", "all_same")
	stagedGit(t, "add", "--", file)
	check("different_staged_bytes", "index_and_working_only", "all_same")
	stagedWrite(t, file, "NO_EXPORT another\n")
	stagedWrite(t, other, "NO_EXPORT edited companion\n")
	check("different_staged_bytes", "all_different", "index_only")
	if !reflect.DeepEqual(before, reportStore(t)) {
		t.Fatal("disk comparison updated report history")
	}
}

func TestHandoffStagedReportWorkingConsent(t *testing.T) {
	newStagedRepo(t)
	stagedWrite(t, "a", "NO_EXPORT a\n")
	stagedWrite(t, "b", "NO_EXPORT b\n")
	stagedCommit(t)
	code := saveStagedReportFixture(t, "a", "b")
	valid := stagedReportInput(1, "a", "b")
	compare := []string{"check", code, "--staged-report", "--working", "--approved"}
	for _, args := range [][]string{
		compare[:4], {"check", code, "--working", "--approved"},
		{"check", code, "--working", "--staged-report", "--approved"},
		{"check", code, "--staged-report", "--working", "--working", "--approved"},
		{"open", code, "--staged-report", "--working", "--approved"},
	} {
		var out bytes.Buffer
		if handoffCommand(t.Context(), args, stagedTrapReader{}, &out) == nil || out.Len() != 0 {
			t.Fatal("accepted wrong flags or approval")
		}
	}
	reject := func(input string) {
		t.Helper()
		var out bytes.Buffer
		if handoffCommand(t.Context(), compare, strings.NewReader(input), &out) == nil || out.Len() > 0 {
			t.Fatal("incomplete or invalid selection returned a comparison")
		}
	}
	reject(stagedReportInput(1, "a"))
	reject(stagedReportInput(0, "a", "b"))
	reject(stagedReportInput(2, "a", "b"))
	reject(stagedReportInput(1, "b", "b"))
	reject(stagedReportInput(1, "a", "c"))
	must(t, os.Remove("b"))
	reject(valid)
	must(t, os.Mkdir("b", 0700))
	reject(valid)
	// Without --working, neither disappearance nor a directory on disk matters.
	expectStagedReport(t, code, valid, "same_staged_bytes", 1, handoffComparison{"a", "same_bytes"}, handoffComparison{"b", "same_bytes"})
}
