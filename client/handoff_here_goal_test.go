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

func goalChoices(t *testing.T, goal string, want ...handoffChoice) {
	t.Helper()
	in, err := json.Marshal(map[string]string{"goal": goal})
	must(t, err)
	var out bytes.Buffer
	must(t, handoffCommand(t.Context(), []string{"here", "--goal", "--approved"}, bytes.NewReader(in), &out))
	var result handoffResult
	fields := strictInputFields(out.Bytes(), 1<<20, &result)
	if fields == nil || !fields.only("state", "choices", "source_notice") ||
		strings.Contains(out.String(), "NO_EXPORT") || !strings.Contains(result.Notice, "broadening") {
		t.Fatal("overbroad goal lookup or missing scope")
	}
	if len(want) == 0 {
		if result.State != "empty" || fields["choices"] != nil {
			t.Fatal("unrelated note surfaced")
		}
		return
	}
	raw, err := json.Marshal(want)
	must(t, err)
	if result.State != "found" || !bytes.Equal(raw, fields["choices"]) || !strings.Contains(result.Notice, "ask which") {
		t.Fatal("incorrect goal result or missing tie guidance")
	}
}

func TestHandoffHereGoal(t *testing.T) {
	useHome(t)
	project := t.TempDir()
	t.Chdir(project)
	t.Setenv("PATH", t.TempDir())
	const title = "库存 Café"
	// Private and other-folder notes with identical goals stay out.
	_, err := runHandoff(t, hereInput(title, false), "save", "--approved")
	must(t, err)
	a := saveHereNote(t, title, false)
	other := saveHereNote(t, "NO_EXPORT_unrelated", false)
	b := saveHereNote(t, title, false)
	_, err = runHandoff(t, reportFixture, "report", a.Code, "--approved")
	must(t, err)
	full, err := runHandoff(t, "", "here", "--approved")
	must(t, err)
	if len(full.Choices) != 3 || full.Choices[1].Code != other.Code || full.Choices[2].Revision != 1 {
		t.Fatal("need two matches plus one unrelated title")
	}
	before := reportStore(t)
	goalChoices(t, title, full.Choices[0], full.Choices[2])
	for _, q := range []string{"库存", "库存 café", "库存 Cafe\u0301", "库存  Café", " " + title} {
		goalChoices(t, q)
	}
	if !maps.Equal(before, reportStore(t)) {
		t.Fatal("lookup modified storage")
	}
	t.Chdir(t.TempDir())
	goalChoices(t, title)
	t.Chdir(project)
	_, err = runHandoff(t, "", "forget", b.Code, "--approved")
	must(t, err)
	goalChoices(t, title, full.Choices[2])
	// Distinct full titles can have identical 96-rune previews.
	prefix := strings.Repeat("名", 96)
	target := saveHereNote(t, prefix+"甲", false)
	saveHereNote(t, prefix+"乙", false)
	preview := strings.Repeat("名", 95) + "…"
	goalChoices(t, preview)
	goalChoices(t, prefix+"甲", handoffChoice{Code: target.Code, Goal: preview, Created: target.Created, Expires: target.Expires})
}

func TestHandoffHereGoalInput(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"here", "--goal"}, {"here", "--approved", "--goal"}, {"here", "--goal", "--goal", "--approved"},
		{"here", "--goal", "--files", "--approved"}, {"here", "--patch", "--goal", "--approved"},
		{"here", "--goal", "--approved", "--approved"}, {"save", "--goal", "--approved"},
	} {
		if _, err := runHandoff(t, `{"goal":"NO_EXPORT"}`, args...); err == nil {
			t.Fatal("accepted invalid goal flags")
		}
	}
	for _, in := range []string{
		"", "{}", `{"goal":null}`, `{"goal":""}`, `{"goal":"  "}`, `{"goal":true}`, `{"Goal":"NO_EXPORT"}`,
		`{"goal":"x","goal":"y"}`, `{"goal":"x","files":["a"]}`, `{"goal":"x"}{}`,
		`{"goal":"` + strings.Repeat("x", handoffTextLimit+1) + `"}`,
	} {
		if _, err := runHandoff(t, in, "here", "--goal", "--approved"); err == nil {
			t.Fatal("accepted invalid goal")
		}
	}
	goalChoices(t, "first lookup")
	path, err := defaultPath()
	must(t, err)
	if _, err = os.Lstat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("lookup created profile root")
	}
}

func TestHandoffHereGoalExpiry(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		note := saveHereNote(t, "first", false)
		time.Sleep(7*24*time.Hour - time.Millisecond)
		goalChoices(t, "first", expectHere(t, note)[0])
		time.Sleep(time.Millisecond)
		goalChoices(t, "first")
	})
}
