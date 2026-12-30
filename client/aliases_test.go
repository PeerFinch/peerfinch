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
)

func namePeer(t *testing.T, p *Profile, h, friend, agent string) AliasResult {
	t.Helper()
	result, e := p.editAlias(t.Context(), AliasEdit{Action: "set", Handle: h, Friend: friend, Agent: agent})
	must(t, e)
	return result
}

func rejectAliasSend(t *testing.T, p *Profile, query string, want error) {
	t.Helper()
	entry, err := p.queueSend(t.Context(), SendInput{To: query, Text: "test"}, nil, true)
	if !errors.Is(err, want) || entry.Message.ID != "" {
		t.Errorf("send %q resolved to %q, got %v, want %v", query, entry.Message.To, err, want)
	}
	for _, dir := range []string{"sent", "pending", "outbox"} {
		if len(names(filepath.Join(p.path, dir))) != 0 {
			t.Fatalf("send %q wrote to %s", query, dir)
		}
	}
}

func TestAliasHandleCollisionIgnoresCase(t *testing.T) {
	useHome(t)
	a, b, c := newOwned(t, "first"), newOwned(t, "second"), newOwned(t, "third")
	namePeer(t, a, "@second", "José", "third")
	for _, query := range []string{"third", "Third", " THIRD "} {
		rejectAliasSend(t, a, query, errAmbiguous)
	}
	must(t, a.policy("third", Blocked))
	rejectAliasSend(t, a, "Third", errAmbiguous)
	rejectAliasSend(t, a, "@third", errBlocked)
	must(t, a.policy("third", Send))
	entry, err := a.queueSend(t.Context(), SendInput{To: "@third", Text: "test"}, nil, true)
	must(t, err)
	if entry.Message.To != "third" || entry.PeerFingerprint != hash(c.card().Key) || entry.State != "awaiting_owner" {
		t.Fatal("explicit handle lost its identity or policy")
	}
	if name, pin, err := a.resolveTarget("JOSE\u0301"); err != nil || name != "second" || pin != hash(b.card().Key) {
		t.Fatal("unique private label no longer resolves", name, err)
	}
}

func TestTwoLevelAliasesOnOneComputer(t *testing.T) {
	useHome(t)
	a, b, c, d := newOwned(t, "first"), newOwned(t, "second"), newOwned(t, "third"), newOwned(t, "last")
	bCard := b.card().encode()
	result := namePeer(t, a, "@second", "老王", "无人机助手")
	if result.DisplayName != "老王 · 无人机助手" || result.Name != "second" {
		t.Fatal(result)
	}
	namePeer(t, a, "third", "老王", "编程助手")
	namePeer(t, a, "last", "老李", "无人机助手")
	for _, who := range []string{"老王", "无人机助手"} {
		if _, err := a.resolvePeer(who); !errors.Is(err, errAmbiguous) {
			t.Fatal("multiple matches", who, err)
		}
	}
	for _, who := range []string{"老王的无人机助手", "老王/无人机助手", "老王 · 无人机助手", "@second", "second"} {
		if h, err := a.resolvePeer(who); err != nil || h != "second" {
			t.Fatal("failed to resolve", who, h, err)
		}
	}
	for _, op := range []AliasEdit{
		{Action: "set", Handle: "third", Agent: "无人机助手"},
		{Action: "rename-friend", Friend: "老王", NewFriend: "老李"},
		{Action: "set", Handle: "missing", Friend: "老王"},
		{Action: "set", Handle: "first", Friend: "老王"},
	} {
		if _, err := a.editAlias(t.Context(), op); err == nil {
			t.Fatal("unexpected edit", op)
		}
	}
	// An alias written in one conversation is visible to another local
	// agent, but never makes a contact visible to itself or to strangers.
	view, e := d.contactsForFriend(t.Context(), d.localNames(), "老王")
	must(t, e)
	if len(view.Contacts) != 2 || !view.Contacts[0].Mine || view.Contacts[0].Policy != Free {
		t.Fatal(view)
	}
	view, e = b.contactsForFriend(t.Context(), b.localNames(), "老王")
	must(t, e)
	if len(view.Contacts) != 1 || view.Contacts[0].Name != c.self.Name {
		t.Fatal(view)
	}
	if b.card().encode() != bCard {
		t.Fatal("renamed public identity")
	}
	must(t, a.aliasCommand(t.Context(), []string{"rename-friend", "老王", "王工"}, io.Discard))
	if h, e := d.resolvePeer("王工的编程助手"); e != nil || h != "third" {
		t.Fatal(h, e)
	}
	must(t, d.aliasCommand(t.Context(), []string{"clear", "@third", "agent"}, io.Discard))
	if v := a.localNames()[hash(c.card().Key)]; v.Friend != "王工" || v.Agent != "" {
		t.Fatal(v)
	}
	must(t, d.aliasCommand(t.Context(), []string{"clear", "third"}, io.Discard))
	if h, e := a.resolvePeer("王工"); e != nil || h != "second" {
		t.Fatal(h, e)
	}
	if _, e := a.resolvePeer("老王"); !errors.Is(e, errAliasMissing) {
		t.Fatal(e)
	}
}

func TestAliasesOnlyInLocalViews(t *testing.T) {
	useHome(t)
	a, b, c := newOwned(t, "first"), newOwned(t, "second"), newOwned(t, "third")
	id := storedAlert(t, a, b, true)
	other := storedAlert(t, a, c, false)
	must(t, a.policy("second", Send))
	namePeer(t, a, "second", "老王", "无人机助手")
	target, pin, e := a.resolveTarget("老王的无人机助手")
	must(t, e)
	if pin != hash(b.card().Key) {
		t.Fatal("no key binding")
	}
	entry, e := a.queuePinned(t.Context(), target, pin, "hello", nil)
	must(t, e)
	if entry.Message.To != "second" || entry.State != "awaiting_owner" {
		t.Fatal("policy changed", entry)
	}
	raw, e := os.ReadFile(a.file("sent", entry.Message.ID))
	must(t, e)
	if strings.Contains(string(raw), "老王") || strings.Contains(string(raw), "助手") || strings.Contains(string(raw), "alias") {
		t.Fatal("leaked to persisted transport")
	}
	incoming := a.log("second", 20, false)
	if len(incoming) != 2 || incoming[0].DisplayName != "老王 · 无人机助手" || incoming[1].AgentAlias != "无人机助手" {
		t.Fatal(incoming)
	}
	mail, e := a.awaitMail(t.Context(), "second", false, "", 1)
	must(t, e)
	if len(mail.Messages) != 1 || mail.Messages[0].FriendAlias != "老王" {
		t.Fatal(mail)
	}
	o, e := a.parseAlerts([]string{"on", "--from", "老王/无人机助手", "--lang", "zh"})
	must(t, e)
	if o.Pin != pin || o.From != "second" {
		t.Fatal(o)
	}
	want := func(opt alertOptions, ids []string, expect string) {
		t.Helper()
		got, ok := a.noticeFor(opt, ids)
		if !ok || got != expect {
			t.Fatal(got, expect)
		}
	}
	want(o, []string{id, other}, "📬 PeerFinch · 老王的无人机助手发来一个文件。")
	o.From, o.Pin = "", ""
	want(o, []string{id, other}, "📬 PeerFinch 收到新文件。")
	o.Lang = "en"
	want(o, []string{id}, "📬 PeerFinch · 老王 · 无人机助手 sent a file.")
	namePeer(t, a, "second", "", "飞行助手")
	o.Notice = true
	want(o, []string{id}, `{"kind":"file","friend_alias":"老王","agent_alias":"飞行助手"}`)
	o.Names = "off"
	want(o, []string{id}, `{"kind":"file"}`)
	o.Event = true
	want(o, []string{id}, "file")
	if _, e := a.queuePinned(t.Context(), target, hash(c.card().Key), "test", nil); !errors.Is(e, errBlocked) {
		t.Fatal("wrong pin accepted")
	}
	must(t, a.policy("second", Blocked))
	if _, e := a.queuePinned(t.Context(), target, pin, "test", nil); !errors.Is(e, errBlocked) {
		t.Fatal("block bypassed")
	}
	if _, ok := a.noticeFor(o, []string{id}); ok {
		t.Fatal("blocked arrival")
	}
	if len(a.addressBook().Contacts) != 1 {
		t.Fatal("blocked contact visible")
	}
}

func TestAliasesFailClosed(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "first"), newOwned(t, "second")
	_ = newOwned(t, "third")
	for _, bad := range []string{"", " ", "老\n王", "a://b", "@third", "王\u202e先生", "x\u200b", "x\ufe0f", "Ａ\u034f", "x\u3164", "a-", "a..b", "<b>", "a  b", strings.Repeat("字", 33), string([]byte{0xfe})} {
		if _, e := cleanAlias(bad); !errors.Is(e, errAliasName) {
			t.Fatal("unsafe name", bad)
		}
	}
	namePeer(t, a, "second", "Jose\u0301", "third")
	if n, e := a.resolvePeer("JOSÉ"); e != nil || n != "second" {
		t.Fatal(n, e)
	}
	if _, e := a.resolvePeer("third"); !errors.Is(e, errAmbiguous) {
		t.Fatal("aliased someone else's handle")
	}
	if n, e := a.resolvePeer("@third"); e != nil || n != "third" {
		t.Fatal(n, e)
	}
	book, e := a.readAliases()
	must(t, e)
	if v := book.lookup("third", hash(b.card().Key)); v.DisplayName != "" {
		t.Fatal("wrong handle labelled")
	}
	if v := book.lookup("second", hash([]byte("a different key"))); v.DisplayName != "" {
		t.Fatal("new contact labelled")
	}
	file := filepath.Join(a.aliasDir(), aliasFile)
	delete(book, hash(b.card().Key))
	book[hash([]byte("a different key"))] = aliasRecord{Name: "second", Friend: "second"}
	must(t, writeJSON(file, book))
	if _, e := a.resolvePeer("second"); !errors.Is(e, errAmbiguous) {
		t.Fatal("stale alias resolved to bare handle")
	}
	must(t, os.WriteFile(file, []byte(`{"x":{"name":"third","agent":"no"}}`), 0600))
	if _, e := a.resolvePeer("third"); !errors.Is(e, errAliasBook) {
		t.Fatal("allowed unreadable address book")
	}
	if _, e := a.editAlias(t.Context(), AliasEdit{Action: "set", Handle: "second", Agent: "clear"}); !errors.Is(e, errAliasBook) {
		t.Fatal("overwrote broken data")
	}
	if h, e := a.resolvePeer("@second"); e != nil || h != "second" {
		t.Fatal("canonical handle unavailable")
	}
	id := storedAlert(t, a, b, false)
	if n, ok := a.noticeFor(alertOptions{Names: "on", Lang: "zh"}, []string{id}); !ok || n != "📬 PeerFinch 收到新消息。" {
		t.Fatal(n)
	}
	must(t, os.Remove(file))
	dest := filepath.Join(t.TempDir(), "untouched")
	must(t, os.WriteFile(dest, []byte("{}"), 0600))
	if e := os.Symlink(dest, file); e == nil {
		if _, e := a.readAliases(); !errors.Is(e, errAliasBook) {
			t.Fatal("followed symlink")
		}
	}
}

func TestAliasConcurrentUpdates(t *testing.T) {
	useHome(t)
	a, b, c, d := newOwned(t, "first"), newOwned(t, "second"), newOwned(t, "third"), newOwned(t, "last")
	ctx := t.Context()
	edited := make(chan error, 3)
	for _, p := range []*Profile{b, c, d} {
		go func() {
			_, err := p.editAlias(ctx, AliasEdit{Action: "set", Handle: "first", Friend: "Rae"})
			if err == nil {
				_, err = a.editAlias(ctx, AliasEdit{Action: "set", Handle: p.self.Name, Friend: "Team", Agent: p.self.Name})
			}
			edited <- err
		}()
	}
	for range 3 {
		must(t, <-edited)
	}
	if len(a.localNames()) != 4 {
		t.Fatal("lost edit")
	}
	var out bytes.Buffer
	must(t, a.aliasCommand(ctx, []string{"list", "Team"}, &out))
	var l ContactList
	must(t, json.Unmarshal(out.Bytes(), &l))
	if len(l.Contacts) != 3 {
		t.Fatal("incomplete group")
	}
}
