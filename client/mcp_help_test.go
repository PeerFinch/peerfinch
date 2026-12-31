package main

import (
	"os"
	"strings"
	"testing"
)

func TestMCPHelpWithoutProfile(t *testing.T) {
	useHome(t)
	home := os.Getenv("HOME")
	t.Chdir(home)
	out, err := os.CreateTemp(t.TempDir(), "help")
	must(t, err)
	saved := os.Stdout
	os.Stdout = out
	defer func() {
		os.Stdout = saved
		must(t, out.Close())
	}()

	count := 0
	for _, topic := range []string{"mcp", "config", "connect"} {
		for _, args := range [][]string{
			{topic, "--help"}, {"help", topic},
			{"as", "missing-agent", topic, "--help"}, {"as", "missing-agent", "help", topic},
		} {
			if cliHelp(args) != mcpUsage {
				t.Fatalf("expected static MCP help for %v", args)
			}
			must(t, cli(t.Context(), args))
			count++
		}
	}
	got, err := os.ReadFile(out.Name())
	must(t, err)
	if string(got) != strings.Repeat(mcpUsage+"\n", count) {
		t.Fatal("each request should print only the static MCP help")
	}
	entries, err := os.ReadDir(home)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("MCP help wrote to the empty home or working directory")
	}
}

func TestMCPHelpScope(t *testing.T) {
	for _, key := range []string{"help mcp", "as HANDLE config FORMAT", "as HANDLE connect"} {
		if !strings.Contains(usage, key) {
			t.Errorf("missing %q in general help", key)
		}
	}
	for _, key := range []string{
		"peerfinch current", "join HANDLE", "--here", "can_bind_here",
		"as writer config stdio", "as reviewer config stdio", "as HANDLE connect",
		"private entry", "peerfinch_contacts.self", "config @me FORMAT", "mcp DIR",
		"codex", "codex-inbox", "opencode", "openclaw", "stdio",
	} {
		if !strings.Contains(mcpUsage, key) {
			t.Errorf("missing %q in MCP help", key)
		}
	}
	// A directory or handle can itself be named help, mcp or config.
	for _, args := range [][]string{
		{"mcp", "help"}, {"mcp", "./--help"}, {"mcp", "--help", "extra"},
		{"config", "help", "stdio"}, {"config", "--help", "stdio"}, {"config", "@me", "codex"},
		{"connect"}, {"connect", "--help", "extra"}, {"as", "connect", "connect"},
		{"as", "help", "config", "stdio"}, {"as", "mcp", "config", "opencode"},
		{"as", "config", "connect", "--help", "extra"}, {"as", "writer", "group", "config", "--help"},
	} {
		if cliHelp(args) != "" {
			t.Errorf("help intercepted %v", args)
		}
	}
}
