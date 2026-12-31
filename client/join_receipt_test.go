package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestJoinReceiptUsesReceivingChatSession(t *testing.T) {
	identityChat(t)
	// A terminal cannot predict whether the receiving chat can bind.
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), []string{"join", "author"}, nil, &out))
	var receipt struct {
		Fingerprint string   `json:"fingerprint"`
		Guidance    string   `json:"join_chat_guidance"`
		Legacy      []string `json:"join_from_another_chat"`
		Here        []string `json:"join_from_another_chat_here"`
	}
	must(t, json.Unmarshal(out.Bytes(), &receipt))
	want := []string{"join", "--online", "--with", "author", receipt.Fingerprint}
	if !slices.Equal(receipt.Legacy, want) || !slices.Equal(receipt.Here, append(want, "--here")) {
		t.Fatal("missing bound command or changed the original command")
	}
	for _, word := range []string{"peerfinch current", "can_bind_here", "host_session", "join_from_another_chat_here"} {
		if !strings.Contains(receipt.Guidance, word) {
			t.Fatalf("other chat's setup guidance lacks %q", word)
		}
	}

	// Check the real CLI parser without launching a background process.
	args := slices.Delete(receipt.Here, 1, 2) // omit --online
	if err := selectAgent(t.Context(), args, nil, io.Discard); !errors.Is(err, errNoChatIdentity) {
		t.Fatal("bound command accepted a terminal", err)
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if c := currentFields(t); c["can_bind_here"] != true || c["name"] != nil || c["in_chat_alerts"] != false {
		t.Fatal("expected a new chat without alerts", c)
	}
	must(t, selectAgent(t.Context(), args, nil, io.Discard))
	b := readReady(t, "ready")
	if !b.ThisChat || b.Self == "author" || b.AlertsActive || b.LocalAgentCount != 1 || b.Contacts[0].Name != "author" {
		t.Fatal("second chat did not remember the right agent", b)
	}
	must(t, selectAgent(t.Context(), args, nil, io.Discard))
	if got := readReady(t, "ready"); got.Self != b.Self || got.LocalAgentCount != 1 {
		t.Fatal("retry added or switched identities", got)
	}
}
