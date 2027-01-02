package main

import (
	"os"
	"strings"
	"testing"
)

func TestHandoffHelpBeforeOpeningAnyProfile(t *testing.T) {
	useHome(t)
	home := os.Getenv("HOME")
	t.Chdir(home)
	out, err := os.CreateTemp(t.TempDir(), "help")
	must(t, err)
	old := os.Stdout
	os.Stdout = out
	defer func() { os.Stdout = old; must(t, out.Close()) }()
	calls := [][]string{{"help", "handoff"}, {"handoff", "--help"}, {"as", "missing-agent", "handoff", "--help"}}
	for _, args := range calls {
		must(t, cli(t.Context(), args))
	}
	got, err := os.ReadFile(out.Name())
	must(t, err)
	if string(got) != strings.Repeat(handoffUsage+"\n", len(calls)) {
		t.Fatal("expected only handoff help")
	}
	files, err := os.ReadDir(home)
	must(t, err)
	if len(files) != 0 {
		t.Fatal("help wrote state")
	}
}

func TestHandoffHelpScope(t *testing.T) {
	if !strings.Contains(handoffUsage, "handoff save --here --once --approved") || !strings.Contains(handoffUsage, "goal,result_code,question,text,decision") ||
		!strings.Contains(handoffUsage, "--follow-up") || !strings.Contains(onceUsage, "handoff save --here --once") {
		t.Error("missing single-answer save or follow-up guidance")
	}
	if len(handoffUsage) >= 2048 || !strings.Contains(usage, "help handoff") {
		t.Fatal("show a short, discoverable handoff guide")
	}
	for _, s := range []string{"handoff here --goal --approved", "handoff here --patch --approved", "handoff check CODE --patch --working --approved", "--exact-reply", "reply_id", handoffExactReplyGuide, "handoff check CODE --approved", `"revision":1`, "since_revision"} {
		if !strings.Contains(handoffUsage, s) {
			t.Errorf("missing %q from handoff help", s)
		}
	}
	first := handoffUsage[:min(len(handoffUsage), 1024)]
	for _, s := range []string{"handoff here --approved", "handoff open CODE --approved", "handoff open CODE --reply --approved", "no_saved_reply", "unavailable", "handoff save --here --approved", "private", "7 days"} {
		if !strings.Contains(first, s) {
			t.Errorf("missing %q in first KiB", s)
		}
	}
	for _, args := range [][]string{{"handoff", "open", "--help"}, {"handoff", "--help", "--approved"}, {"as", "me", "handoff", "open", "--help"}, {"help", "handoff", "extra"}} {
		if cliHelp(args) == handoffUsage {
			t.Errorf("mistook arguments for asking for help %v", args)
		}
	}
}
