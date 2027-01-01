//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const reportFixture = `{"after":0,"done":"NO_EXPORT_done","evidence":"NO_EXPORT_evidence","remaining":"NO_EXPORT_remaining","next":"NO_EXPORT_followup"}`

func reportInput(after int, files ...string) string {
	body := strings.Replace(reportFixture, `"after":0`, fmt.Sprintf(`"after":%d`, after), 1)
	if len(files) > 0 {
		body = strings.TrimSuffix(body, "}") + "," + strings.TrimPrefix(noteFilesInput(false, files...), "{")
	}
	return body
}

// A check and a file report are separate CLI invocations. Keep the original
// pin across retries, even after files are changed or removed.
func pinHandoff(t *testing.T, code string, files ...string) handoffPin {
	t.Helper()
	r, err := runHandoff(t, noteFilesInput(false, files...), "check", code, "--pin", "--approved")
	must(t, err)
	if r.Pin == nil || !validHash.MatchString(r.Pin.ExpectedSnapshot) || r.Note != nil || len(r.Reports) != 0 {
		t.Fatal("expected only the pin and comparison")
	}
	return *r.Pin
}

func (p handoffPin) testInput(files ...string) string {
	return strings.TrimSuffix(reportInput(p.After, files...), "}") + `,"expected_snapshot":"` + p.ExpectedSnapshot + `"}`
}

// Compare all notes and their discovery index. Failed writes and retries must
// also leave no unrelated note or temporary file behind.
func reportStore(t *testing.T) map[string]string {
	t.Helper()
	dir, err := handoffDir(false)
	must(t, err)
	entries, err := os.ReadDir(dir)
	must(t, err)
	data := map[string]string{}
	for _, e := range entries {
		if e.Name() == ".members.lock" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		must(t, err)
		data[e.Name()] = string(raw)
	}
	return data
}

func TestHandoffReportExpiry(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		a := saveHereNote(t, "checkout", false)
		time.Sleep(7*24*time.Hour - time.Millisecond)
		r, err := runHandoff(t, reportFixture, "report", a.Code, "--approved")
		must(t, err)
		if r.State != "reported" || r.Revision != 1 || r.Expires != a.Expires || r.ReportedAt != a.Expires-1 {
			t.Fatal("last-millisecond report changed lifetime or time")
		}
		var out bytes.Buffer
		must(t, handoffCommand(t.Context(), []string{"here", "--approved"}, nil, &out))
		var listing struct{ Choices []json.RawMessage }
		must(t, json.Unmarshal(out.Bytes(), &listing))
		if len(listing.Choices) != 1 || strings.Contains(out.String(), "NO_EXPORT") {
			t.Fatal("reported note missing or exposed in discovery")
		}
		var choice handoffChoice
		fields := strictInputFields(listing.Choices[0], 4096, &choice)
		if len(fields) != 6 || !fields.only("code", "goal", "created", "expires", "revision", "reported_at") ||
			choice.Code != a.Code || choice.Revision != 1 || choice.ReportedAt != r.ReportedAt ||
			choice.Created != a.Created || choice.Expires != a.Expires {
			t.Fatal("wrong report metadata in discovery")
		}
		before := reportStore(t)
		time.Sleep(time.Millisecond)
		for _, input := range []string{reportFixture, reportInput(1)} {
			if _, err := runHandoff(t, input, "report", a.Code, "--approved"); !errors.Is(err, errHandoffExpired) {
				t.Fatal("report or replay accepted at expiry")
			}
		}
		expectHere(t)
		if !reflect.DeepEqual(before, reportStore(t)) {
			t.Fatal("expired report changed storage")
		}
		_, err = runHandoff(t, "", "forget", a.Code, "--approved")
		must(t, err)
		if len(reportStore(t)) != 0 {
			t.Fatal("expired report survived forget")
		}
	})
}

func TestHandoffReportValidation(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	must(t, os.WriteFile(hereTestFile, []byte("same"), 0600))
	a := saveHereNote(t, "checkout", false)
	private, err := runHandoff(t, handoffFixture, "save", "--approved")
	must(t, err)
	unlisted := saveNoteFiles(t, hereTestFile)
	before := reportStore(t)
	for _, args := range [][]string{
		{"report", "--approved"}, {"report", a.Code}, {"report", a.Code, "--approved", "--approved"},
		{"report", a.Code, "--here", "--approved"}, {"report", a.Code, "--moved", "--approved"},
		{"report", "../NO_EXPORT", "--approved"}, {"report", a.Code, "--files", "--files", "--approved"},
		{"report", private.Code, "--approved"}, {"report", unlisted, "--approved"},
	} {
		if _, err := runHandoff(t, reportFixture, args...); err == nil {
			t.Fatalf("accepted invalid args or non-discoverable record %q", args)
		}
	}
	bad := []string{"", "{}", reportFixture + "{}", reportFixture + "\xff", strings.Repeat(" ", handoffLimit) + reportFixture,
		strings.Replace(reportFixture, `"after":0,`, "", 1), reportInput(-1), reportInput(1), reportInput(0, hereTestFile)}
	for _, value := range []string{"null", `"0"`, "0.5", "0.0", "1e0", "true", "18446744073709551616"} {
		bad = append(bad, strings.Replace(reportFixture, ":0,", ":"+value+",", 1))
	}
	for _, extra := range []string{`"after":0`, `"After":0`, `"done":"x"`, `"\u0064one":"x"`, `"files":[]`,
		`"revision":1`, `"reported_at":1`, `"versions":[]`, `"goal":"other"`, `"context":"other"`} {
		bad = append(bad, "{"+extra+","+reportFixture[1:])
	}
	for _, key := range []string{"done", "evidence", "remaining", "next"} {
		var fields map[string]any
		must(t, json.Unmarshal([]byte(reportFixture), &fields))
		for _, value := range []any{nil, "", " \t\n　", false, strings.Repeat("测", 2731)} {
			fields[key] = value
			raw, err := json.Marshal(fields)
			must(t, err)
			bad = append(bad, string(raw))
		}
		delete(fields, key)
		raw, err := json.Marshal(fields)
		must(t, err)
		bad = append(bad, string(raw))
	}
	for i, input := range bad {
		if _, err := runHandoff(t, input, "report", a.Code, "--approved"); err == nil {
			t.Fatalf("accepted invalid report %d", i)
		}
	}
	if _, err := runHandoff(t, reportInput(0, hereTestFile), "report", a.Code, "--files", "--approved"); err == nil {
		t.Fatal("added file access to a note without a selection")
	}
	if !reflect.DeepEqual(before, reportStore(t)) {
		t.Fatal("bad input changed storage")
	}
}

func TestHandoffReportBoundaries(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	// Every '<' expands to six ASCII bytes in the canonical on-disk JSON.
	// A valid archive can grow well beyond the single-request limit.
	a := saveHereNote(t, "checkout", false)
	submit := func(after, size int) (handoffResult, error) {
		body := fmt.Sprintf(`{"after":%d,"done":"%s","evidence":"证","remaining":"据","next":"?"}`,
			after, strings.Repeat("<", size-len("证据?")))
		return runHandoff(t, body, "report", a.Code, "--approved")
	}
	if _, err := submit(0, 8193); err == nil {
		t.Fatal("accepted 8193 text bytes")
	}
	dir, err := handoffDir(false)
	must(t, err)
	path := handoffPath(dir, a.Code)
	var size int64
	for i := 0; ; i++ {
		before := reportStore(t)
		got, err := submit(i, 8192)
		if err != nil {
			if size <= handoffLimit || size+handoffLimit <= handoffArchiveLimit || !reflect.DeepEqual(before, reportStore(t)) {
				t.Fatal("archive refused valid input early or damaged previous reports")
			}
			retry, err := submit(i-1, 8192)
			must(t, err)
			if retry.State != "already_reported" || int(retry.Revision) != i {
				t.Fatal("archive limit prevented a retry")
			}
			break
		}
		info, err := os.Stat(path)
		must(t, err)
		if got.State != "reported" || int(got.Revision) != i+1 || info.Size() <= size || info.Size() > handoffArchiveLimit {
			t.Fatal("archive did not grow within its limit")
		}
		size = info.Size()
		opened, err := runHandoff(t, "", "open", a.Code, "--approved")
		must(t, err)
		if len(opened.Reports) != i+1 || len(opened.Reports[i].Done) != 8192-len("证据?") {
			t.Fatal("truncated an accepted report")
		}
	}
}

func TestHandoffReportRetryAndBaselines(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	const x, y = "NO_EXPORT_x", "NO_EXPORT_y"
	for _, file := range []string{x, y} {
		must(t, os.WriteFile(file, []byte("old"), 0600))
	}
	a, err := runHandoff(t, noteFilesInput(true, x, y), "save", "--here", "--files", "--approved")
	must(t, err)
	original, err := runHandoff(t, "", "open", a.Code, "--approved")
	must(t, err)
	compare := func(base, latest string) {
		t.Helper()
		got, err := runHandoff(t, noteFilesInput(false, x, y), "check", a.Code, "--approved")
		must(t, err)
		if got.VersionState != base || got.Note != nil || len(got.Reports) != 0 {
			t.Fatal("check lost the original baseline or disclosed report text")
		}
		since := got.SinceReport
		switch latest {
		case "":
			if since != nil {
				t.Fatal("invented a report")
			}
		case "not_recorded":
			if since == nil || since.Revision != 2 || since.VersionState != latest || len(since.Versions) != 0 {
				t.Fatal("applied an older snapshot to a later report")
			}
		default:
			if since == nil || since.Revision != 1 || since.VersionState != latest || len(since.Versions) != 2 {
				t.Fatal("wrong comparison to the first report")
			}
		}
	}
	compare("unchanged", "")
	must(t, os.WriteFile(x, []byte("new"), 0600))
	pin := pinHandoff(t, a.Code, x, y)
	first, err := runHandoff(t, pin.testInput(y, x), "report", a.Code, "--files", "--approved")
	must(t, err)
	compare("changed", "unchanged")
	must(t, os.WriteFile(x, []byte("old"), 0600))
	compare("unchanged", "changed")
	secondPin := pinHandoff(t, a.Code, x, y)
	must(t, os.Remove(y))
	compare("incomplete", "incomplete")
	if _, err := runHandoff(t, secondPin.testInput(x, y), "report", a.Code, "--files", "--approved"); err == nil {
		t.Fatal("stored a partial snapshot")
	}
	second, err := runHandoff(t, reportInput(1), "report", a.Code, "--approved")
	must(t, err)
	compare("incomplete", "not_recorded")
	before := reportStore(t)
	retry, err := runHandoff(t, pin.testInput(y, x), "report", a.Code, "--files", "--approved")
	must(t, err)
	if retry.State != "already_reported" || retry.Revision != 1 || retry.ReportedAt != first.ReportedAt || retry.Expires != a.Expires {
		t.Fatal("retry did not return the first report receipt")
	}
	for _, body := range []string{reportFixture, strings.Replace(reportInput(1), "followup", "other", 1)} {
		if _, err := runHandoff(t, body, "report", a.Code, "--approved"); err == nil {
			t.Fatal("stale edit or changed snapshot scope treated as a retry")
		}
	}
	got, err := runHandoff(t, "", "open", a.Code, "--approved")
	must(t, err)
	if !reflect.DeepEqual(got.Note, original.Note) || got.Created != a.Created || got.Expires != a.Expires ||
		got.Revision != 2 || second.Revision != 2 || len(got.Reports) != 2 || len(got.Reports[0].Versions) != 2 ||
		len(got.Reports[1].Versions) != 0 || !reflect.DeepEqual(before, reportStore(t)) {
		t.Fatal("report or replay replaced the original task or lost a revision")
	}
}

func TestHandoffReportDamagedRecord(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	must(t, os.WriteFile(hereTestFile, []byte("same"), 0600))
	a := saveHereNote(t, "checkout", true)
	for i := range 2 {
		pin := pinHandoff(t, a.Code, hereTestFile)
		if pin.After != i {
			t.Fatal("pin did not advance")
		}
		_, err := runHandoff(t, pin.testInput(hereTestFile), "report", a.Code, "--files", "--approved")
		must(t, err)
	}
	b := saveHereNote(t, "checkout", true)
	dir, err := handoffDir(false)
	must(t, err)
	path := handoffPath(dir, a.Code)
	original, err := os.ReadFile(path)
	must(t, err)
	reject := func(data []byte) {
		t.Helper()
		must(t, os.WriteFile(path, data, 0600))
		before := reportStore(t)
		for _, args := range [][]string{{"here"}, {"open", a.Code}, {"report", a.Code}} {
			if _, err := runHandoff(t, reportInput(2), append(args, "--approved")...); err == nil {
				t.Fatalf("%s accepted a damaged report", args[0])
			}
		}
		if !reflect.DeepEqual(before, reportStore(t)) {
			t.Fatal("damaged report silently overwritten")
		}
	}
	reject(bytes.Replace(original, []byte("NO_EXPORT_evidence"), []byte("tampered"), 1))
	other, err := os.ReadFile(handoffPath(dir, b.Code))
	must(t, err)
	reject(other)
	// Invalid histories must still fail semantic validation when their
	// checksums and their JSON encoding are internally consistent.
	for _, mutate := range []func(*handoffRecord){
		func(r *handoffRecord) { r.Here = false },
		func(r *handoffRecord) { r.Reports[0].Done = " " },
		func(r *handoffRecord) { r.Reports[1].Revision = 1 },
		func(r *handoffRecord) { r.Reports[0].ReportedAt = r.Created - 1 },
		func(r *handoffRecord) { r.Reports[1].ReportedAt = r.Expires },
		func(r *handoffRecord) { r.Reports[0].Versions[0].Label = "other.txt" },
	} {
		var r handoffRecord
		must(t, json.Unmarshal(original, &r))
		mutate(&r)
		r.Digest = r.digest(a.Code)
		raw, err := json.Marshal(r)
		must(t, err)
		reject(raw)
	}
	must(t, os.WriteFile(path, original, 0600))
	_, err = runHandoff(t, "", "open", a.Code, "--approved")
	must(t, err)
}

func TestHandoffReportConcurrent(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	type outcome struct {
		name string
		got  handoffResult
		err  error
	}
	for _, mode := range []string{"different", "identical", "forget"} {
		t.Run(mode, func(t *testing.T) {
			a := saveHereNote(t, "checkout", false)
			const n = 6
			start := make(chan struct{})
			results := make(chan outcome, n)
			for i := range n {
				go func() {
					<-start
					if mode == "forget" && i == 0 {
						got, err := runHandoff(t, "", "forget", a.Code, "--approved")
						results <- outcome{"forget", got, err}
						return
					}
					name := "NO_EXPORT_done"
					if mode == "different" {
						name += fmt.Sprint(i)
					}
					body := strings.Replace(reportFixture, "NO_EXPORT_done", name, 1)
					got, err := runHandoff(t, body, "report", a.Code, "--approved")
					results <- outcome{name, got, err}
				}()
			}
			close(start)
			var winner string
			var saved, retried, forgotten int
			for range n {
				r := <-results
				if r.err != nil {
					if mode == "identical" || r.name == "forget" {
						t.Error(r.err)
					}
					continue
				}
				switch r.got.State {
				case "reported":
					saved++
					winner = r.name
				case "already_reported":
					retried++
				case "forgotten":
					forgotten++
				default:
					t.Errorf("unexpected concurrent result %q", r.got.State)
				}
			}
			if mode == "forget" {
				if forgotten != 1 || saved > 1 || len(reportStore(t)) != 0 {
					t.Fatal("concurrent report resurrected a forgotten note")
				}
				expectHere(t)
				return
			}
			if saved != 1 || mode == "different" && retried != 0 || mode == "identical" && retried != n-1 {
				t.Fatalf("reported %d times, retried %d times", saved, retried)
			}
			got, err := runHandoff(t, "", "open", a.Code, "--approved")
			must(t, err)
			if len(got.Reports) != 1 || got.Revision != 1 || got.Reports[0].Done != winner {
				t.Fatal("concurrent writers lost or replaced the winning report")
			}
			_, err = runHandoff(t, "", "forget", a.Code, "--approved")
			must(t, err)
		})
	}
}

func TestHandoffPinBindsTaskRevisionAndContents(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	const name = "price.txt"
	set := func(s string) {
		t.Helper()
		must(t, os.WriteFile(name, []byte(s), 0600))
		when := time.Unix(1700000000, 0)
		must(t, os.Chtimes(name, when, when))
	}
	set("150")
	save := func() string {
		t.Helper()
		got, err := runHandoff(t, noteFilesInput(true, name), "save", "--here", "--files", "--approved")
		must(t, err)
		return got.Code
	}
	code, other := save(), save()
	set("100")
	before := reportStore(t)
	p0 := pinHandoff(t, code, name)
	otherPin := pinHandoff(t, other, name)
	if p0.After != 0 || p0 == otherPin || p0.ExpectedSnapshot == hash([]byte("100")) {
		t.Fatal("pin should be scoped to this task")
	}
	report := func(in string) (handoffResult, error) {
		t.Helper()
		return runHandoff(t, in, "report", code, "--files", "--approved")
	}
	if _, err := report(otherPin.testInput(name)); !errors.Is(err, errHandoffChanged) {
		t.Fatal("accepted a different note's file pin", err)
	}
	raw := p0.testInput(name)
	for _, bad := range []string{
		reportInput(0, name),
		strings.Replace(raw, p0.ExpectedSnapshot, "", 1),
		strings.Replace(raw, p0.ExpectedSnapshot, strings.Repeat("a", 63), 1),
		strings.Replace(raw, p0.ExpectedSnapshot, strings.Repeat("A", 64), 1),
		strings.Replace(raw, "\""+p0.ExpectedSnapshot+"\"", "null", 1),
		"{\"expected_snapshot\":\"" + p0.ExpectedSnapshot + "\"," + raw[1:],
	} {
		if _, err := report(bad); err == nil {
			t.Fatal("invalid file pin was accepted")
		}
	}
	if _, err := runHandoff(t, p0.testInput(), "report", code, "--approved"); err == nil {
		t.Fatal("unexpected pin on a text-only result")
	}
	set("120")
	if _, err := report(raw); !errors.Is(err, errHandoffChanged) {
		t.Fatal("linked verification to another version", err)
	}
	r, err := runHandoff(t, noteFilesInput(false, name), "check", code, "--approved")
	must(t, err)
	if r.VersionState != "changed" || r.Pin != nil || r.SinceReport != nil || !reflect.DeepEqual(before, reportStore(t)) {
		t.Fatal("pin or conflict left a trace or returned data on an ordinary check")
	}
	data, err := os.ReadFile(name)
	must(t, err)
	if string(data) != "120" {
		t.Fatal("report modified the working file")
	}
	p1 := pinHandoff(t, code, name)
	if p1 == p0 {
		t.Fatal("different files produced identical pre-checks")
	}
	first, err := report(p1.testInput(name))
	must(t, err)
	if first.Revision != 1 || first.State != "reported" {
		t.Fatal("retry on a freshly checked version failed")
	}
	if _, err := report(raw); !errors.Is(err, errHandoffConflict) {
		t.Fatal("wrong pin replayed a successful receipt", err)
	}
	p2 := pinHandoff(t, code, name)
	if p2.ExpectedSnapshot == p1.ExpectedSnapshot || p2.After != 1 {
		t.Fatal("pin not bound to revision")
	}
	stale := p1
	stale.After = 1
	if _, err := report(stale.testInput(name)); !errors.Is(err, errHandoffChanged) {
		t.Fatal("changed after cannot rebase old evidence", err)
	}
	second, err := report(p2.testInput(name))
	must(t, err)
	must(t, os.Remove(name))
	if _, err := runHandoff(t, noteFilesInput(false, name), "check", code, "--pin", "--approved"); !errors.Is(err, errHandoffFile) {
		t.Fatal("pinned a missing file", err)
	}
	for _, want := range []struct {
		pin    handoffPin
		result handoffResult
	}{{p1, first}, {p2, second}} {
		retry, err := report(want.pin.testInput(name))
		must(t, err)
		if retry.State != "already_reported" || retry.Revision != want.result.Revision || retry.ReportedAt != want.result.ReportedAt {
			t.Fatal("retry lost the matching report")
		}
	}
}

// An administrative update can follow a passing test without another file read.
// Only the chosen revision can tell two edits of the original files apart.
func TestHandoffReportSelectedRevision(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	const source, test = "trial.py", "test_trial.py"
	must(t, os.WriteFile(source, []byte("old"), 0600))
	must(t, os.WriteFile(test, []byte("NO_EXPORT_test"), 0600))
	note, err := runHandoff(t, noteFilesInput(true, source, test), "save", "--here", "--files", "--approved")
	must(t, err)
	must(t, os.WriteFile(source, []byte("min"), 0600))
	pin := pinHandoff(t, note.Code, source, test)
	_, err = runHandoff(t, pin.testInput(source, test), "report", note.Code, "--files", "--approved")
	must(t, err)
	_, err = runHandoff(t, reportInput(1), "report", note.Code, "--approved")
	must(t, err)

	t.Setenv("CODEX_THREAD_ID", resumeThread)
	before := reportStore(t)
	latestRevision := 2
	compare := func(revision int, original, latest string, want *handoffReportComparison) {
		t.Helper()
		input := noteFilesInput(false, test, source)
		if revision > 0 {
			input = fmt.Sprintf(`{"revision":%d,%s`, revision, input[1:])
		}
		var out bytes.Buffer
		must(t, handoffCommand(t.Context(), []string{"check", note.Code, "--approved"}, strings.NewReader(input), &out))
		var result handoffResult
		fields := strictInputFields(out.Bytes(), handoffLimit, &result)
		if fields == nil || !fields.only("state", "source_notice", "version_state", "versions", "since_report", "since_revision") ||
			bytes.Contains(out.Bytes(), []byte("NO_EXPORT")) || bytes.Contains(out.Bytes(), []byte("sha256")) {
			t.Fatal("comparison disclosed private data")
		}
		if result.VersionState != original || result.SinceReport == nil ||
			result.SinceReport.Revision != latestRevision || result.SinceReport.VersionState != latest {
			t.Fatal("lost original or latest comparison")
		}
		if want == nil {
			if fields["since_revision"] != nil {
				t.Fatal("implicitly selected an older report")
			}
			return
		}
		raw, err := json.Marshal(want)
		must(t, err)
		if !bytes.Equal(fields["since_revision"], raw) {
			t.Fatal("wrong selected comparison or extra metadata")
		}
	}
	first := func(state, file string) *handoffReportComparison {
		return &handoffReportComparison{Revision: 1, VersionState: state,
			Versions: []handoffComparison{{source, file}, {test, "unchanged"}}}
	}
	compare(0, "changed", "not_recorded", nil)
	compare(1, "changed", "not_recorded", first("unchanged", "unchanged"))
	info, err := os.Stat(source)
	must(t, err)
	must(t, os.WriteFile(source, []byte("max"), 0600))
	must(t, os.Chtimes(source, info.ModTime(), info.ModTime()))
	compare(0, "changed", "not_recorded", nil)
	compare(1, "changed", "not_recorded", first("changed", "changed"))
	if !reflect.DeepEqual(before, reportStore(t)) {
		t.Fatal("read-only checks changed saved history")
	}
	// A later report with files must not replace the chosen one either.
	pin = pinHandoff(t, note.Code, source, test)
	_, err = runHandoff(t, pin.testInput(source, test), "report", note.Code, "--files", "--approved")
	must(t, err)
	latestRevision = 3
	must(t, os.WriteFile(source, []byte("min"), 0600))
	compare(1, "changed", "changed", first("unchanged", "unchanged"))
	compare(3, "changed", "changed", &handoffReportComparison{Revision: 3, VersionState: "changed",
		Versions: []handoffComparison{{source, "changed"}, {test, "unchanged"}}})
	must(t, os.Remove(source))
	compare(1, "incomplete", "incomplete", first("incomplete", "missing"))
}
