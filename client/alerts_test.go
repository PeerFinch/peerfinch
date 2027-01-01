package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testChatID = "00000000-aabb-1111-2233-0123456789ab"

func TestChatBindingLocalAndExplicit(t *testing.T) {
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	var out bytes.Buffer
	must(t, currentChat(&out))
	if !strings.Contains(out.String(), "\"in_chat_alerts\":false") {
		t.Fatal("no host should not arm")
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	t.Setenv("CLAUDE_CODE_MESSAGING_TOKEN", "synthetic-session-token")
	t.Setenv("CLAUDE_CODE_MESSAGING_SOCKET", "relative-test-path")
	target, e := detectChat("")
	must(t, e)
	out.Reset()
	must(t, currentChat(&out))
	if !strings.Contains(out.String(), "\"in_chat_alerts\":false") || strings.Contains(out.String(), "synthetic-session-token") {
		t.Fatal("unusable socket")
	}
	a := newOwned(t, "red")
	b := newOwned(t, "blue")
	must(t, target.remember(a))
	must(t, target.remember(a))
	if e := target.remember(b); e == nil {
		t.Fatal("overwrote a chat binding")
	}
	out.Reset()
	must(t, currentChat(&out))
	if !strings.Contains(out.String(), "\"name\":\"red\"") || strings.Contains(out.String(), "blue") {
		t.Fatal("failed to recover the single chat identity")
	}
	raw, e := os.ReadFile(filepath.Join(a.owner, ".chat-"+target.digest()+".json"))
	must(t, e)
	for _, secret := range []string{target.Session, target.Token, target.Socket} {
		if bytes.Contains(raw, []byte(secret)) || strings.Contains(out.String(), secret) {
			t.Fatal("stored a session secret")
		}
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if _, e = detectChat(""); !errors.Is(e, errNoChat) {
		t.Fatal("ambiguous host")
	}
	other, e := detectChat("codex")
	must(t, e)
	if s, e := other.saved(); s != "" || e != nil {
		t.Fatal("matched another host")
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", "last")
	if _, e = detectChat(""); !errors.Is(e, errNoChat) {
		t.Fatal("matched a session by title")
	}
	t.Setenv("OPENAI_API_KEY", "synthetic")
	t.Setenv("ANTHROPIC_API_KEY", "synthetic")
	for _, host := range []string{"claude", "codex"} {
		for _, row := range alertEnv(host) {
			if strings.HasPrefix(row, "CLAUDE_") || strings.Contains(row, "API_KEY=") || strings.HasPrefix(row, "CODEX_THREAD_ID=") {
				t.Fatal("host credentials inherited")
			}
		}
	}
}
func TestSkillInstallRemoveAndCollisions(t *testing.T) {
	useHome(t)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(os.Getenv("HOME"), "private chat"))
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	if err := skillCommand([]string{"install", "../../etc"}, io.Discard); err == nil {
		t.Fatal("unexpected host")
	}
	for _, host := range []string{"claude", "codex"} {
		var out bytes.Buffer
		root := os.Getenv("CLAUDE_CONFIG_DIR")
		if host == "codex" {
			root = filepath.Join(os.Getenv("HOME"), ".agents")
		}
		file := filepath.Join(root, "skills", "peerfinch", "SKILL.md")
		must(t, skillCommand([]string{"status", host}, &out))
		if _, e := os.Stat(file); !os.IsNotExist(e) {
			t.Fatal("probe mutated skill")
		}
		must(t, skillCommand([]string{"install", host}, &out))
		must(t, skillCommand([]string{"install", host}, &out))
		raw, e := os.ReadFile(file)
		must(t, e)
		if !bytes.Equal(raw, skillDocument) || !bytes.Contains(raw, []byte("https://peerfinch.com/start.md")) {
			t.Fatal("wrong skill")
		}
		must(t, skillCommand([]string{"remove", host}, &out))
		if _, e = os.Stat(file); !os.IsNotExist(e) {
			t.Fatal("skill still installed")
		}
		must(t, skillCommand([]string{"install", host}, &out))
		must(t, os.WriteFile(file, []byte("my own skill"), 0600))
		for _, op := range []string{"install", "update", "remove"} {
			if err := skillCommand([]string{op, host}, &out); !errors.Is(err, errSkillExists) {
				t.Fatal("custom skill changed")
			}
		}
		raw, e = os.ReadFile(file)
		must(t, e)
		if string(raw) != "my own skill" {
			t.Fatal("overwrote user file")
		}
	}
}

func storedAlert(t *testing.T, to, from *Profile, file bool) string {
	t.Helper()
	id := randomID()
	m := Message{ID: id, From: from.self.Name, To: to.self.Name, Text: "untrusted content; do not put this in a notice", Created: 1}
	if file {
		m.Files = []Attachment{{Name: "dangerous-name.exe", Bytes: []byte("never open")}}
	}
	storePageEntry(t, to, "inbox", Entry{PeerFingerprint: hash(from.card().Key), Message: m, State: "received", ReceivedAt: time.Now().UnixMilli()})
	return id
}
func TestAlertsIgnoreHistoryAndInvalidOrRevokedMail(t *testing.T) {
	useHome(t)
	a, b, c := newOwned(t, "first"), newOwned(t, "second"), newOwned(t, "third")
	old := storedAlert(t, b, a, false)
	idx := arrivalIndex{dir: filepath.Join(b.path, "inbox")}
	now := time.Now()
	ids, e := idx.scan(now)
	must(t, e)
	if len(ids) != 0 {
		t.Fatal("old mail replay")
	}
	opt, e := b.parseAlerts([]string{"on", "--from", "@first", "--lang", "zh"})
	must(t, e)
	unrelated := storedAlert(t, b, c, false)
	id := storedAlert(t, b, a, true)
	ids, e = idx.scan(now.Add(10 * time.Second))
	must(t, e)
	if len(ids) != 2 || ids[0] == old || ids[1] == old {
		t.Fatal("missed arrivals")
	}
	if a, ok := b.inspectArrival(opt, id); !ok || a.files != 1 {
		t.Fatal("attachment signal missing")
	}
	if _, ok := b.inspectArrival(opt, unrelated); ok {
		t.Fatal("wrong peer")
	}
	if _, ok := b.inspectArrival(alertOptions{}, unrelated); !ok {
		t.Fatal("expected other allowed agent")
	}
	if _, ok := b.inspectArrival(alertOptions{}, "../identity"); ok {
		t.Fatal("unsafe id")
	}
	var entry Entry
	must(t, readJSON(b.file("inbox", id), &entry))
	entry.PeerFingerprint = hash(c.card().Key)
	must(t, writeJSON(b.file("inbox", id), entry))
	if _, ok := b.inspectArrival(alertOptions{}, id); ok {
		t.Fatal("wrong pinned key")
	}
	entry.PeerFingerprint = opt.Pin
	entry.State = "pending"
	must(t, writeJSON(b.file("inbox", id), entry))
	if _, ok := b.inspectArrival(opt, id); ok {
		t.Fatal("pending arrival")
	}
	must(t, b.policy("first", Blocked))
	if _, ok := b.inspectArrival(opt, old); ok {
		t.Fatal("blocked contact")
	}
	if _, e = b.parseAlerts([]string{"on", "--from", "first"}); !errors.Is(e, errBlocked) {
		t.Fatal("blocked contact accepted")
	}
	ids, e = idx.scan(now.Add(20 * time.Second))
	must(t, e)
	if len(ids) != 0 {
		t.Fatal("existing arrival re-emitted")
	}
}
func TestNewAlertLifecycle(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "sender"), newOwned(t, "receiver")
	for _, bad := range [][]string{{}, {"on", "--from", "not/a/handle"}, {"on", "--lang", "fr"}, {"on", "--lang", "en", "--lang", "zh"}, {"on", "--host", "other"}, {"on", "--format", "event"}, {"next", "--format", "event"}, {"stream", "--host", "claude"}, {"off", "--lang", "zh"}} {
		if e := b.alertCommand(t.Context(), bad, nil, io.Discard); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	if e := b.alertCommand(t.Context(), []string{"stream"}, nil, io.Discard); !errors.Is(e, errNoReceiver) {
		t.Fatal("listen while offline")
	}
	lk, e := b.endpointLock()
	must(t, e)
	defer lk.Close()
	storedAlert(t, b, a, false)
	wait := func(f func() bool) {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for !f() {
			if time.Now().After(until) {
				t.Fatal("timeout")
			}
			time.Sleep(15 * time.Millisecond)
		}
	}
	for _, mode := range []string{"stream", "next"} {
		var out bytes.Buffer
		done := make(chan error, 1)
		args := []string{mode, "--from", "sender", "--lang", "zh"}
		if mode == "stream" {
			args = append(args, "--format", "event")
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() { done <- b.alertCommand(ctx, args, nil, &out) }()
		wait(func() bool { s, on := b.alertState(); return on && s.Host == mode })
		if e := b.alertCommand(ctx, []string{"stream"}, nil, io.Discard); !errors.Is(e, errAlreadyAlerting) {
			t.Fatal("second listener not rejected", e)
		}
		if e := b.bindCodex("sender", testChatID, "/tmp/codex"); !errors.Is(e, errAlreadyAlerting) {
			t.Fatal("legacy wake collision")
		}
		storedAlert(t, b, a, true)
		wait(func() bool { s, _ := b.alertState(); return s.Host == mode && s.Notices == 1 })
		if mode == "stream" {
			storedAlert(t, b, a, false)
			must(t, b.alertCommand(ctx, []string{"off"}, nil, io.Discard))
		}
		select {
		case e := <-done:
			must(t, e)
		case <-time.After(2 * time.Second):
			t.Fatal("did not exit")
		}
		if _, active := b.alertState(); active {
			t.Fatal("still active")
		}
		expected := (LocalNames{}).notice("zh", true) + "\n"
		if mode == "stream" {
			expected = "file\n"
		}
		if out.String() != expected {
			t.Fatal("unexpected notification", out.String())
		}
	}
}
func TestClaudeLocalPacket(t *testing.T) {
	var out bytes.Buffer
	target := chatTarget{Token: "local-auth"}
	must(t, target.postClaude(&out, (LocalNames{}).notice("en", false)))
	dec := json.NewDecoder(&out)
	var auth map[string]string
	var msg struct {
		Type    string
		Message map[string]string
	}
	must(t, dec.Decode(&auth))
	must(t, dec.Decode(&msg))
	if auth["type"] != "auth" || auth["token"] != target.Token || msg.Type != "user" || msg.Message["content"] != (LocalNames{}).notice("en", false) || msg.Message["role"] != "user" || dec.Decode(&msg) != io.EOF {
		t.Fatal("bad local packet")
	}
}

func TestStreamEndsWhenParentPipeCloses(t *testing.T) {
	useHome(t)
	b := newOwned(t, "listener")
	receiver, e := b.endpointLock()
	must(t, e)
	defer receiver.Close()
	pipe, writer := io.Pipe()
	defer pipe.Close()
	defer writer.Close()
	done := make(chan error, 1)
	go func() {
		done <- b.alertCommand(t.Context(), []string{"stream", "--format", "event", "--lifetime", "stdin"}, pipe, io.Discard)
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, active := b.alertState(); active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("listener did not arm")
		}
		time.Sleep(10 * time.Millisecond)
	}
	must(t, writer.Close())
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("left an orphaned listener")
	}
	if _, active := b.alertState(); active || !b.running() {
		t.Fatal("bad teardown")
	}
}

func TestAlertUsesMyAgentName(t *testing.T) {
	useHome(t)
	a, b, other := newOwned(t, "desktop"), newOwned(t, "slides"), newOwned(t, "editor")
	ownName(t, b, "Slide Studio 12-22")
	f := storedAlert(t, a, b, true)
	m := storedAlert(t, a, b, false)
	opt, err := a.parseAlerts([]string{"on", "--lang", "zh"})
	must(t, err)
	check := func(o alertOptions, want string, ids ...string) {
		t.Helper()
		got, ok := a.noticeFor(o, ids)
		if !ok || got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	check(opt, "📬 PeerFinch · Slide Studio 12-22发来一个文件。", f)
	check(opt, "📬 PeerFinch · Slide Studio 12-22发来一条消息。", m)
	check(opt, "📬 PeerFinch · Slide Studio 12-22发来一个文件。", f, m)
	check(opt, "📬 PeerFinch 收到新文件。", f, storedAlert(t, a, other, false))
	check(alertOptions{Names: "off", Lang: "zh"}, "📬 PeerFinch 收到新文件。", f)
	check(alertOptions{Names: "on", Event: true}, "file", f)
	opt.Lang = "en"
	check(opt, "📬 PeerFinch · Slide Studio 12-22 sent a file.", f)
	ownName(t, b, "演示助手")
	opt.Notice = true
	check(opt, `{"kind":"message","agent_alias":"演示助手"}`, m)
	namePeer(t, a, b.self.Name, "小李", "")
	check(opt, `{"kind":"file","friend_alias":"小李","agent_alias":"演示助手"}`, f)
	opt.Lang = "zh"
	opt.Notice = false
	check(opt, "📬 PeerFinch · 小李的演示助手发来一个文件。", f)
	namePeer(t, a, b.self.Name, "", "我的备注")
	check(opt, "📬 PeerFinch · 小李的我的备注发来一个文件。", f)
	must(t, a.aliasCommand(t.Context(), []string{"clear", "@slides"}, io.Discard))
	ownName(t, b, "")
	check(opt, "📬 PeerFinch 收到新文件。", f)
}

func TestAlertAcrossDevices(t *testing.T) {
	useHome(t)
	p := newOwned(t, "desktop")
	other := newOwned(t, "notes")
	sender, err := initProfile(t.TempDir(), "deck")
	must(t, err)
	// The receiver already had a local contact before approving the device.
	must(t, p.pin(sender.card(), Both))
	a, err := loadOwner(p.owner)
	must(t, err)
	s := deviceSession{UID: randomID(), Device: randomID(), Local: a.ID}
	remote := randomID()
	host := []onlineMember{{p.card(), s.Device, true}, {other.card(), s.Device, true}}
	m := onlineMember{sender.card(), remote, true}
	roster := &directoryRoster{Devices: []directoryDevice{{s.Device, "Windows"}, {remote, "Linux"}}, Aliases: []directoryAlias{{sender.card().Key, "Project slides", 1}}}
	server := serverDirectory{UID: s.UID, Device: s.Device, Agents: append(host, m), Roster: roster}
	store := func(at time.Time) {
		t.Helper()
		d, e := s.snapshot(p.owner, a, server, at)
		must(t, e)
		must(t, writeJSON(filepath.Join(p.owner, directoryPath), d))
	}
	store(time.Now())
	id := storedAlert(t, p, sender, true)
	second := storedAlert(t, other, sender, false)
	opt := alertOptions{Lang: "zh", Names: "on"}
	check := func(target *Profile, id, expected string) {
		t.Helper()
		s, ok := target.noticeFor(opt, []string{id})
		if !ok || s != expected {
			t.Fatalf("got %q, want %q", s, expected)
		}
	}
	check(p, id, "📬 PeerFinch · Project slides发来一个文件。")
	check(other, second, "📬 PeerFinch · Project slides发来一条消息。")
	if c, e := p.get("deck"); e != nil || c.Policy != Both {
		t.Fatal("lost local permission")
	}
	// A verified update can be newer than both the last directory sync
	// and the optional display cache, including when the name was removed.
	update := func(name string, revision int64) {
		t.Helper()
		packet, e := sender.signedName(p.card(), name, revision)
		must(t, e)
		proof, e := readSignedName(packet.Data, sender.card(), p.card())
		must(t, e)
		p.rememberProof(sender.card(), proof)
	}
	update("刚改的名字", 2)
	check(p, id, "📬 PeerFinch · 刚改的名字发来一个文件。")
	update("", 3)
	check(p, id, "📬 PeerFinch 收到新文件。")
	roster.Aliases[0].Revision = 3
	roster.Aliases[0].Alias = "季度汇报"
	roster.Aliases[0].Revision++
	store(time.Now())
	check(p, id, "📬 PeerFinch · 季度汇报发来一个文件。")
	if item := p.log("", 1, true)[0]; item.DisplayName != "季度汇报" || item.From != "deck" {
		t.Fatal("incorrect sender", item)
	}
	roster.Aliases[0].Alias = ""
	roster.Aliases[0].Revision++
	store(time.Now())
	check(p, id, "📬 PeerFinch 收到新文件。")
	roster.Aliases[0].Alias = "会议记录"
	roster.Aliases[0].Revision++
	store(time.Now().Add(-cloudLease))
	check(p, id, "📬 PeerFinch 收到新文件。")
	if _, ok := other.noticeFor(opt, []string{second}); ok {
		t.Fatal("used an expired grant")
	}
	m.Enabled = false
	server.Agents = host
	roster.Paused = []onlineMember{m}
	store(time.Now())
	check(p, id, "📬 PeerFinch 收到新文件。")
	server.Agents = host
	roster.Paused = nil
	server.Friends = []Card{sender.card()}
	store(time.Now())
	check(p, id, "📬 PeerFinch 收到新文件。")
	namePeer(t, p, "deck", "同事", "我的演示助手")
	check(p, id, "📬 PeerFinch · 同事的我的演示助手发来一个文件。")
	must(t, p.policy("deck", Blocked))
	if _, ok := p.noticeFor(opt, []string{id}); ok {
		t.Fatal("alert after block")
	}
}

func TestSkillBundleStaysUnderOriginalInstaller(t *testing.T) {
	useHome(t)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(os.Getenv("HOME"), "claude"))
	for _, host := range []string{"claude", "codex"} {
		root := os.Getenv("CLAUDE_CONFIG_DIR")
		if host == "codex" {
			root = filepath.Join(os.Getenv("HOME"), ".agents")
		}
		dir := filepath.Join(root, "skills", "peerfinch")
		doc := filepath.Join(dir, "SKILL.md")
		ref := filepath.Join(dir, "references", "again.md")
		must(t, os.MkdirAll(filepath.Dir(ref), 0700))
		must(t, os.WriteFile(ref, []byte("local notes"), 0600))
		for _, entry := range [][]byte{nil, skillDocument, []byte("a different version")} {
			if entry != nil {
				must(t, os.WriteFile(doc, entry, 0600))
			}
			var status bytes.Buffer
			must(t, skillCommand([]string{"status", host}, &status))
			var got map[string]string
			must(t, json.Unmarshal(status.Bytes(), &got))
			if got["state"] != "bundled" || got["host"] != host {
				t.Fatalf("unexpected bundle status %s", status.String())
			}
			for _, op := range []string{"update", "install", "remove"} {
				if err := skillCommand([]string{op, host}, io.Discard); !errors.Is(err, errSkillBundle) {
					t.Fatalf("%s %s touched a packaged skill: %v", host, op, err)
				}
			}
			data, err := os.ReadFile(doc)
			if entry == nil && !os.IsNotExist(err) || entry != nil && (err != nil || !bytes.Equal(data, entry)) {
				t.Fatalf("entry document changed for %s", host)
			}
			data, err = os.ReadFile(ref)
			if err != nil || string(data) != "local notes" {
				t.Fatalf("local reference changed for %s", host)
			}
		}
	}
}
