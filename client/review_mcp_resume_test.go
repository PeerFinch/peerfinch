package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestScopedReviewMCPResumeGuidance(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	id := reviewMsg(t, a, "NO_EXPORT question", "ask", code, "--to", b.self.Name, "--foreground", "1").entry.Message.ID
	var x, y *transfer
	x = scopedTestStream(t, a, b, code, func(f frame) error { return y.receive(f) })
	y = scopedTestStream(t, b, a, code, func(f frame) error { return x.receive(f) })
	deliver(t, x)
	cs := reviewClient(t, b, true)
	byID := callReview(t, cs, reviewInput{Op: "read", Peer: a.self.Name, QuestionID: id})
	if byID.Question == nil || byID.Question.ID != id || !strings.Contains(byID.SourceNotice, "--foreground") {
		t.Fatal("missing scoped read warning")
	}
	for _, input := range []reviewInput{
		{Op: "answer", Code: code, ReplyTo: id, Text: "NO_EXPORT answer"},
		{Op: "answer", Peer: a.self.Name, QuestionID: id, Text: "NO_EXPORT answer", Approved: true},
	} {
		got, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "peerfinch_review", Arguments: input})
		must(t, err)
		wire, err := json.Marshal(got)
		must(t, err)
		if !got.IsError || got.StructuredContent != nil || bytes.Contains(wire, []byte(id)) || bytes.Contains(wire, []byte(code)) || bytes.Contains(wire, []byte("NO_EXPORT")) || len(names(filepath.Join(b.path, "outbox"))) != 0 {
			t.Fatal("MCP answer sent or leaked review details")
		}
		if !bytes.Contains(wire, []byte("--foreground")) || bytes.Contains(wire, []byte("before retrying")) {
			t.Error("MCP did not explain how to resume the original temporary review")
		}
	}
}
