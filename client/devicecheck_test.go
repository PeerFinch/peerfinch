//go:build devicecheck

package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

func TestCheckRequiresExplicitConsent(t *testing.T) {
	for _, choice := range []string{"4\n", "4\ny\n", "4\nNO\n", "4\ntest\n", "4\nTEST\n"} {
		called := false
		var out bytes.Buffer
		err := pairMenu(t.Context(), strings.NewReader(choice), &out, func(context.Context, io.Writer) error { called = true; return nil })
		if called != (choice == "4\nTEST\n") || (err == nil) != called {
			t.Fatal("missing consent")
		}
	}
	if pairMenu(t.Context(), strings.NewReader("4\nTEST\n"), io.Discard) == nil {
		t.Fatal("live model enabled in ordinary menu")
	}
}
func TestCheckRequiresOneAutomaticTurnToolAndCode(t *testing.T) {
	start := `{"method":"turn/started","params":{"threadId":"session"}}`
	tool := `{"method":"item/completed","params":{"threadId":"session","item":{"type":"mcpToolCall","server":"peerfinch","tool":"peerfinch_inbox"}}}`
	text := `{"method":"item/completed","params":{"threadId":"session","item":{"type":"agentMessage","text":"Received sample PF-11223344"}}}`
	end := `{"method":"turn/completed","params":{"threadId":"session","turn":{"status":"completed"}}}`
	cases := [][]string{{start, tool, text, end}, {start, text, end}, {tool, text, end}, {start, text, tool, end},
		{start, tool, strings.Replace(text, "11223344", "11223345", 1), end},
		{start, tool, text, strings.Replace(end, "completed\"}}", "failed\"}}", 1)},
		{start, strings.Replace(tool, "session", "other", 1), text, end},
		{start, tool, `{"id":9,"method":"item/commandExecution/requestApproval"}`, text, end}}
	for i, events := range cases {
		app := probeApp{lines: bufio.NewScanner(strings.NewReader(strings.Join(events, "\n")))}
		err := app.turn("session", "peerfinch_inbox", "PF-11223344")
		if (i == 0) != (err == nil) {
			t.Fatalf("observation %d accepted incorrectly, err %v", i, err)
		}
	}
}
func TestCheckRejectsNormalOrUnrelatedProfile(t *testing.T) {
	if runCLI(t.Context(), []string{"trial-inbox", t.TempDir()}) == nil {
		t.Fatal("accepted unrelated profile")
	}
	if runCLI(t.Context(), []string{"mcp", "."}) == nil {
		t.Fatal("device checker used as product")
	}
}
