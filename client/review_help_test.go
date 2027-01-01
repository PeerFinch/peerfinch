package main

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestReviewHelpBeforeSetup(t *testing.T) {
	useHome(t)
	home := os.Getenv("HOME")
	t.Chdir(home)
	out, err := os.CreateTemp(t.TempDir(), "review-help")
	must(t, err)
	saved := os.Stdout
	os.Stdout = out
	defer func() {
		os.Stdout = saved
		must(t, out.Close())
	}()

	forms := [][]string{
		{"help", "review"}, {"review", "--help"}, {"review", "-h"},
		{"as", "writer", "review", "--help"},
		{"as", "missing-agent", "help", "review"},
		{"as", "missing-agent", "review", "--help"},
		{"as", "missing-agent", "review", "-h"},
	}
	for _, session := range []hostSession{sessionNone, sessionMultiple} {
		if session == sessionMultiple {
			t.Setenv("CODEX_THREAD_ID", entryA)
			t.Setenv("CLAUDE_CODE_SESSION_ID", entryB)
		}
		for _, args := range forms {
			must(t, cli(t.Context(), args))
		}
	}
	got, err := os.ReadFile(out.Name())
	must(t, err)
	if string(got) != strings.Repeat(reviewUsage+"\n", 2*len(forms)) {
		t.Fatal("expected only the same static review help with or without a chat")
	}
	entries, err := os.ReadDir(home)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("review help wrote to the empty home or working directory")
	}
}

func TestReviewHelpExactRequestsOnly(t *testing.T) {
	useHome(t)
	entryHost(t, entryA)
	for _, args := range [][]string{
		{"review"}, {"review", "help"}, {"review", "-h", "extra"},
		{"review", "--help", "invite"}, {"review", "invite", "--help"},
		{"review", "invite", "--require-version", version, "--create-if-missing", "-h"},
	} {
		if got := cli(t.Context(), args); !errors.Is(got, errReviewEntryUsage) {
			t.Errorf("%v returned %v, want entry usage error", args, got)
		}
	}
	for _, args := range [][]string{
		{"as", "missing-agent", "review"},
		{"as", "missing-agent", "review", "-h", "extra"},
		{"as", "missing-agent", "review", "read", "--help"},
	} {
		if got := cli(t.Context(), args); !errors.Is(got, errNoAgent) {
			t.Errorf("%v returned %v, want missing agent", args, got)
		}
	}
	for _, args := range [][]string{
		{"review", "invite", "--require-version", version},
		{"review", "recall"}, {"review", "later"}, {"as", "writer", "review", "recent"},
		{"as", "review", "connect"}, {"wait", "-h"}, {"as", "writer", "check", "-h"},
	} {
		if cliHelp(args) != "" {
			t.Errorf("help intercepted %v", args)
		}
	}
	if cliHelp([]string{"help", "review", "extra"}) != usage {
		t.Fatal("extra arguments should keep general help behavior")
	}
	entries, err := os.ReadDir(os.Getenv("HOME"))
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("an invalid request wrote state")
	}
}

func TestReviewHelpExamples(t *testing.T) {
	if !strings.Contains(usage, "peerfinch help review") || len(reviewUsage) > 2560 {
		t.Fatal("keep review help short and discoverable")
	}
	for _, key := range []string{
		"regression test", "expected result", "peerfinch help patch", "peerfinch current",
		"owner approval", "only with permission", `{"text":"approved words"} on stdin`,
		"--create-if-missing", "review recent", "review recall", `{"previous_question_id":"Q"}`, "question_received", "question_delivered",
		"answer_received", "answer.reply_to matching question.id", "Never resend",
		"https://peerfinch.com/review.md", "https://peerfinch.com/request.md",
	} {
		if !strings.Contains(reviewUsage, key) {
			t.Errorf("review help missing %q", key)
		}
	}
	// Check the displayed commands with the real parsers without running them.
	values := map[string]string{"A": "writer", "B": "reviewer", "PEER": "writer", "V": version, "CODE": newReviewCode(), "Q": randomID()}
	checked := 0
	for line := range strings.SplitSeq(reviewUsage, "\n") {
		_, command, ok := strings.Cut(line, "peerfinch ")
		if !ok || !strings.HasPrefix(line, "  ") {
			continue
		}
		_, tail, ok := strings.Cut(command, "review ")
		if !ok || tail == "recent" {
			continue
		}
		args := strings.Fields(tail)
		for i, word := range args {
			if value, ok := values[word]; ok {
				args[i] = value
			}
		}
		if strings.HasPrefix(command, "review ") {
			_, err := parseReviewEntry(args)
			must(t, err)
			_, err = parseReviewEntry(append(args, "--create-if-missing"))
			must(t, err)
		} else {
			_, err := parseReview(args)
			must(t, err)
		}
		checked++
	}
	if checked != 9 {
		t.Fatalf("checked %d review commands, want 9", checked)
	}
}
