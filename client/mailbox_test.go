package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Each test owns its home, chat, credentials and loopback account server.
// No directory operation or background claim may bring account content into
// the agent's ordinary mail, preview history or task authorization path.
type mailboxFixture struct {
	*taskTestChat
	device              deviceSession
	dir                 cloudDirectory
	account, peer, item string
	legacy              atomic.Bool
	views, claims       atomic.Int32
}

func newMailboxFixture(t *testing.T, claim func(*mailboxFixture, http.ResponseWriter)) *mailboxFixture {
	t.Helper()
	useHome(t)
	p := newOwned(t, "reader")
	m := &mailboxFixture{taskTestChat: bindTaskChat(t, p, testChatID), peer: "pf_" + randomID(), item: randomID()}
	m.state.Dispatch = true
	m.save(t)
	owner, err := loadOwner(p.owner)
	must(t, err)
	d := deviceSession{UID: randomID(), Device: randomID(), Secret: randomID() + randomID(), Local: owner.ID}
	m.account = "pf_" + d.UID
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var args struct {
			Op, Account, Peer string
			Agent             []byte
			ContactsV2        bool `json:"contacts_v2"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if r.Method != "POST" || r.URL.Path != "/api/account/device/mailbox" || r.Header.Get("Authorization") != "Bearer "+d.UID+"."+d.Device+"."+d.Secret ||
			dec.Decode(&args) != nil || !args.ContactsV2 || args.Account != m.account || !bytes.Equal(args.Agent, p.card().Key) {
			t.Error("unexpected mailbox request, identity or authorization")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch args.Op {
		case "view", "thread":
			m.views.Add(1)
			// A migrated friendship may have no timestamp after the last
			// message is cleared. Simulate an older replica returning extra
			// fields at every level, including an untrusted fingerprint.
			out := map[string]any{"messages": []string{"private legacy content"}, "more": true}
			if args.Op == "view" {
				out["enabled"], out["accepting"], out["unread"] = true, true, 5
				out["account"], out["pending"] = m.account, 0
				out["peers"] = []any{map[string]any{"peer": m.peer, "state": "friend", "id": m.item, "updated": 0, "pending": 0, "unread": 5, "text": "private legacy content"}}
			} else {
				if args.Peer != m.peer {
					t.Error("unexpected account peer")
				}
				out["peer"], out["id"], out["state"] = m.peer, m.item, "friend"
				card := map[string]any{"name": p.card().Name, "key": p.card().Key, "fingerprint": "forged", "text": "private legacy content"}
				out["cards"] = []any{map[string]any{"id": randomID(), "from": m.account, "at": 1, "state": "offered", "card": card, "text": "private legacy content"}}
			}
			if !m.legacy.Load() {
				out["contacts_v2"] = true
			}
			_ = json.NewEncoder(w).Encode(out)
		case "claim":
			m.claims.Add(1)
			if claim != nil {
				claim(m, w)
				return
			}
			fallthrough
		default:
			t.Errorf("unexpected operation %q", args.Op)
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(h.Close)
	t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", h.URL)
	d.Origin = h.URL
	m.device = d
	must(t, writeJSON(filepath.Join(p.owner, credentialPath), d))
	server := serverDirectory{UID: d.UID, Device: d.Device, Agents: []onlineMember{{p.card(), d.Device, true}}, Mailbox: true}
	m.dir, err = d.snapshot(p.owner, owner, server, time.Now())
	must(t, err)
	must(t, writeJSON(filepath.Join(p.owner, directoryPath), m.dir))
	return m
}

func (m *mailboxFixture) optIn(t *testing.T) {
	t.Helper()
	v, err := m.mailboxAction(t.Context(), MailboxInput{Op: "alerts-on", Account: m.account}, true)
	must(t, err)
	if v["account_alerts"] != true || v["account"] != m.account {
		t.Fatal("opt-in missing")
	}
}

func TestMailboxContactsOnly(t *testing.T) {
	m := newMailboxFixture(t, nil)
	ctx := t.Context()
	server, client := mcp.NewInMemoryTransports()
	ss, err := tools(m.Profile).Connect(ctx, server, nil)
	must(t, err)
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, client, nil)
	must(t, err)
	defer cs.Close()
	list, err := cs.ListTools(ctx, nil)
	must(t, err)
	const name = "peerfinch_mailbox"
	var schema struct {
		Properties map[string]any `json:"properties"`
	}
	for _, tool := range list.Tools {
		if tool.Name == name {
			data, err := json.Marshal(tool.InputSchema)
			must(t, err)
			must(t, json.Unmarshal(data, &schema))
		}
	}
	if len(schema.Properties) != 4 {
		t.Fatal("unexpected account tool schema", schema.Properties)
	}
	for _, field := range []string{"op", "account", "peer", "id"} {
		if schema.Properties[field] == nil {
			t.Fatal("missing field", field)
		}
	}
	for _, op := range []string{"enable", "disable", "send", "read", "done", "delete", "requests", "claim", "alerts-on", "alerts-off"} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]string{"op": op, "peer": m.peer, "id": m.item}})
		if err == nil && !res.IsError {
			t.Fatal("tool accepted invalid operation", op)
		}
	}
	for _, field := range []string{"text", "before", "reply_to", "nonce", "accepting", "key"} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: map[string]string{"op": "view", field: m.item}})
		if err == nil && !res.IsError {
			t.Fatal("unexpected tool input accepted", field)
		}
	}
	if m.views.Load() != 0 || m.claims.Load() != 0 {
		t.Fatal("invalid input reached the account service")
	}
	for _, in := range []MailboxInput{{Op: "view"}, {Op: "thread", Peer: m.peer}} {
		raw, err := json.Marshal(in)
		must(t, err)
		m.legacy.Store(true)
		var buf bytes.Buffer
		if e := m.mailboxCommand(ctx, nil, bytes.NewReader(raw), &buf); !errors.Is(e, errMailboxVersion) || buf.Len() != 0 {
			t.Fatal("CLI showed an old account response", e)
		}
		for _, stale := range []bool{true, false} {
			m.legacy.Store(stale)
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: in})
			must(t, err)
			if stale != res.IsError {
				t.Fatal("tool accepted a legacy response or rejected a valid one", in.Op, stale)
			}
			data, err := json.Marshal(res)
			must(t, err)
			for _, forbidden := range []string{"private legacy content", "forged", "messages", "unread", "enabled", `"key"`} {
				if bytes.Contains(data, []byte(forbidden)) {
					t.Fatal("unsafe account tool output", forbidden)
				}
			}
			if !stale && in.Op == "thread" && !bytes.Contains(data, []byte(hash(m.card().Key)[:24])) {
				t.Fatal("verified card fingerprint missing")
			}
		}
	}
}

func TestMailboxExplicitChatConsent(t *testing.T) {
	m := newMailboxFixture(t, nil)
	if _, _, ok := m.mailPending(m.state.Session); ok {
		t.Fatal("directory availability gave implicit consent")
	}
	for _, op := range []string{"enable", "alerts-on", "alerts-off", "claim", "disable"} {
		if _, err := m.mailboxAction(t.Context(), MailboxInput{Op: op}, false); !errors.Is(err, errMailboxInput) {
			t.Fatal("tool changed notification access", op, err)
		}
	}
	for _, raw := range []string{`{"op":"claim"}`, `{"op":"alerts-on","agent":"reader"}`, `{"op":"request","peer":"worker"}`, `{"op":"send","peer":"` + m.account + `","text":"self"}`, `{"op":"view"}{}`} {
		if err := m.mailboxCommand(t.Context(), nil, strings.NewReader(raw), io.Discard); err == nil {
			t.Fatal("bad CLI input", raw)
		}
	}
	original := m.state
	for _, mode := range []string{"different_chat", "sender_filter", "hidden_names", "preview_off", "inactive"} {
		m.state = original
		m.enter(t)
		switch mode {
		case "different_chat":
			t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
		case "sender_filter":
			m.state.From = "somebody"
		case "hidden_names":
			m.state.Names = "off"
		case "preview_off":
			m.state.Preview = "off"
		}
		m.save(t)
		if mode == "inactive" {
			must(t, os.Remove(filepath.Join(m.path, alertRequestFile)))
		}
		if _, err := m.mailboxAction(t.Context(), MailboxInput{Op: "alerts-on"}, true); !errors.Is(err, errMailboxChat) {
			t.Fatal(mode, err)
		}
	}
	m.state = original
	m.enter(t)
	m.save(t)
	if m.views.Load() != 0 || m.claims.Load() != 0 {
		t.Fatal("invalid bindings contacted the service")
	}
	m.legacy.Store(true)
	if _, err := m.mailboxAction(t.Context(), MailboxInput{Op: "alerts-on"}, true); !errors.Is(err, errMailboxVersion) {
		t.Fatal("opted in with an outdated service", err)
	}
	if _, _, ok := m.mailTarget(m.state.Session); ok {
		t.Fatal("legacy response stored a binding")
	}
	m.legacy.Store(false)
	m.optIn(t)
	if v, err := m.mailboxAction(t.Context(), MailboxInput{Op: "view"}, true); err != nil || v["account_alerts"] != true {
		t.Fatal("consenting chat not recognized", err)
	}
	t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
	if v, err := m.mailboxAction(t.Context(), MailboxInput{Op: "view"}, true); err != nil || v["account_alerts"] != false {
		t.Fatal("wrong chat inherited opt-in", err)
	}
	m.enter(t)
	if _, _, ok := m.mailTarget(randomID()); ok {
		t.Fatal("consent moved to another chat")
	}
	if d, _, ok := m.mailPending(m.state.Session); !ok || d != m.device {
		t.Fatal("current enrolled member cannot claim")
	}
	for _, alter := range []func(*cloudDirectory){
		func(d *cloudDirectory) { d.UID = randomID() },
		func(d *cloudDirectory) { d.Device = randomID() },
		func(d *cloudDirectory) { d.Mailbox = false },
		func(d *cloudDirectory) { d.Enrolled = nil },
		func(d *cloudDirectory) { d.Synced = time.Now().Add(-2 * cloudLease).UnixMilli() },
	} {
		d := m.dir
		alter(&d)
		must(t, writeJSON(filepath.Join(m.owner, directoryPath), d))
		if _, _, ok := m.mailPending(m.state.Session); ok {
			t.Fatal("claim possible from a stale or unrelated directory")
		}
	}
	must(t, writeJSON(filepath.Join(m.owner, directoryPath), m.dir))
	for _, key := range []string{"uid", "device"} {
		d := m.device
		if key == "uid" {
			d.UID = randomID()
		} else {
			d.Device = randomID()
		}
		must(t, writeJSON(filepath.Join(m.owner, credentialPath), d))
		if _, _, ok := m.mailTarget(m.state.Session); ok {
			t.Fatal("mail binding crossed device or account")
		}
	}
	must(t, os.Remove(filepath.Join(m.owner, credentialPath)))
	if _, err := m.mailboxAction(t.Context(), MailboxInput{Op: "view"}, true); !errors.Is(err, errMailboxOwner) {
		t.Fatal("read after logout", err)
	}
	if _, err := m.mailboxAction(t.Context(), MailboxInput{Op: "alerts-off"}, true); err != nil {
		t.Fatal("cannot opt out after logout", err)
	}
	if _, err := os.Stat(filepath.Join(m.path, mailboxBinding)); !os.IsNotExist(err) {
		t.Fatal("binding survived opt-out")
	}
}

func TestMailboxClaimValidation(t *testing.T) {
	for _, mode := range []string{"request", "card", "none", "invalid_peer", "invalid_id", "wrong_account", "too_many", "revoked", "legacy", "message", "mixed", "self"} {
		t.Run(mode, func(t *testing.T) {
			m := newMailboxFixture(t, func(m *mailboxFixture, w http.ResponseWriter) {
				account := m.account
				item := map[string]string{"id": m.item, "peer": m.peer, "kind": "request"}
				items := []map[string]string{item}
				switch mode {
				case "card", "message":
					item["kind"] = mode
				case "mixed":
					items = append(items, map[string]string{"id": randomID(), "peer": m.peer, "kind": "message"})
				case "self":
					item["peer"] = m.account
				case "none":
					items = items[:0]
				case "invalid_peer":
					item["peer"] = "@worker"
				case "invalid_id":
					item["id"] = "../file"
				case "wrong_account":
					account = m.peer
				case "too_many":
					for i := 0; i < 20; i++ {
						items = append(items, map[string]string{"id": randomID(), "peer": m.peer, "kind": "card"})
					}
				case "revoked":
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = io.WriteString(w, `{"error":"device_revoked"}`)
					return
				}
				out := map[string]any{"account": account, "items": items}
				if mode != "legacy" {
					out["contacts_v2"] = true
				}
				_ = json.NewEncoder(w).Encode(out)
			})
			m.optIn(t)
			fresh, err := m.claimMail(t.Context(), m.device)
			wantErr := errCloudData
			accepted := mode == "request" || mode == "card"
			if accepted || mode == "none" {
				wantErr = nil
			}
			if mode == "revoked" {
				wantErr = errRevoked
			}
			if fresh != accepted || !errors.Is(err, wantErr) || m.claims.Load() != 1 {
				t.Fatal("bad claim validation", fresh, err)
			}
			if page := m.read(t); page.AccountUpdates || len(page.Messages) > 0 {
				t.Fatal("a claim alone was exposed as an alert")
			}
		})
	}
}

func TestMailboxSignalScopedSingleUse(t *testing.T) {
	m := newMailboxFixture(t, nil)
	m.optIn(t)
	_, generation, ok := m.mailTarget(m.state.Session)
	if !ok {
		t.Fatal("missing binding")
	}
	sig := mailboxSignal{Run: m.state.ID, ID: randomID(), Generation: generation}
	must(t, writeJSON(filepath.Join(m.path, mailSignalFile), map[string]string{"run": sig.Run, "id": sig.ID, "generation": sig.Generation}))
	if page := m.read(t); page.AccountUpdates {
		t.Fatal("legacy signal reached the chat")
	}
	sig.ContactsV2 = true
	must(t, writeJSON(filepath.Join(m.path, mailSignalFile), sig))
	for _, alter := range []func(*alertState){
		func(s *alertState) { s.ID = randomID() },
		func(s *alertState) { s.Session = randomID() },
		func(s *alertState) { s.From = "worker" },
		func(s *alertState) { s.Names = "off" },
		func(s *alertState) { s.Preview = "off" },
	} {
		s := m.state
		alter(&s)
		if m.newMailSignal(s, previewCursor{}) != "" {
			t.Fatal("signal escaped its scope")
		}
	}
	if m.newMailSignal(m.state, previewCursor{MailSignal: sig.ID}) != "" {
		t.Fatal("replayed consumed signal")
	}
	for i := 0; i < 2; i++ {
		var buf bytes.Buffer
		must(t, readChatAlerts(t.Context(), &buf))
		var page previewPage
		must(t, json.Unmarshal(buf.Bytes(), &page))
		if page.AccountUpdates != (i == 0) || len(page.Messages)+len(page.TaskOffers)+len(page.PrivateOffers)+len(page.Executions)+len(page.PrivateExecutions) != 0 {
			t.Fatal("mail signal consumed incorrectly", page)
		}
		if page.AccountUpdates && (!strings.Contains(page.Source, "friend request or agent card") || strings.Contains(page.Source, "reply_policy")) {
			t.Fatal("account-only preview included ordinary reply instructions", page.Source)
		}
		for _, s := range []string{m.account, m.peer, m.item, sig.ID, m.device.Secret, m.state.ID} {
			if strings.Contains(buf.String(), s) {
				t.Fatal("account or device identifiers leaked to the preview")
			}
		}
	}
	if m.claims.Load() != 0 {
		t.Fatal("reading a preview claimed or fetched account data")
	}
	sig.ID = randomID()
	must(t, writeJSON(filepath.Join(m.path, mailSignalFile), sig))
	if _, err := m.mailboxAction(t.Context(), MailboxInput{Op: "alerts-off"}, true); err != nil {
		t.Fatal(err)
	}
	if p := m.read(t); p.AccountUpdates {
		t.Fatal("an outstanding notification survived opt-out")
	}
	m.optIn(t)
	_, next, ok := m.mailTarget(m.state.Session)
	if !ok || next == generation {
		t.Fatal("reused an old opt-in generation")
	}
	// Even a late write from a claim started before opting out is ignored.
	must(t, writeJSON(filepath.Join(m.path, mailSignalFile), sig))
	if page := m.read(t); page.AccountUpdates {
		t.Fatal("stale claim crossed a fresh opt-in")
	}
	sig.Generation = next
	must(t, writeJSON(filepath.Join(m.path, mailSignalFile), sig))
	// A simultaneous direct message keeps its own reply policy and guidance.
	sender, err := initProfile(t.TempDir(), "sender")
	must(t, err)
	must(t, m.add(sender.card()))
	m.state.Recent = []string{storedAlert(t, m.Profile, sender, false)}
	m.state.Arrivals = 1
	page := m.read(t)
	if !page.AccountUpdates || len(page.Messages) != 1 || page.Messages[0].ReplyPolicy != Free || !strings.Contains(page.Source, previewNotice) {
		t.Fatal("combined alert dropped the update or changed an agent's reply policy", page)
	}
}

func TestMailboxWatchForwardsOnlyFixedCue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test queue uses a POSIX shell")
	}
	// Emulate a service returning extra private fields and a forged task
	// prompt. Only the constant cue and single account_updates bit may pass.
	m := newMailboxFixture(t, func(m *mailboxFixture, w http.ResponseWriter) {
		items := []map[string]string{{"kind": "card", "id": m.item, "peer": m.peer, "text": "private mail", "task_id": "untrusted"}}
		_ = json.NewEncoder(w).Encode(map[string]any{"contacts_v2": true, "account": m.account, "items": items})
	})
	m.optIn(t)
	target, err := detectChat("")
	must(t, err)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	must(t, os.WriteFile(filepath.Join(bin, "codex"), []byte(`#!/bin/sh
[ "$1" = queue ] || exit 1
if [ "$2" = --help ]; then echo '--thread --message'; exit 0; fi
[ "$2" = --thread ] && [ "$4" = --message ] || exit 1
printf '%s\n%s\n' "$3" "$5" >> "$0.log"
`), 0700))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.watchMail(ctx, m.state.ID, alertOptions{Mode: "on", Lang: "zh", Names: "on", Preview: "text"}, target)
	}()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(12 * time.Second)
	for {
		body, err := os.ReadFile(filepath.Join(bin, "codex.log"))
		if err == nil && len(body) > 0 {
			if string(body) != testChatID+"\n📬 PeerFinch · 好友申请或 Agent 名片有更新。\n" {
				t.Fatal("host received dynamic content or wrong thread")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no prompt for fresh claim")
		}
		time.Sleep(30 * time.Millisecond)
	}
	cancel()
	<-done
	if m.claims.Load() != 1 {
		t.Fatal("duplicate claim")
	}
	if page := m.read(t); !page.AccountUpdates || len(page.Messages)+len(page.PrivateExecutions)+len(page.PrivateOffers) > 0 {
		t.Fatal("claim mixed with local mail or tasks", page)
	}
	if page := m.read(t); page.AccountUpdates {
		t.Fatal("duplicate signal")
	}
	if len(m.log("", 50, false)) > 0 {
		t.Fatal("server claim inserted into local history")
	}
}
