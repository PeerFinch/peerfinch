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

const numberedQuestion = "Which order could fail? Please cite File N of M (UTF-8 order)."

func TestPatchFileNumbersRequireApproval(t *testing.T) {
	for _, command := range []string{
		"read --file-numbers", "result --file-numbers", "ask --file-numbers --approved",
		"reply --file-numbers --approved", "compare --file-numbers --approved", "invite --file-numbers --approved",
		"read --file-numbers --nearby --approved", "read --file-numbers --file-numbers --approved",
		"result --file-numbers --wait 1 --approved", "result --wait 0 --file-numbers --approved",
		"read --same-question --file-numbers --approved", "result --nearby --file-numbers --approved",
		"result --file-numbers 2 --approved", "read --approved --file-numbers",
	} {
		var out bytes.Buffer
		if patchCommand(t.Context(), strings.Fields(command), stagedTrapReader{}, &out) != errPatchInput || out.Len() != 0 {
			t.Fatal("invalid flags must fail before reading stdin")
		}
	}
}

func TestPatchFileNumbersExactSelection(t *testing.T) {
	newStagedRepo(t)
	files := []string{"文/cart.go", "z/cart.go", "á/cart.go", "Blue/cart.go"}
	for _, name := range files {
		stagedWrite(t, name, "staged\n")
	}
	stagedGit(t, "add", "-A")
	stagedWrite(t, files[1], "working copy\n")
	read, result := askPatch(t, patchInput{Files: files, Text: numberedQuestion})
	path, _ := patchLocation(t, read)
	// Each participant can pass the approved names in any order.
	read.Files = []string{files[3], files[2], files[1], files[0]}
	expected := []string{files[3], files[1], files[2], files[0]}
	result.Files = []string{files[2], files[3], files[0], files[1]}
	expectPatch(t, result, patchResult{State: "waiting"}, "result", "--file-numbers")
	wrong := read
	wrong.Files = files[:3]
	expectPatch(t, wrong, patchResult{State: "changed"}, "read", "--file-numbers")
	old, err := invokePatch(t.Context(), read, "read")
	must(t, err)
	match, err := invokePatch(t.Context(), read, "read", "--file-numbers")
	must(t, err)
	if match.State != "match" || len(match.Changes) != 4 || match.CitedFile != nil || match.AnswerCode != old.AnswerCode ||
		stagedVersion(match.Changes) != stagedVersion(old.Changes) {
		t.Fatal("file numbers changed the claim or version")
	}
	for i, c := range match.Changes {
		if c.Path != expected[i] || c.FileNumber != i+1 || c.Citation == "" || strings.Contains(c.Patch, "working copy") {
			t.Fatal("number is not tied to the sorted staged path")
		}
		c.FileNumber, c.Citation = 0, ""
		if c != old.Changes[i] {
			t.Fatal("numbering changed the original match")
		}
	}
	if match.Changes[1].Citation != "File 2 of 4 (UTF-8 order)." {
		t.Fatal("unexpected citation label")
	}
	reply := patchInput{Files: files, AnswerCode: match.AnswerCode, Text: match.Changes[1].Citation + " Try two orders.", Verdict: "block"}
	expectPatch(t, reply, patchResult{State: "answered"}, "reply")
	before, err := os.ReadFile(path)
	must(t, err)
	if bytes.Contains(before, []byte("cart.go")) || bytes.Contains(before, []byte("cited_file")) || bytes.Contains(before, []byte("file_number")) {
		t.Fatal("stored a path or changed the shared record schema")
	}
	want := patchResult{State: "answered", Text: reply.Text, Verdict: reply.Verdict}
	expectPatch(t, result, want, "result")
	want.CitedFile = &patchCitedFile{Number: 2, Count: 4, Path: files[1]}
	expectPatch(t, result, want, "result", "--wait", "1", "--file-numbers")
	after, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("looking up the citation changed the record")
	}
	for _, field := range []string{"file_number", "citation", "cited_file"} {
		body, err := json.Marshal(result)
		must(t, err)
		body = append(body[:len(body)-1], []byte(`,"`+field+`":2}`)...)
		var out bytes.Buffer
		if patchCommand(t.Context(), []string{"result", "--file-numbers", "--approved"}, bytes.NewReader(body), &out) != errPatchInput || out.Len() != 0 {
			t.Fatal("accepted a caller-provided location")
		}
	}
	stagedGit(t, "add", "--", files[1])
	expectPatch(t, result, patchResult{State: "changed"}, "result", "--file-numbers")
}

func TestPatchFileNumbersNoGuess(t *testing.T) {
	const label = "File 2 of 2 (UTF-8 order)."
	const answer = label + " Try a second order."
	changes := []stagedChange{{Path: "a/cart.go"}, {Path: "z/cart.go"}}
	s := patchScope{fileNumbers: true}
	r := patchRecord{Question: patchQuestion{Text: numberedQuestion}, Verdict: "block", Text: answer}
	match := s.citedFile(r, changes)
	if !reflect.DeepEqual(match, &patchCitedFile{Number: 2, Count: 2, Path: changes[1].Path}) {
		t.Fatal("expected the cited local path")
	}
	for _, text := range []string{"second file", "File 2 of 2. Wrong format.", label, label + "  ", "Quote " + answer, answer + " " + answer,
		"File 0 of 2 (UTF-8 order). Zero.", "File 3 of 2 (UTF-8 order). Outside.", "File 2 of 3 (UTF-8 order). Wrong count.",
		"File 02 of 2 (UTF-8 order). Noncanonical.", "File ２ of 2 (UTF-8 order). Non-ASCII.", label + "\nOther line.",
	} {
		other := r
		other.Text = text
		if s.citedFile(other, changes) != nil {
			t.Fatal("guessed from unstructured or ambiguous text")
		}
	}
	for _, question := range []string{"No location requested", numberedQuestion + " " + numberedQuestion} {
		other := r
		other.Question.Text = question
		if s.fileLabels(other.Question, changes) != nil || s.citedFile(other, changes) != nil {
			t.Fatal("unrequested or ambiguous numbering")
		}
	}
	if s.citedFile(r, changes[:1]) != nil || (patchScope{}).citedFile(r, changes) != nil {
		t.Fatal("unexpected numbering for a single file or without a flag")
	}
	for _, path := range []string{"z/1", "z/2", "z/PFR-" + strings.Repeat("a", 32) + ".txt", "z/" + strings.Repeat("a", 40)} {
		changes[1].Path = path
		if s.fileLabels(r.Question, changes) != nil || s.citedFile(r, changes) != nil {
			t.Fatal("suggested an unusable citation or echoed a private identifier")
		}
	}
}

func TestPatchFileNumbersRecheck(t *testing.T) {
	ask := patchFixture(t)
	ask.Files, ask.Text = append(ask.Files, patchNeighbor), numberedQuestion
	t.Setenv("CODEX_THREAD_ID", testChatID)
	read, result := askPatch(t, ask)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	first, err := invokePatch(t.Context(), read, "read", "--file-numbers")
	must(t, err)
	reply := patchInput{Files: read.Files, AnswerCode: first.AnswerCode, Verdict: "unverified", Text: patchGap}
	expectPatch(t, reply, patchResult{State: "answered"}, "reply")

	t.Setenv("CODEX_THREAD_ID", testChatID)
	read.Round, result.Round = 2, 2
	contextOp(t, "recheck", result)
	waiting, err := invokePatch(t.Context(), result, "result", "--file-numbers")
	must(t, err)
	if waiting.State != "waiting" || waiting.PendingContext == nil || waiting.CitedFile != nil {
		t.Fatal("pending context unexpectedly exposed a citation")
	}
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	match, err := invokePatch(t.Context(), read, "read", "--same-question", "--nearby", "--file-numbers")
	must(t, err)
	if !match.SameQuestion || !match.Nearby || len(match.Changes) != 2 || match.Changes[1].Path != patchDoc ||
		match.Changes[1].Citation != "File 2 of 2 (UTF-8 order)." {
		t.Fatal("expanded context lost the approved numbering")
	}
	reply = read
	reply.AnswerCode, reply.Verdict, reply.Text = match.AnswerCode, "block", match.Changes[1].Citation+" Try two orders."
	expectPatch(t, reply, patchResult{State: "answered", Round: 2}, "reply")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	expectPatch(t, result, patchResult{State: "answered", Round: 2, SameQuestion: true, Nearby: true,
		Verdict: "block", Text: reply.Text, CitedFile: &patchCitedFile{Number: 2, Count: 2, Path: patchDoc}}, "result", "--file-numbers")

	stagePatchFix(t, "different staged bytes")
	read.Round, result.Round, result.Text = 3, 3, patchFixQuestion
	_, err = invokePatch(t.Context(), result, "recheck")
	must(t, err)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	fix, err := invokePatch(t.Context(), read, "read", "--file-numbers")
	must(t, err)
	if fix.State != "match" || len(fix.Changes) != 2 || fix.Changes[1].Citation != "" || fix.Changes[1].FileNumber != 0 {
		t.Fatal("new question inherited numbering without approval")
	}
}
