package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestChatChoiceNamedCommandsAndRunningTools(t *testing.T) {
	identityChat(t)
	ctx := t.Context()
	a, b := newOwned(t, "author"), newOwned(t, "editor")
	q, err := b.queue(a.self.Name, "private draft", nil)
	must(t, err)
	// The host may start an MCP process before the chat selects its agent.
	session, err := probeClient(ctx, b)
	must(t, err)
	defer session.Close()
	read := func() {
		t.Helper()
		var h History
		must(t, invoke(ctx, session, "history", Filter{}, &h))
		if len(h.Messages) != 1 || h.Messages[0].ID != q.Message.ID {
			t.Fatal("lost original question")
		}
	}
	read()
	must(t, selectAgent(ctx, []string{"as", "author", "remember"}, nil, io.Discard))
	for _, cmd := range [][]string{
		{"history"}, {"inbox"}, {"history", "@author", "--sent"},
		{"history", "@author", q.Message.ID}, {"wait", "@author", "1", "--reply-to", q.Message.ID},
		{"connect"}, {"send", "@author"}, {"alias", "self", "Other name"},
	} {
		var out bytes.Buffer
		err := selectAgent(ctx, append([]string{"as", "@editor"}, cmd...), strings.NewReader(`{"text":"wrong chat"}`), &out)
		if !errors.Is(err, errChatConflict) || out.Len() != 0 {
			t.Fatalf("wrong agent accepted %s or returned content: %v", cmd[0], err)
		}
	}
	for name, args := range map[string]any{
		"history": Filter{}, "inbox": Filter{}, "contacts": ContactFilter{},
		"send": map[string]any{"to": "@author", "text": "wrong chat"},
	} {
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "peerfinch_" + name, Arguments: args})
		must(t, err)
		if !r.IsError || r.StructuredContent != nil || len(r.Content) != 1 || r.Content[0].(*mcp.TextContent).Text != errChatConflict.Error() {
			t.Fatalf("wrong agent accepted MCP %s or returned content", name)
		}
	}
	if len(names(filepath.Join(b.path, "sent"))) != 1 || len(names(filepath.Join(b.path, "outbox"))) != 1 || len(names(filepath.Join(b.path, "pending"))) != 0 {
		t.Fatal("wrong chat changed delivery state")
	}
	for _, command := range []string{"status", "inbox"} {
		must(t, selectAgent(ctx, []string{"as", "author", command}, nil, io.Discard))
	}
	// A terminal and a different tool with the same session ID are independent.
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	read()
	must(t, selectAgent(ctx, []string{"as", "editor", "history"}, nil, io.Discard))
	t.Setenv("CODEX_THREAD_ID", testChatID)
	must(t, selectAgent(ctx, []string{"as", "editor", "remember"}, nil, io.Discard))
	read()
}

func TestChatChoiceLegacyListenerAndStatus(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "author"), newOwned(t, "editor")
	chat := bindTaskChat(t, b, testChatID)
	chat.state.From, chat.state.Notices = "author", 3
	chat.save(t)
	bindTaskChat(t, a, "11111111-aabb-1111-2233-0123456789ab")
	status := func() map[string]any {
		t.Helper()
		var buf bytes.Buffer
		must(t, selectAgent(t.Context(), []string{"as", "editor", "alerts", "status"}, nil, &buf))
		var data map[string]any
		must(t, json.Unmarshal(buf.Bytes(), &data))
		return data
	}
	if s := status(); s["this_chat"] != false || s["active"] != true || s["notices"] != nil || s["from"] != nil {
		t.Fatal("wrong listener revealed activity")
	}
	if err := selectAgent(t.Context(), []string{"as", "editor", "inbox"}, nil, io.Discard); !errors.Is(err, errChatConflict) {
		t.Fatalf("older listener did not enforce the same binding: %v", err)
	}
	chat.enter(t)
	if s := status(); s["this_chat"] != true || s["notices"] != float64(3) {
		t.Fatal("lost original listener activity")
	}
}
