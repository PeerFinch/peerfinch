//go:build !devicecheck

package main

import (
	"errors"
	"maps"
	"os"
	"testing"
)

func TestHandoffForgetOpenRecordWindows(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	note := saveHereNote(t, "checkout", false)
	_, err := runHandoff(t, reportFixture, "report", note.Code, "--approved")
	must(t, err)
	before := reportStore(t)
	dir, err := handoffDir(false)
	must(t, err)
	// Go opens this file with shared read/write access but no delete sharing.
	held, err := os.Open(handoffPath(dir, note.Code))
	must(t, err)
	_, failure := runHandoff(t, "", "forget", note.Code, "--approved")
	must(t, held.Close())
	if !errors.Is(failure, errHandoffStore) || !maps.Equal(reportStore(t), before) {
		t.Fatal("blocked deletion lost the index, note or report")
	}
	page, err := runHandoff(t, "", "here", "--approved")
	must(t, err)
	if len(page.Choices) != 1 || page.Choices[0].Code != note.Code || page.Choices[0].Revision != 1 {
		t.Fatal("reported task disappeared after a blocked deletion")
	}
	result, err := runHandoff(t, "", "forget", note.Code, "--approved")
	must(t, err)
	if result.State != "forgotten" || result.IndexWarning || len(reportStore(t)) != 0 {
		t.Fatal("retry did not remove the complete task")
	}
}
