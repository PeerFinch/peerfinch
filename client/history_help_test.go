package main

import (
	"os"
	"strings"
	"testing"
)

func TestHistoryHelpWithoutProfile(t *testing.T) {
	useHome(t)
	requests := [][]string{
		{"history", "--help"},
		{"as", "missing-agent", "history", "--help"},
		{"help", "history"},
	}
	out, err := os.CreateTemp(t.TempDir(), "help")
	must(t, err)
	saved := os.Stdout
	os.Stdout = out
	defer func() {
		os.Stdout = saved
		must(t, out.Close())
	}()
	for _, args := range requests {
		must(t, cli(t.Context(), args))
	}
	got, err := os.ReadFile(out.Name())
	must(t, err)
	if string(got) != strings.Repeat(historyUsage+"\n", len(requests)) {
		t.Fatal("all three requests should print just the static history help")
	}
	entries, err := os.ReadDir(os.Getenv("HOME"))
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("history help wrote to the empty home directory")
	}
}

func TestHistoryHelpScope(t *testing.T) {
	first := historyUsage[:min(len(historyUsage), 1024)]
	for _, key := range []string{
		"history PEER --replies-to SENT_ID", "history PEER SENT_ID", "delivery status",
		"history @PEER --question-id ID", "history @PEER --question CODE",
		"question.state=open", "owner explicitly asks", "reply_to", "question.answer_ref", "check_outgoing",
	} {
		if !strings.Contains(first, key) {
			t.Errorf("missing %q in first 1 KiB of history help", key)
		}
	}
	if len(historyUsage) >= 2048 || !strings.Contains(usage, historyUsage) {
		t.Error("history help should be a short section of the full help")
	}
	for _, args := range [][]string{nil, {"--help"}, {"help"}, {"help", "send"}, {"--help", "history"}} {
		if cliHelp(args) != usage {
			t.Errorf("expected full help for %v", args)
		}
	}
	for _, args := range [][]string{
		{"history"}, {"history", "help"}, {"history", "--help", "extra"},
		{"as", "author", "history", "@peer"}, {"as", "author", "history", "--help", "extra"},
		{"as", "author", "send", "--help"}, {"as", "author", "group", "history", "--help"},
	} {
		if cliHelp(args) != "" {
			t.Errorf("help intercepted %v", args)
		}
	}
}
