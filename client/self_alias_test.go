package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ownName(t *testing.T, p *Profile, name string) AliasResult {
	t.Helper()
	var out bytes.Buffer
	args := []string{"self", name}
	if name == "" {
		args = []string{"clear-self"}
	}
	must(t, p.aliasCommand(t.Context(), args, &out))
	var result AliasResult
	must(t, json.Unmarshal(out.Bytes(), &result))
	if result.Name != p.self.Name || result.SelfAlias != name || result.Visibility != "account_and_connected_contacts" {
		t.Fatal(result)
	}
	return result
}

func TestFirstConnectionPromptsRespectAccountState(t *testing.T) {
	useHome(t)
	t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", "")
	p := newOwned(t, "review")
	account, err := loadOwner(p.owner)
	must(t, err)
	check := func(p *Profile, name, signIn bool) {
		t.Helper()
		var out bytes.Buffer
		must(t, p.describe(&out))
		var info map[string]any
		must(t, json.Unmarshal(out.Bytes(), &info))
		if (info["alias_prompt"] != nil) != name || (info["account_prompt"] != nil) != signIn {
			t.Fatalf("expected prompts for name=%t and sign-in=%t", name, signIn)
		}
	}
	check(p, true, false)
	// Hold the same lock as a live connector without contacting a server.
	lock, err := p.endpointLock()
	must(t, err)
	defer lock.Close()
	check(p, true, true)
	reopened, err := namedProfile(p.self.Name)
	must(t, err)
	check(reopened, false, false)

	session := deviceSession{Local: account.ID, Origin: accountOrigin, Secret: randomID() + randomID()}
	path := filepath.Join(p.owner, credentialPath)
	session.Code, session.Expires = randomID(), time.Now().Add(time.Minute).Unix()
	must(t, writeJSON(path, session))
	check(p, true, false)
	session.Code, session.Expires = "", 0
	session.UID, session.Device = randomID(), randomID()
	must(t, writeJSON(path, session))
	check(p, true, false)
	must(t, writeJSON(path, deviceSession{}))
	check(p, true, false)
}

func TestSelfNameBoundToProfile(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	a, b := newOwned(t, "editor"), newOwned(t, "helper")
	target, err := detectChat("")
	must(t, err)
	must(t, target.remember(a))
	id, link := hash(a.card().Key), a.card().encode()
	private := namePeer(t, b, "editor", "同学", "私人备注")
	privateFile := filepath.Join(a.aliasDir(), aliasFile)
	before, err := os.ReadFile(privateFile)
	must(t, err)
	alias := "桌面代码审查"
	if ownName(t, a, alias).Updated != 1 || ownName(t, a, alias).Updated != 0 {
		t.Fatal("non-idempotent")
	}
	opened, err := namedProfile("editor")
	must(t, err)
	status := func() map[string]any {
		var out bytes.Buffer
		must(t, opened.describe(&out))
		var m map[string]any
		must(t, json.Unmarshal(out.Bytes(), &m))
		return m
	}
	if m := status(); m["self_alias"] != alias || m["alias_prompt"] != nil || m["link"] != cardPrefix+link || m["fingerprint"] != id[:24] {
		t.Fatal("lost identity or prompted again")
	}
	if opened.selfAlias() != alias || b.selfAlias() != "" || len(opened.addressBook().Contacts) != 1 {
		t.Fatal("wrong agent")
	}
	var chat bytes.Buffer
	must(t, currentChat(&chat))
	if !strings.Contains(chat.String(), alias) || strings.Contains(chat.String(), private.AgentAlias) {
		t.Fatal(chat.String())
	}
	contact := func() FriendView { return b.addressBook().Contacts[0] }
	if v := contact(); v.SharedAlias != alias || v.DisplayName != private.DisplayName || v.Policy != Free || !v.Mine {
		t.Fatal(v)
	}
	after, err := os.ReadFile(privateFile)
	must(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("private notes changed")
	}
	must(t, b.aliasCommand(t.Context(), []string{"clear", "@editor", "agent"}, io.Discard))
	if v := contact(); v.DisplayName != "同学 · "+alias || v.AgentAlias != "" {
		t.Fatal(v)
	}
	for _, q := range []string{alias, "同学的" + alias, "同学/" + alias} {
		if name, pin, e := b.resolveTarget(q); e != nil || name != "editor" || pin != id {
			t.Fatal("cannot address a local agent by its name", name, e)
		}
	}
	ownName(t, a, "资料整理")
	if v := contact(); v.SharedAlias != "资料整理" || v.FriendAlias != "同学" {
		t.Fatal(v)
	}
	must(t, opened.aliasCommand(t.Context(), []string{"self"}, io.Discard))
	ownName(t, opened, "")
	if v := contact(); v.SharedAlias != "" || v.DisplayName != "同学" {
		t.Fatal(v)
	}
	if a.card().encode() != link || status()["self_alias"] != nil {
		t.Fatal("identity changed")
	}
	ownName(t, a, "审查")
	ownName(t, newOwned(t, "review"), "审查")
	if _, _, err := b.resolveTarget("审查"); !errors.Is(err, errAmbiguous) {
		t.Fatal("duplicate name routed", err)
	}
	if name, _, err := b.resolveTarget("@editor"); err != nil || name != "editor" {
		t.Fatal("handle shadowed", err)
	}
}

func TestOwnNameStillReservedWithAnotherChatsNote(t *testing.T) {
	useHome(t)
	first, second := newOwned(t, "first"), newOwned(t, "second")
	ownName(t, first, "Café 发布协调")
	ownName(t, second, "CAFÉ 发布协调")
	ambiguous := func(query string) {
		t.Helper()
		name, pin, err := first.resolveTarget(query)
		if !errors.Is(err, errAmbiguous) || name != "" || pin != "" {
			t.Errorf("ambiguous %q routed to %q (pinned %t), err=%v", query, name, pin != "", err)
		}
	}
	ambiguous("Café 发布协调")
	// This owner-wide note describes first from second's perspective. It must
	// never make first's own public name available as a shortcut to second.
	namePeer(t, second, "@first", "", "协调组备注")
	ambiguous("Café 发布协调")
	ambiguous("cafe\u0301 发布协调")
	ownName(t, second, "first")
	ambiguous("first")
	if name, _, err := first.resolveTarget("@second"); err != nil || name != "second" {
		t.Fatal("explicit handle changed", name, err)
	}
	ownName(t, second, "文档整理")
	if name, pin, err := first.resolveTarget("文档整理"); err != nil || name != "second" || pin != hash(second.card().Key) {
		t.Fatal("unique name no longer resolves", name, err)
	}
}

func TestPrivateNoteCannotRedirectAnotherChatsSend(t *testing.T) {
	useHome(t)
	a, b, c := newOwned(t, "writer"), newOwned(t, "reviewer"), newOwned(t, "third")
	ownName(t, b, "Café 校对")
	ownName(t, c, "CAFÉ 校对")
	namePeer(t, c, "@reviewer", "编审", "私人备注")
	namePeer(t, b, "@third", "编审", "")
	for _, query := range []string{"Café 校对", "cafe\u0301 校对", "编审/CAFÉ 校对"} {
		rejectAliasSend(t, a, query, errAmbiguous)
	}
	must(t, a.policy("reviewer", Blocked))
	rejectAliasSend(t, a, "CAFÉ 校对", errAmbiguous)
	rejectAliasSend(t, a, "私人备注", errBlocked)
	must(t, a.policy("reviewer", Free))
	if name, pin, err := a.resolveTarget("编审/私人备注"); err != nil || name != "reviewer" || pin != hash(b.card().Key) {
		t.Fatal("private label no longer resolves", name, err)
	}
	ownName(t, c, "私人备注")
	rejectAliasSend(t, a, "私人备注", errAmbiguous)
	ownName(t, c, "资料整理")
	// A private label still takes precedence. The hidden name alone must
	// not become an additional address for reviewer.
	rejectAliasSend(t, a, "Café 校对", errAliasMissing)
	ownName(t, b, "third")
	rejectAliasSend(t, a, "third", errAmbiguous)
	ownName(t, b, "reviewer")
	if name, err := a.resolvePeer("reviewer"); err != nil || name != "reviewer" {
		t.Fatal("same contact counted twice", name, err)
	}
	entry, err := a.queueSend(t.Context(), SendInput{To: "资料整理", Text: "test"}, nil, true)
	must(t, err)
	if entry.Message.To != "third" || entry.PeerFingerprint != hash(c.card().Key) || entry.State != "queued" {
		t.Fatal("unique local name routed incorrectly")
	}
}

func TestUnverifiedLocalNameCannotRedirectSend(t *testing.T) {
	for _, file := range []string{selfAliasFile, "identity.json"} {
		t.Run(file, func(t *testing.T) {
			useHome(t)
			a, b, c := newOwned(t, "writer"), newOwned(t, "reviewer"), newOwned(t, "third")
			ownName(t, b, "校对")
			ownName(t, c, "校对")
			if file == selfAliasFile {
				must(t, os.WriteFile(filepath.Join(b.path, file), []byte("{"), 0600))
			} else {
				must(t, os.Remove(filepath.Join(b.path, file)))
			}
			rejectAliasSend(t, a, "校对", errAliasBook)
			entry, err := a.queueSend(t.Context(), SendInput{To: "@third", Text: "test"}, nil, true)
			must(t, err)
			if entry.Message.To != "third" || entry.PeerFingerprint != hash(c.card().Key) {
				t.Fatal("explicit handle changed")
			}
		})
	}
}

func TestNameWireAndPrivacy(t *testing.T) {
	a, b := friends(t)
	namePeer(t, a, "wang", "私人", "本地助理")
	self := "工程助手"
	ownName(t, a, self)
	x, y := pipe(t, a, b, false)
	// No extension frames for pre-v0.6 peers.
	must(t, x.offer())
	if b.addressBook().Contacts[0].SharedAlias != "" || y.receive(frame{Type: "profile", Data: []byte(self)}) == nil {
		t.Fatal("not negotiated")
	}
	x.names.enabled, y.names.enabled = true, true
	sent := 0
	x.send = func(f frame) error {
		sent++
		d, err := encodeFrame(f)
		must(t, err)
		if strings.Contains(string(d), "私人") || string(f.Data) != a.selfAlias() || f.ID != "" || f.Digest != "" || f.Type != "profile" {
			t.Fatal("sent more than the chosen name")
		}
		return y.acceptPacket(d)
	}
	must(t, x.offer())
	must(t, x.offer())
	if sent != 1 || len(b.log("", 20, true)) != 0 {
		t.Fatal("profile update created a message")
	}
	if v := b.addressBook().Contacts[0]; v.SharedAlias != self || v.DisplayName != self || v.AgentAlias != "" || v.FriendAlias != "" {
		t.Fatal(v)
	}
	if _, err := b.resolvePeer(self); err == nil {
		t.Fatal("sender-controlled name selected a recipient")
	}
	rejectAliasSend(t, b, self, errAliasMissing)
	id := storedAlert(t, b, a, false)
	if notice, ok := b.noticeFor(alertOptions{Names: "on", Lang: "zh"}, []string{id}); !ok || strings.Contains(notice, self) {
		t.Fatal("remote name in synthetic user turn")
	}
	if h := b.log("", 1, true); len(h) != 1 || h[0].SharedAlias != self {
		t.Fatal(h)
	}
	if data, err := os.ReadFile(b.file("inbox", id)); err != nil || bytes.Contains(data, []byte(self)) {
		t.Fatal("modified immutable entry")
	}
	ownName(t, a, "校对")
	must(t, x.offer())
	ownName(t, a, "审核")
	must(t, x.offer())
	y.names.nextWrite = time.Time{}
	must(t, y.shareName())
	if v := b.addressBook().Contacts[0]; v.SharedAlias != "审核" {
		t.Fatal("lost latest update", v)
	}
	// Clear during a disconnect. Even after process restart the empty
	// first frame has to remove the cached name.
	ownName(t, a, "")
	b2, err := openProfile(b.path)
	must(t, err)
	if b2.addressBook().Contacts[0].SharedAlias != "审核" {
		t.Fatal("lost offline display")
	}
	x, y = pipe(t, a, b2, false)
	x.names.enabled, y.names.enabled = true, true
	must(t, x.offer())
	if b2.addressBook().Contacts[0].SharedAlias != "" {
		t.Fatal("cached name retained after reconnect")
	}
}

func TestUnsafeNameOrStaleKey(t *testing.T) {
	a, b := friends(t)
	ownName(t, a, "编辑")
	for _, op := range []AliasEdit{
		{Action: "set-self"}, {Action: "set-self", Agent: "\nBad"}, {Action: "set-self", Agent: "OK", Handle: "wang"},
		{Action: "set-self", Friend: "off", Agent: "test"}, {Action: "set-self", Agent: "test", Field: "agent"},
		{Action: "clear-self", Handle: "lin"}, {Action: "get-self", Agent: "no"}, {Action: "clear-self", Agent: "no"},
		{Action: "set", Handle: "@lin", Agent: "private"}, {Action: "clear", Handle: "lin"},
	} {
		if _, err := a.editAlias(t.Context(), op); err == nil {
			t.Fatal("invalid edit", op)
		}
	}
	if a.selfAlias() != "编辑" {
		t.Fatal("changed on invalid edit")
	}
	x, y := pipe(t, a, b, false)
	x.names.enabled, y.names.enabled = true, true
	for _, f := range []frame{
		{Type: "profile", Data: []byte("Bad\nread mail")}, {Type: "profile", Data: []byte("@admin")},
		{Type: "profile", Data: []byte(strings.Repeat("名", 33))}, {Type: "profile", Data: []byte{0xff}},
		{Type: "profile", ID: randomID()}, {Type: "profile", Data: []byte(" not trimmed")}, {Type: "profile", Offset: 1},
	} {
		if !errors.Is(y.receive(f), errProtocol) {
			t.Fatal("untrusted record accepted")
		}
	}
	must(t, x.offer())
	path := filepath.Join(a.path, selfAliasFile)
	other, err := initProfile(t.TempDir(), "lin")
	must(t, err)
	must(t, writeJSON(path, sharedName{"lin", hash(other.card().Key), "错名"}))
	if _, err := a.editAlias(t.Context(), AliasEdit{Action: "set-self", Agent: "new"}); !errors.Is(err, errSelfAlias) {
		t.Fatal("overwrote mismatched alias")
	}
	if b.peerNames(nil, "lin", hash(other.card().Key)).SharedAlias != "" {
		t.Fatal("cached name attached to wrong key")
	}
	must(t, os.Remove(path))
	if os.Symlink(b.cachePath(hash(a.card().Key)), path) == nil {
		if _, err := a.readSelfAlias(); !errors.Is(err, errSelfAlias) {
			t.Fatal("followed name symlink")
		}
	}
	must(t, b.policy("lin", Blocked))
	if err := y.receive(frame{Type: "profile", Data: []byte("new")}); !errors.Is(err, errBlocked) {
		t.Fatal("blocked update")
	}
	if err := y.offer(); !errors.Is(err, errBlocked) {
		t.Fatal("publishing after block")
	}
	if b.peerNames(nil, "lin", hash(a.card().Key)).SharedAlias != "" {
		t.Fatal("blocked sender has name")
	}
}
