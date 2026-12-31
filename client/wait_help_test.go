package main

import (
	"os"
	"strings"
	"testing"
)

func TestWaitHelpBeforeSetup(t *testing.T) {
	useHome(t)
	home := os.Getenv("HOME")
	t.Chdir(home)
	out, err := os.CreateTemp(t.TempDir(), "help")
	must(t, err)
	old := os.Stdout
	os.Stdout = out
	defer func() { os.Stdout = old; must(t, out.Close()) }()
	forms := [][]string{{"wait", "--help"}, {"as", "missing-agent", "wait", "--help"}, {"help", "wait"}}
	for _, args := range forms {
		must(t, cli(t.Context(), args))
	}
	got, err := os.ReadFile(out.Name())
	must(t, err)
	if string(got) != strings.Repeat(waitUsage+"\n", len(forms)) {
		t.Fatal("wait help should not look up a contact")
	}
	entries, err := os.ReadDir(home)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("reading help wrote state")
	}
}

func TestWaitHelpScope(t *testing.T) {
	if len(waitUsage) > 1280 || !strings.Contains(usage, "help wait") {
		t.Fatal("keep wait help short and discoverable")
	}
	for _, needle := range []string{"history PEER --received", "wait PEER 20 AFTER_INBOX_ID", "--reply-to SENT_ID", "parent_delivery", "--replies-to SENT_ID", "do not start a receiver", "no reason to resend", "Only with permission", "--foreground", "1 to 60"} {
		if !strings.Contains(waitUsage, needle) {
			t.Errorf("missing %q", needle)
		}
	}
	for _, args := range [][]string{{"wait", "help"}, {"wait", "--help", "5"}, {"as", "self", "wait", "--help", "10"}, {"help", "wait", "--foreground"}} {
		if cliHelp(args) == waitUsage {
			t.Errorf("unexpected help for %v", args)
		}
	}
}
