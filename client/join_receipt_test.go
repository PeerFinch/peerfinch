package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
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

func readBriefJoin(t *testing.T, out *bytes.Buffer) briefJoinReceipt {
	t.Helper()
	if out.Len() >= 2048 || !bytes.HasPrefix(out.Bytes(), []byte(`{"name":"`)) {
		t.Fatalf("expected a complete, name-first receipt below 2 KiB, got %d bytes", out.Len())
	}
	var fields map[string]json.RawMessage
	must(t, json.Unmarshal(out.Bytes(), &fields))
	for _, k := range []string{"name", "created_identity", "host_session", "this_chat", "version", "endpoint_running", "background_verified", "connector_version", "alerts_active"} {
		if fields[k] == nil {
			t.Fatalf("missing %s", k)
		}
		delete(fields, k)
	}
	for k := range fields {
		switch k {
		case "listener_version", "self_alias", "account_notice", "alias_prompt", "account_prompt":
		default:
			t.Fatalf("unrelated field %s", k)
		}
	}
	var r briefJoinReceipt
	must(t, json.Unmarshal(out.Bytes(), &r))
	return r
}

func TestBriefJoinBoundedWithLocalContacts(t *testing.T) {
	for _, session := range []hostSession{sessionNone, sessionSingle} {
		t.Run(string(session), func(t *testing.T) {
			identityChat(t)
			here := session == sessionSingle
			if !here {
				t.Setenv("CLAUDE_CODE_SESSION_ID", "")
			}
			for i := range 17 {
				newOwned(t, fmt.Sprintf("private-contact-%02d", i))
			}
			name := strings.Repeat("z", 31)
			p, err := joinChat(t.Context(), name, "", "", here)
			must(t, err)
			// Same locks and markers as a managed child, with no network or
			// actual alert activity in the test process.
			(&resumeFixture{Profile: p}).startReceiver(t)
			var full bytes.Buffer
			must(t, p.describe(&full))
			if full.Len() <= 4096 || !strings.Contains(full.String(), "private-contact-00") ||
				bytes.Contains(full.Bytes()[:4096], []byte(`"name":"`+name+`"`)) {
				t.Fatal("expected the original receipt to lose its own name when clipped at 4 KiB")
			}
			check := func() briefJoinReceipt {
				t.Helper()
				var out bytes.Buffer
				must(t, p.briefJoin(&out, here))
				r := readBriefJoin(t, &out)
				t.Logf("full receipt %d bytes, brief receipt %d bytes", full.Len(), out.Len())
				if !r.CreatedIdentity || r.Session != session || r.ThisChat != here || r.Name != name ||
					r.Version != version || r.ConnectorVersion != version || !r.EndpointRunning || !r.BackgroundVerified ||
					r.AlertsActive || r.ListenerVersion != "" || r.AccountPrompt != accountPrompt ||
					strings.Contains(out.String(), "private-contact-") || strings.Contains(out.String(), testChatID) {
					t.Fatal("wrong identity, scope, or receiver in brief join")
				}
				return r
			}
			if r := check(); r.SelfAlias != "" || r.AliasPrompt != aliasPrompt {
				t.Fatal("lost the one-time naming hint")
			}
			alias := strings.Repeat("𠀀", 32) // 32 letters, four UTF-8 bytes each
			ownName(t, p, alias)
			if r := check(); r.SelfAlias != alias || r.AliasPrompt != "" {
				t.Fatal("existing name changed or was requested again")
			}
			if got := currentFields(t)["name"]; here && got != name || !here && got != nil {
				t.Fatal("receipt changed this chat's binding")
			}
			reader, writer := io.Pipe()
			must(t, reader.Close())
			defer writer.Close()
			err = p.briefJoin(writer, here)
			if !errors.Is(err, io.ErrClosedPipe) || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "Do not join again") {
				t.Fatal("lost recovery guidance on a failed receipt", err)
			}
		})
	}
}

func TestBriefJoinReusesOnlyThisChat(t *testing.T) {
	target := identityChat(t)
	p, err := joinChat(t.Context(), "author", "", "", true)
	must(t, err)
	(&resumeFixture{Profile: p}).startReceiver(t)
	must(t, target.remember(p))
	listener, err := p.profileLock(alertLockFile)
	must(t, err)
	defer listener.Close()
	state := alertState{ID: randomID(), Host: target.Host, Version: version, From: "private-sender", Session: target.digest()}
	must(t, writeJSON(filepath.Join(p.path, alertRequestFile), state.ID))
	for i, args := range [][]string{
		{"join", "--online", "--here", "--brief"},
		{"join", "--brief", "author", "--online", "--here"},
		{"join", "--here", "--brief", "--online", "@author"},
	} {
		if i > 0 {
			state.Session = hash([]byte("another-chat"))
		}
		must(t, writeJSON(filepath.Join(p.path, alertStateFile), state))
		var out bytes.Buffer
		must(t, selectAgent(t.Context(), args, nil, &out))
		r := readBriefJoin(t, &out)
		if r.CreatedIdentity || !r.ThisChat || r.Name != "author" || !r.BackgroundVerified ||
			r.AliasPrompt != "" || r.AccountPrompt != "" || strings.Contains(out.String(), state.From) ||
			r.AlertsActive != (i == 0) || (r.ListenerVersion == version) != (i == 0) {
			t.Fatal("changed identity, repeated a prompt, or exposed another chat's listener")
		}
	}
	if a, err := p.members(); err != nil || len(a.Local) != 1 || !p.alertRunning() {
		t.Fatal("changed local membership or listener")
	}
}

func TestBriefJoinRejectsAmbiguityBeforeCreation(t *testing.T) {
	identityChat(t)
	t.Setenv("PEERFINCH_ROUTE", "invalid") // even a failed guard cannot launch a child
	reject := func(args ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := selectAgent(t.Context(), append([]string{"join"}, args...), nil, &out); err == nil || out.Len() != 0 {
			t.Fatal("unexpected join or output", args)
		}
		if _, err := accountDirectory(false); !os.IsNotExist(err) {
			t.Fatal("invalid request reached identity creation", args)
		}
	}
	reject("--brief", "--here")
	reject("--brief", "--online")
	reject("--brief", "--online", "--here", "--brief")
	reject("--brief", "--online", "--here", "--unknown")
	reject("--brief", "--online", "--here", "--with", "other", "pin")
	reject("--online", "--here", "--with", "other", "--brief")
	reject("--brief", "--online", "--here", "@")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	reject("--online", "--brief")
	reject("--online", "--brief", "--here")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", "invalid")
	reject("--online", "--brief")
	t.Setenv("CODEX_THREAD_ID", "")
	reject("--online", "--brief", "--here")
}

func TestBriefJoinFailureKeepsOneIdentity(t *testing.T) {
	target := identityChat(t)
	t.Setenv("PEERFINCH_ROUTE", "invalid")
	other := newOwned(t, "private-author")
	ownName(t, other, "Private Alias")
	var out bytes.Buffer
	join := func(name string) error {
		t.Helper()
		err := selectAgent(t.Context(), []string{"join", name, "--brief", "--online", "--here"}, nil, &out)
		if err == nil || out.Len() != 0 || strings.Contains(err.Error(), other.self.Name) || strings.Contains(err.Error(), other.selfAlias()) {
			t.Fatal("failure produced a receipt or disclosed another profile")
		}
		return err
	}
	if err := join(other.self.Name); !errors.Is(err, errNameTaken) {
		t.Fatal(err)
	}
	if err := join("reader"); !strings.Contains(err.Error(), "saved @reader") || !strings.Contains(err.Error(), "do not join twice") {
		t.Fatal("failed start lost its saved handle", err)
	}
	if err := join("different"); !errors.Is(err, errChatConflict) {
		t.Fatal(err)
	}
	p, err := target.identity()
	must(t, err)
	if p == nil || p.self.Name != "reader" || p.running() {
		t.Fatal("lost this chat's identity or started a receiver on failure")
	}
	if err := other.briefJoin(&out, true); !errors.Is(err, errChatIdentity) || out.Len() != 0 {
		t.Fatal("mismatched binding produced a receipt")
	}
	// A broken pointer in a newly opened chat is never an empty binding.
	t.Setenv("CLAUDE_CODE_SESSION_ID", "11223344-1234-5678-9012-34567890abcd")
	newChat, err := localChat(true)
	must(t, err)
	must(t, os.Mkdir(filepath.Join(p.owner, ".chat-"+newChat.digest()+identitySuffix+".json"), 0700))
	if err := join("replacement"); !errors.Is(err, errChatIdentity) {
		t.Fatal(err)
	}
	if a, err := other.members(); err != nil || len(a.Local) != 2 {
		t.Fatal("failure created a replacement profile")
	}
}

func TestBriefJoinOverlappingStart(t *testing.T) {
	for _, scenario := range []string{"ready", "stopped", "foreground", "stale", "unbound", "canceled", "busy"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				target := identityChat(t)
				p, err := joinChat(t.Context(), "author", "", "", true)
				must(t, err)
				lock, err := p.profileLock(".start.lock")
				must(t, err)
				defer lock.Close()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var out bytes.Buffer
				done := make(chan error, 1)
				go func() {
					done <- selectAgent(ctx, []string{"join", "--online", "--brief", "--here"}, nil, &out)
				}()
				synctest.Wait()
				if len(done) != 0 || out.Len() != 0 {
					t.Fatal("reported before the receiver change settled")
				}
				switch scenario {
				case "ready", "stale", "unbound":
					f := &resumeFixture{Profile: p}
					f.startReceiver(t)
					if scenario == "stale" {
						must(t, f.managed.Close())
					}
					if scenario == "unbound" {
						must(t, os.Remove(filepath.Join(p.owner, ".chat-"+target.digest()+identitySuffix+".json")))
					}
				case "foreground":
					f, err := p.endpointLock()
					must(t, err)
					defer f.Close()
				case "canceled":
					cancel()
				}
				id := p.resumeValue(startFile)
				if scenario != "busy" && scenario != "canceled" {
					must(t, lock.Close())
				}
				started := time.Now()
				err = <-done
				if scenario == "ready" {
					must(t, err)
					r := readBriefJoin(t, &out)
					if r.Name != p.self.Name || r.CreatedIdentity || !r.ThisChat || !r.EndpointRunning || !r.BackgroundVerified ||
						r.ConnectorVersion != version || r.AlertsActive || r.AliasPrompt != "" || r.AccountPrompt != "" {
						t.Fatal("duplicate join changed identity, prompts or receiver")
					}
				} else if err == nil || out.Len() != 0 {
					t.Fatal("reported a start without a live, bound receiver")
				}
				if scenario == "canceled" && !errors.Is(err, errWriteCanceled) ||
					scenario == "busy" && (!errors.Is(err, errReceiverChanging) || time.Since(started) > time.Second) {
					t.Fatal("unbounded wait or lost cancellation", err)
				}
				a, err := loadOwner(p.owner)
				must(t, err)
				if len(a.Local) != 1 || a.Local[0].Name != p.self.Name || p.resumeValue(startFile) != id {
					t.Fatal("replayed a join or receiver change")
				}
			})
		})
	}
}
