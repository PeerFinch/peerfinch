package main

import (
	"os"
	"strings"
	"testing"
)

func TestCheckHelpWithoutProfile(t *testing.T) {
	useHome(t)
	home := os.Getenv("HOME")
	t.Chdir(home)
	out, err := os.CreateTemp(t.TempDir(), "check-help")
	must(t, err)
	saved := os.Stdout
	os.Stdout = out
	defer func() {
		os.Stdout = saved
		must(t, out.Close())
	}()

	requests := [][]string{
		{"help", "check"}, {"check", "--help"}, {"as", "missing-agent", "check", "--help"},
	}
	for _, args := range requests {
		must(t, cli(t.Context(), args))
	}
	got, err := os.ReadFile(out.Name())
	must(t, err)
	if string(got) != strings.Repeat(checkUsage+"\n", len(requests)) {
		t.Fatal("expected only the short static check help for every request")
	}
	entries, err := os.ReadDir(home)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("check help wrote to the empty working directory or home")
	}
}

func TestCheckHelpScope(t *testing.T) {
	if len(checkUsage) >= 1536 || !strings.Contains(usage, "help check") || !strings.Contains(usage, "check @PEER ready") {
		t.Fatal("keep check help short and link to it from general help")
	}
	for _, key := range []string{
		"staged diff", "review for a text-only question", "check @PEER ready",
		`peerfinch_check {"op":"ready","peer":"reviewer"}`, "peer without @", "MEET_CODE",
		"receiver and peer_receiver", "stopped", "queue", "update_required", "unknown",
		"No alerts needed", "approval in each chat", "result QUESTION_ID",
	} {
		if !strings.Contains(checkUsage, key) {
			t.Errorf("check help is missing %q", key)
		}
	}
	for _, args := range [][]string{
		{"check"}, {"check", "help"}, {"check", "--help", "extra"},
		{"as", "check", "connect"}, {"as", "help", "check", "@check", "ready"},
		{"as", "writer", "check", "@reviewer", "status"}, {"as", "writer", "check", "--help", "extra"},
		{"as", "writer", "check", "@reviewer", "--help"}, {"as", "writer", "review", "--help", "extra"},
	} {
		if cliHelp(args) != "" {
			t.Errorf("check help intercepted %v", args)
		}
	}
}

func TestCheckHelpTargetExample(t *testing.T) {
	const example = `{"op":"ready","peer":"reviewer"}`
	got, err := parseCheckTool([]byte(example))
	must(t, err)
	if got.Op != "ready" || got.Peer != "reviewer" {
		t.Fatal("MCP example must select only the verified reviewer")
	}
	_, err = parseCheckTool([]byte(`{"op":"ready","peer":"@reviewer"}`))
	if err != errCheckToolInput || !strings.Contains(err.Error(), "peer without @") {
		t.Fatal("explain how to pass the CLI handle in MCP")
	}
}
