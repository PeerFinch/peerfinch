//go:build !devicecheck

package main

import (
	"errors"
	"maps"
	"os"
	"testing"
)

func TestHandoffForgetFailurePreservesOrder(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	first := saveHereNote(t, "first", false)
	middle := saveHereNote(t, "middle", false)
	last := saveHereNote(t, "last", false)
	dir, err := handoffDir(false)
	must(t, err)
	rec, err := readHandoff(dir, middle.Code, last.Created)
	must(t, err)
	before := reportStore(t)
	_, err = forgetHandoff(dir, middle.Code, rec, last.Created, func(path string) error {
		expectHere(t, last, first)
		return os.ErrPermission
	})
	if !errors.Is(err, errHandoffStore) || !maps.Equal(reportStore(t), before) {
		t.Fatal("failed deletion changed the original index or notes")
	}
	expectHere(t, last, middle, first)
	// If the record disappeared independently, do not restore a stale row
	// that would prevent the other notes from being listed.
	_, err = forgetHandoff(dir, middle.Code, rec, last.Created, func(path string) error {
		must(t, os.Remove(path))
		return os.ErrNotExist
	})
	if !errors.Is(err, errHandoffStore) {
		t.Fatal("unexpected success for a missing record")
	}
	expectHere(t, last, first)
}
