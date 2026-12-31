package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func identityChat(t *testing.T) chatTarget {
	t.Helper()
	useHome(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("PEERFINCH_CONNECT", "http://127.0.0.1:1")
	t.Setenv("PEERFINCH_ROUTE", "auto")
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	t.Setenv("CLAUDE_CODE_MESSAGING_TOKEN", "synthetic-recovery-token")
	t.Setenv("CLAUDE_CODE_MESSAGING_SOCKET", "synthetic-recovery-socket")
	target, err := detectChat("")
	must(t, err)
	return target
}

func currentFields(t *testing.T) map[string]any {
	t.Helper()
	var out bytes.Buffer
	must(t, currentChat(&out))
	var result map[string]any
	must(t, json.Unmarshal(out.Bytes(), &result))
	for k := range result {
		switch k {
		case "host", "host_session", "can_bind_here", "in_chat_alerts", "reason", "name", "self_alias", "endpoint_running", "background_verified", "alerts_active", "preview":
		default:
			t.Fatalf("unexpected detail in current: %s", k)
		}
	}
	return result
}

func TestCurrentWithoutStableBinding(t *testing.T) {
	identityChat(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	newOwned(t, "only-agent")
	v := currentFields(t)
	if v["host_session"] != "none" || v["name"] != nil || v["can_bind_here"] != false || v["in_chat_alerts"] != false || !strings.Contains(v["reason"].(string), "Reuse the verified handle") {
		t.Fatal("unbound session suggested an identity", v)
	}
}

func TestCurrentRejectsConflictingHostSessions(t *testing.T) {
	original := identityChat(t)
	ctx := t.Context()
	a, err := joinChat(ctx, "author", "", "", true)
	must(t, err)
	const otherID = "11223344-1234-5678-9012-34567890abcd"
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", otherID)
	b, err := joinChat(ctx, "editor", "", "", true)
	must(t, err)
	before := reviewBytes(t, filepath.Join(a.owner, "account.json"))

	for _, tc := range []struct {
		claude, codex, state, reason string
	}{
		{"bad-claude-id", "", "invalid", "invalid session ID"},
		{"", "bad-codex-id", "invalid", "invalid session ID"},
		{testChatID, otherID, "multiple", "Multiple host session IDs"},
		{testChatID, testChatID, "multiple", "Multiple host session IDs"},
		{"bad-claude-id", otherID, "multiple", "Multiple host session IDs"},
	} {
		t.Setenv("CLAUDE_CODE_SESSION_ID", tc.claude)
		t.Setenv("CODEX_THREAD_ID", tc.codex)
		v := currentFields(t)
		reason, _ := v["reason"].(string)
		if v["host_session"] != tc.state || v["host"] != "" || v["can_bind_here"] != false ||
			v["in_chat_alerts"] != false || len(v) != 5 || !strings.Contains(reason, tc.reason) ||
			strings.Contains(reason, "--here") || strings.Contains(reason, "Reuse") {
			t.Fatal("unsafe session diagnosis", tc.state)
		}
		for _, secret := range []string{tc.claude, tc.codex, original.Token, original.Socket} {
			if secret != "" && strings.Contains(reason, secret) {
				t.Fatal("session detail leaked")
			}
		}
		check := func(err error) {
			t.Helper()
			if !errors.Is(err, errNoChatIdentity) || err.Error() != reason {
				t.Fatal("identity error disagrees with current", tc.state)
			}
		}
		check(selectAgent(ctx, []string{"join", "--here"}, nil, io.Discard))
		check(meetCommand(ctx, []string{"new", "A", "--here"}, io.Discard))
		check(b.rememberHere(ctx, io.Discard))
		check(a.reviewCommand(ctx, []string{"invite"}, nil, io.Discard))
		check(a.followIdentity())
		_, err := a.checkPair("@editor")
		check(err)
		if target, err := localChat(false); err != nil || target != (chatTarget{}) {
			t.Fatal("plain commands must not bind to a session")
		}
	}
	if !bytes.Equal(before, reviewBytes(t, filepath.Join(a.owner, "account.json"))) {
		t.Fatal("session conflict changed membership")
	}
	if _, err := os.Stat(filepath.Join(a.owner, reviewFile)); !os.IsNotExist(err) {
		t.Fatal("session conflict created an invitation")
	}
	for _, tc := range []struct{ claude, codex, name string }{
		{testChatID, "", "author"}, {"", otherID, "editor"},
	} {
		t.Setenv("CLAUDE_CODE_SESSION_ID", tc.claude)
		t.Setenv("CODEX_THREAD_ID", tc.codex)
		if got := currentFields(t); got["host_session"] != "single" || got["name"] != tc.name {
			t.Fatal("lost original session binding")
		}
	}
	t.Setenv("CODEX_THREAD_ID", "")
	if currentFields(t)["host_session"] != "none" || runReview(t, a, "invite").Role != "asker" {
		t.Fatal("explicit handle unusable without host IDs")
	}
}

func TestCurrentHostCapability(t *testing.T) {
	identityChat(t)
	result := currentFields(t)
	if result["host_session"] != "single" || result["can_bind_here"] != true || result["name"] != nil {
		t.Fatal("a valid session alone cannot identify an agent", result)
	}
	for _, key := range []string{"endpoint_running", "background_verified", "alerts_active", "preview"} {
		if _, exists := result[key]; exists {
			t.Fatal("unidentified chat revealed state", key)
		}
	}
	p, err := joinChat(t.Context(), "review", "", "", true)
	must(t, err)
	result = currentFields(t)
	if result["in_chat_alerts"] != false || result["endpoint_running"] != false || result["alerts_active"] != false || result["preview"] != nil {
		t.Fatal("unsupported host with stopped endpoint", result)
	}
	if runtime.GOOS == "windows" {
		return // The Claude test adapter below is a Unix domain socket.
	}
	// Keep the bind address shorter than sun_path even under a deep TMPDIR.
	dir := t.TempDir()
	t.Chdir(dir)
	l, err := net.Listen("unix", "s")
	must(t, err)
	defer l.Close()
	t.Setenv("CLAUDE_CODE_MESSAGING_SOCKET", filepath.Join(dir, "s"))
	lock, err := p.endpointLock()
	must(t, err)
	defer lock.Close()
	result = currentFields(t)
	if result["in_chat_alerts"] != true || result["endpoint_running"] != true || result["alerts_active"] != false || result["preview"] != nil {
		t.Fatal("host supports alerts but no listener was started", result)
	}
	if _, err := os.Stat(filepath.Join(p.path, alertRequestFile)); !os.IsNotExist(err) {
		t.Fatal("status probe tried to start alerts")
	}
}

func TestCurrentListenerIsLocalToOneChat(t *testing.T) {
	target := identityChat(t)
	p, err := joinChat(t.Context(), "review", "", "", true)
	must(t, err)
	lk, err := p.endpointLock()
	must(t, err)
	defer lk.Close()
	listener, err := p.profileLock(alertLockFile)
	must(t, err)
	defer listener.Close()
	state := alertState{ID: randomID(), Host: target.Host, Session: target.digest(), Preview: "text",
		From: "private-sender", Recent: []string{randomID()}, Arrivals: 1}
	must(t, writeJSON(filepath.Join(p.path, alertRequestFile), state.ID))
	check := func(preview string) {
		t.Helper()
		must(t, writeJSON(filepath.Join(p.path, alertStateFile), state))
		row := currentFields(t)
		if row["name"] != "review" || row["endpoint_running"] != true || row["alerts_active"] != (preview != "") {
			t.Fatal("incorrect current listener", row)
		}
		if got, present := row["preview"]; present != (preview != "") || present && got != preview {
			t.Fatal("wrong preview visibility", row)
		}
	}
	check("") // Mere identity recovery cannot act as a listener binding.
	must(t, target.remember(p))
	check("text")
	state.Preview = "off"
	check("off")
	state.Preview = "text"
	state.Host = "codex"
	check("")
	state.Host = target.Host
	other := chatTarget{Host: target.Host, Session: "22334455-1234-5678-9012-34567890abcd"}
	must(t, other.remember(p))
	state.Session = other.digest()
	check("") // An older binding to this profile cannot reveal the new listener.
	if err := readChatAlerts(t.Context(), io.Discard); !errors.Is(err, errPreviewUnavailable) {
		t.Fatal("another chat could read previews", err)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", other.Session)
	check("text")
	must(t, os.Remove(filepath.Join(p.path, alertRequestFile)))
	check("") // A stale state after stop cannot look active.
}

func TestRememberHereNoListener(t *testing.T) {
	target := identityChat(t)
	ctx := t.Context()
	var out bytes.Buffer
	must(t, currentChat(&out))
	if !strings.Contains(out.String(), `"can_bind_here":true`) || !strings.Contains(out.String(), `"in_chat_alerts":false`) {
		t.Fatal("identity support confused with alert support", out.String())
	}
	must(t, selectAgent(ctx, []string{"join", "--here", "review"}, nil, io.Discard))
	p, err := namedProfile("review")
	must(t, err)
	ownName(t, p, "PeerFinch 复核")
	other := newOwned(t, "latest")
	out.Reset()
	must(t, currentChat(&out))
	if !strings.Contains(out.String(), `"name":"review"`) || !strings.Contains(out.String(), `"self_alias":"PeerFinch 复核"`) {
		t.Fatal("did not recover the original agent", out.String())
	}
	data, err := os.ReadFile(filepath.Join(p.owner, ".chat-"+target.digest()+identitySuffix+".json"))
	must(t, err)
	for _, secret := range []string{target.Session, target.Token, target.Socket, p.owner, other.self.Name} {
		if bytes.Contains(data, []byte(secret)) || strings.Contains(out.String(), secret) {
			t.Fatal("unrelated profile data, session details or paths were exposed")
		}
	}
	if s, err := target.saved(); err != nil || s != "" || p.running() || p.alertRunning() {
		t.Fatal("created an alert binding or started a receiver")
	}
	if _, err := boundWorker(p); !errors.Is(err, errTaskChatOnly) {
		t.Fatal("identity pointer treated as a task binding", err)
	}
	if _, ok := p.mailboxChat(); ok || !errors.Is(readChatAlerts(ctx, io.Discard), errPreviewUnavailable) {
		t.Fatal("identity pointer enabled account or message alerts")
	}
	// Enabling alerts later on a different profile must fail before launch.
	lk, err := other.endpointLock()
	must(t, err)
	defer lk.Close()
	if err = other.alertCommand(ctx, []string{"on"}, nil, io.Discard); !errors.Is(err, errChatConflict) {
		t.Fatal("changed identity at alert startup", err)
	}
	if err = target.remember(other); !errors.Is(err, errChatConflict) {
		t.Fatal("overwrote identity during listener startup")
	}
	must(t, target.remember(p))
	if name, err := target.saved(); err != nil || name != p.self.Name {
		t.Fatal("could not explicitly add the original alert binding")
	}
}

func TestRememberHerePairSeparation(t *testing.T) {
	claude := identityChat(t)
	code := randomID()
	meet := func(side string, extra ...string) meeting {
		t.Helper()
		var out bytes.Buffer
		must(t, meetCommand(t.Context(), append([]string{code, side, "--here"}, extra...), &out))
		var m meeting
		must(t, json.Unmarshal(out.Bytes(), &m))
		return m
	}
	a := meet("A")
	if meet("A").Self != a.Self || a.Self == "" {
		t.Fatal("retry lost a remembered identity")
	}
	if err := meetCommand(t.Context(), []string{code, "B", "--here"}, io.Discard); err == nil {
		t.Fatal("same chat took both sides")
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if err := meetCommand(t.Context(), []string{code, "A", "--here"}, io.Discard); err == nil {
		t.Fatal("another host inherited the original identity from the pairing code")
	}
	b := meet("B")
	if b.Peer != a.Self || b.Self == a.Self {
		t.Fatal("two hosts sharing a UUID inherited each other's identity")
	}
	code = randomID()
	if meet("A").Self != b.Self {
		t.Fatal("new pairing changed identity")
	}
	if err := meetCommand(t.Context(), []string{code, "B", "--here", "--as", a.Self}, io.Discard); !errors.Is(err, errChatConflict) {
		t.Fatal("silently switched profiles", err)
	}
	p, err := claude.identity()
	must(t, err)
	if p == nil || p.self.Name != a.Self {
		t.Fatal("changed original identity")
	}
}

func TestRememberHereExplicitRecovery(t *testing.T) {
	original := identityChat(t)
	ctx := t.Context()
	code := randomID()
	p, err := enrollChat(ctx, code, "A", "")
	must(t, err)
	q := newOwned(t, "latest")
	if old, err := original.identity(); err != nil || old != nil {
		t.Fatal("plain meet or join selected an identity")
	}
	must(t, meetCommand(ctx, []string{code, "A", "--as", p.self.Name, "--here"}, io.Discard))
	for _, args := range [][]string{{"join", "--here", q.self.Name}, {"as", q.self.Name, "remember"}} {
		if err = selectAgent(ctx, args, nil, io.Discard); !errors.Is(err, errChatConflict) {
			t.Fatal("conflict accepted", args, err)
		}
	}
	// A fresh chat can explicitly adopt an existing owner-confirmed profile.
	t.Setenv("CLAUDE_CODE_SESSION_ID", "22334455-1234-5678-9012-34567890abcd")
	fresh, err := detectChat("")
	must(t, err)
	if got, err := fresh.identity(); err != nil || got != nil {
		t.Fatal("new chat inherited an agent")
	}
	must(t, selectAgent(ctx, []string{"as", q.self.Name, "remember"}, nil, io.Discard))
	same, err := joinChat(ctx, "", p.self.Name, hash(p.card().Key)[:24], true)
	must(t, err)
	if same.fresh || same.self.Name != q.self.Name {
		t.Fatal("join made a second identity")
	}
	if _, err := joinChat(ctx, "", p.self.Name, "bad", true); !errors.Is(err, errOtherDevice) {
		t.Fatal("recovery bypassed --with fingerprint check")
	}
}

func TestRememberHereDoesNotStealListener(t *testing.T) {
	identityChat(t)
	owner := newOwned(t, "author")
	other := newOwned(t, "other")
	listener := bindTaskChat(t, owner, testChatID)
	ctx := t.Context()
	if err := other.rememberHere(ctx, io.Discard); !errors.Is(err, errChatConflict) {
		t.Fatal("overrode existing listener", err)
	}
	same, err := joinChat(ctx, "", "", "", true)
	must(t, err)
	if same.self.Name != owner.self.Name {
		t.Fatal("did not reuse the original listener's identity")
	}
	t.Setenv("CODEX_THREAD_ID", "22334455-1234-5678-9012-34567890abcd")
	if err := owner.rememberHere(ctx, io.Discard); !errors.Is(err, errAlreadyAlerting) {
		t.Fatal("took another chat's active profile", err)
	}
	if _, err := enrollHere(ctx, randomID(), "A", owner.self.Name, true); !errors.Is(err, errAlreadyAlerting) {
		t.Fatal("meet took another chat's active profile", err)
	}
	s, active := owner.alertState()
	if !active || s.Session != listener.state.Session || s.ID != listener.state.ID {
		t.Fatal("disturbed an active listener")
	}
	// A legacy listener cannot see a newer identity-only pointer. Refuse a
	// conflicting upgrade before the old listener is ever stopped.
	listener.enter(t)
	target, err := detectChat("")
	must(t, err)
	must(t, writeJSON(filepath.Join(owner.path, connectorFile), "old-version"))
	must(t, writeJSON(filepath.Join(owner.owner, ".chat-"+target.digest()+identitySuffix+".json"),
		chatOwner{other.self.Name, hash(other.card().Key)}))
	if err := readChatAlerts(ctx, io.Discard); !errors.Is(err, errPreviewUnavailable) {
		t.Fatal("conflicting legacy binding granted preview access", err)
	}
	if _, err := boundWorker(owner); !errors.Is(err, errTaskChatOnly) {
		t.Fatal("conflicting legacy binding granted task access", err)
	}
	if err := owner.refresh(ctx); !errors.Is(err, errAlreadyAlerting) {
		t.Fatal("conflicting upgrade should preserve the original listener", err)
	}
	if state, active := owner.alertState(); !active || state.ID != listener.state.ID {
		t.Fatal("disturbed a legacy listener")
	}
}

func TestRememberHereInvalidOrMissingHost(t *testing.T) {
	identityChat(t)
	ctx := t.Context()
	for _, pair := range [][2]string{{"", ""}, {testChatID, testChatID}, {"previous", ""}, {"", "wrong"}} {
		t.Setenv("CLAUDE_CODE_SESSION_ID", pair[0])
		t.Setenv("CODEX_THREAD_ID", pair[1])
		if err := selectAgent(ctx, []string{"join", "--here"}, nil, io.Discard); !errors.Is(err, errNoChatIdentity) {
			t.Fatal("invalid host used for join", err)
		}
		if err := meetCommand(ctx, []string{"new", "A", "--here"}, io.Discard); !errors.Is(err, errNoChatIdentity) {
			t.Fatal("invalid host used for meet", err)
		}
	}
	if _, err := accountDirectory(false); !os.IsNotExist(err) {
		t.Fatal("unsupported host created a profile")
	}
}

func TestRememberHereStale(t *testing.T) {
	target := identityChat(t)
	ctx := t.Context()
	p, err := joinChat(ctx, "existing", "", "", true)
	must(t, err)
	path := filepath.Join(p.owner, ".chat-"+target.digest()+identitySuffix+".json")
	assertStale := func() {
		t.Helper()
		if !errors.Is(currentChat(io.Discard), errChatIdentity) {
			t.Fatal("stale identity selected")
		}
		if _, err := joinChat(ctx, "", "", "", true); !errors.Is(err, errChatIdentity) {
			t.Fatal("created a replacement identity", err)
		}
		if _, err := enrollHere(ctx, randomID(), "A", "", true); !errors.Is(err, errChatIdentity) {
			t.Fatal("paired a replacement identity", err)
		}
	}
	must(t, writeJSON(path, chatOwner{p.self.Name, hash([]byte("another key"))}))
	assertStale()
	must(t, os.WriteFile(path, []byte("{"), 0600))
	assertStale()
	must(t, os.Remove(path))
	if os.Symlink(path+"-missing", path) == nil {
		assertStale()
		must(t, os.Remove(path))
	}
	must(t, writeJSON(path, chatOwner{p.self.Name, hash(p.card().Key)}))
	must(t, editAccount(ctx, []string{"remove", p.self.Name, hash(p.card().Key)[:24]}, io.Discard))
	assertStale()
}

func TestRememberHereConcurrent(t *testing.T) {
	target := identityChat(t)
	code := randomID()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			if i%2 == 0 {
				_, err = joinChat(t.Context(), "", "", "", true)
			} else {
				_, err = enrollHere(t.Context(), code, "A", "", true)
			}
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	p, err := target.identity()
	must(t, err)
	if p == nil {
		t.Fatal("missing identity")
	}
	a, err := loadOwner(p.owner)
	must(t, err)
	if len(a.Local) != 1 || a.Chats[hash([]byte("PeerFinch personal conversation\n"+code))].A != p.self.Name {
		t.Fatal("concurrent starts created extra identities")
	}
}
