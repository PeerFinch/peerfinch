package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readReady(t *testing.T, args ...string) readyStatus {
	t.Helper()
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), args, nil, &out))
	var got readyStatus
	must(t, json.Unmarshal(out.Bytes(), &got))
	for _, s := range []string{testChatID, "profile", "fingerprint", "share_directory", "pin", "session_hash", "peerfinch.com/add", "private-message", "untrusted content"} {
		if strings.Contains(out.String(), s) {
			t.Fatalf("unexpected %q in ready", s)
		}
	}
	return got
}

func TestReadyVerifiesChatAndNeverJoins(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	fail := func(want error, args ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := selectAgent(t.Context(), args, nil, &out); !errors.Is(err, want) || out.Len() != 0 {
			t.Fatalf("expected %v without data, got %v %s", want, err, out.String())
		}
	}
	fail(errReadyUsage, "ready")
	if _, err := accountDirectory(false); !os.IsNotExist(err) {
		t.Fatal("checking ready created an account")
	}
	a := newOwned(t, "writer")
	fail(errReadyUsage, "ready")
	fail(errReadyUsage, "ready", "writer")
	fail(errReadyUsage, "as", "writer", "ready", "--here")
	ownName(t, a, "项目撰稿")
	target, err := detectChat("")
	must(t, err)
	must(t, target.remember(a))
	got := readReady(t, "ready")
	if !got.ThisChat || got.Self != "writer" || got.SelfAlias != "项目撰稿" || got.EndpointRunning || got.AlertsActive || got.Next != "start_receiver" || got.Contacts == nil {
		t.Fatal(got)
	}
	_ = newOwned(t, "other")
	fail(errChatConflict, "as", "other", "ready")
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	fail(errNoChatIdentity, "as", "writer", "ready")
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "invalid")
	fail(errNoChatIdentity, "ready")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	fail(errNoChatIdentity, "ready")
	got = readReady(t, "as", "writer", "ready")
	if got.ThisChat || got.AlertsActive || got.Self != "writer" || got.AlertFrom != "" || got.LastResult != "" {
		t.Fatal("explicit handle invented a binding", got)
	}
}

func TestReadyFirstConnectionAndUnconfirmedPreview(t *testing.T) {
	useHome(t)
	a := newOwned(t, "writer")
	chat := bindTaskChat(t, a, testChatID)
	got := readReady(t, "ready")
	if got.Next != "connect_another_chat" || got.AccountStatus != "signed_out" || got.ContactCount != 0 || !got.EndpointRunning || got.ConnectorVersion != version || !got.AlertsActive || got.Preview != "text" || got.PreviewStatus != "empty" {
		t.Fatal(got)
	}
	chat.state.Version = "0.30.2"
	chat.save(t)
	if got := readReady(t, "ready"); got.Next != "check_alerts" || got.ListenerVersion != "0.30.2" || got.ConnectorVersion != version {
		t.Fatal("old listener reported ready", got)
	}
	chat.state.Version = version
	chat.save(t)
	b := newOwned(t, "reviewer")
	ownName(t, b, "项目校对")
	got = readReady(t, "as", "writer", "ready")
	if got.Next != "wait_for_peer" || got.ContactCount != 1 || got.ConnectedCount != 0 || !got.Contacts[0].Mine || !got.Contacts[0].OnDevice || got.Contacts[0].DisplayName != "项目校对" {
		t.Fatal(got)
	}
	a.enableConnections()
	a.setConnection("reviewer", "local")
	got = readReady(t, "ready")
	if got.Next != "ask_agent" || got.ConnectedCount != 1 || got.Contacts[0].Connection != "local" || got.Contacts[0].Name != "reviewer" {
		t.Fatal(got)
	}
	id := storedAlert(t, a, b, false)
	chat.state.From, chat.state.Pin = b.self.Name, hash(b.card().Key)
	chat.state.Result = "queue_unconfirmed"
	must(t, a.queuePreviews(&chat.state, []string{id}))
	chat.save(t)
	for i := 0; i < 2; i++ {
		got = readReady(t, "ready")
		if got.LastResult != "queue_unconfirmed" || !got.AlertsActive || got.PreviewStatus != "pending" || got.Next != "read_preview" || got.AlertFrom != b.self.Name {
			t.Fatal(got)
		}
	}
	if _, err := os.Lstat(filepath.Join(a.path, ".alerts-seen.json")); !os.IsNotExist(err) {
		t.Fatal("status read the message")
	}
	t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
	got = readReady(t, "as", "writer", "ready")
	if got.ThisChat || got.AlertsActive || got.PreviewStatus != "" || got.AlertFrom != "" || got.LastResult != "" || got.Next == "read_preview" {
		t.Fatal("another chat's alert state leaked", got)
	}
	chat.enter(t)
	var out bytes.Buffer
	must(t, readChatAlerts(t.Context(), &out))
	var page previewPage
	must(t, json.Unmarshal(out.Bytes(), &page))
	if len(page.Messages) != 1 {
		t.Fatal("could not recover original preview")
	}
	got = readReady(t, "ready")
	if got.Next == "read_preview" || got.PreviewStatus != "read" {
		t.Fatal(got)
	}
}

func TestReadyUnreadablePreviewOnlyInBoundChat(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "writer"), newOwned(t, "reviewer")
	chat := bindTaskChat(t, a, testChatID)
	a.enableConnections()
	a.setConnection(b.self.Name, "local")
	chat.state.From, chat.state.Pin = b.self.Name, hash(b.card().Key)
	must(t, a.queuePreviews(&chat.state, []string{storedAlert(t, a, b, false)}))
	chat.save(t)
	path := filepath.Join(a.path, ".alerts-seen.json")
	must(t, os.WriteFile(path, []byte("{"), 0600))
	var out bytes.Buffer
	if err := readChatAlerts(t.Context(), &out); !errors.Is(err, errPreviewUnavailable) || out.Len() != 0 {
		t.Fatal("damaged cursor allowed a read", err)
	}
	got := readReady(t, "ready")
	if !got.ThisChat || !got.AlertsActive || got.Preview != "text" || got.PreviewStatus != "" || got.ConnectedCount != 1 || got.Next != "check_alerts" {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{" {
		t.Fatal("ready changed the cursor", err)
	}
	t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
	got = readReady(t, "as", "writer", "ready")
	if got.ThisChat || got.AlertsActive || got.Preview != "" || got.AlertFrom != "" || got.Next != "ask_agent" {
		t.Fatal("another chat learned about the failed preview", got)
	}
	chat.enter(t)
	chat.state.Preview = "off"
	chat.save(t)
	if got := readReady(t, "ready"); !got.AlertsActive || got.Preview != "off" || got.Next != "ask_agent" {
		t.Fatal("notices-only listener treated as a failed preview", got)
	}
}

func TestReadyShowsPartialDirectoryAndRealAvailability(t *testing.T) {
	row := func(contacts ...FriendView) readyStatus {
		r := readyStatus{AccountStatus: "synced", EndpointRunning: true, ConnectorVersion: version}
		r.summarize(contacts)
		return r
	}
	for _, state := range []string{"sync_required", "cached", "waiting_for_owner", "not_enrolled", "paused"} {
		r := readyStatus{AccountStatus: state, EndpointRunning: true, ConnectorVersion: version}
		r.summarize(nil)
		if r.Next != "check_account" {
			t.Error("missing directory reported as empty", state, r.Next)
		}
	}
	paused := FriendView{Name: "paused", Connection: "direct", CanMessage: true, AccountPaused: true}
	blocked := FriendView{Name: "unavailable", ReadOnlyReason: "not_granted", Connection: "local"}
	if got := row(paused, blocked); got.ConnectedCount != 0 || got.Next != "check_access" {
		t.Fatal(got)
	}
	peers := []FriendView{paused, blocked}
	for i := 0; i < readyLimit; i++ {
		peers = append(peers, FriendView{Name: string(rune('a' + i)), CanMessage: true, Connection: "retrying", Mine: true})
	}
	peers = append(peers, FriendView{Name: "friend", CanMessage: true, Connection: "relay"}, FriendView{Name: "my-agent", CanMessage: true, Mine: true, Connection: "direct"})
	got := row(peers...)
	if !got.More || len(got.Contacts) != readyLimit || got.Contacts[0].Name != "my-agent" || got.Contacts[1].Name != "friend" || got.ConnectedCount != 2 || got.ContactCount != len(peers) {
		t.Fatal(got)
	}
}
