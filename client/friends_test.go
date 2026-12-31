package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func useHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "APPDATA", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(key, home)
	}
	// A fresh profile has no host chat. Fixtures can opt in after useHome.
	for _, key := range []string{"CODEX_THREAD_ID", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN"} {
		t.Setenv(key, "")
	}
	dir, err := defaultPath()
	must(t, err)
	if !strings.HasPrefix(dir, home+string(os.PathSeparator)) {
		t.Fatal("unexpected profile path")
	}
}
func localCLI(t *testing.T, args ...string) map[string]string {
	t.Helper()
	out := new(bytes.Buffer)
	must(t, liveCommand(t.Context(), args, strings.NewReader(""), out))
	result := map[string]string{}
	must(t, json.Unmarshal(out.Bytes(), &result))
	return result
}

func TestOwnerSetupAndPublicLinks(t *testing.T) {
	useHome(t)
	a, b := friends(t)
	link := cardPrefix + a.card().encode()
	if x := localCLI(t, "inspect", link); x["name"] != a.self.Name || x["link"] != link {
		t.Fatal("unexpected public data")
	}
	if x := localCLI(t, "inspect", strings.Replace(link, "#", "?lang=zh#", 1)); x["link"] != link {
		t.Fatal("localized link lost its canonical identity")
	}
	path, _ := defaultPath()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("inspection created a profile")
	}
	for _, input := range []string{"", link + "#more", link + "?a=1", link + "/", "https://peerfinch.com.evil.invalid/add/#" + a.card().encode(), strings.Replace(link, "https", "http", 1), link + "%20", "pf1.invalid", "../identity.json"} {
		if _, err := publicCard(input); err == nil {
			t.Fatal("accepted invalid friend link")
		}
	}
	x := localCLI(t, "setup", "@kai")
	if x["name"] != "kai" || x["link"] != localCLI(t, "setup")["link"] || x["profile"] != path || x["share_directory"] != filepath.Join(path, "share") {
		t.Fatal("lost identity")
	}
	if _, err := myProfile(true, "another"); err == nil {
		t.Fatal("replaced existing identity")
	}
	owner, err := myProfile(false, "")
	must(t, err)
	for _, format := range []string{"stdio", "opencode", "openclaw", "codex", "codex-inbox"} {
		var out bytes.Buffer
		must(t, configSnippet(&out, owner, format, "/usr/local/bin/peerfinch"))
		if !strings.Contains(out.String(), `"connect"`) || strings.Contains(out.String(), path) {
			t.Fatal("default profile emitted a private service command")
		}
	}
	lock, err := owner.profileLock(".contacts.lock")
	must(t, err)
	if err = owner.pin(a.card(), Free); !errors.Is(err, errBusy) {
		t.Fatal("concurrent owner changed the address book")
	}
	must(t, lock.Close())
	if _, err = owner.addFriend(x["link"], Free); err == nil {
		t.Fatal("added own identity")
	}
	if _, err = owner.addFriend(link, "unknown"); err == nil {
		t.Fatal("accepted unknown policy")
	}
	r := localCLI(t, "friend", link, Send)
	if r["friend"] != a.self.Name || r["policy"] != Send || r["your_link"] != x["link"] {
		t.Fatal("wrong identity")
	}
	if localCLI(t, "friend", link, Free)["policy"] != Send {
		t.Fatal("re-adding relaxed the existing policy")
	}
	replacement := Card{a.self.Name, b.card().Key}
	if _, err = owner.addFriend(replacement.encode(), Free); err == nil {
		t.Fatal("overwrote pinned key")
	}
	must(t, owner.policy(a.self.Name, Blocked))
	if _, err = owner.addFriend(link, Free); err == nil || len(owner.addressBook().Contacts) != 0 {
		t.Fatal("unblocked a friend")
	}
	if _, err = owner.queue(a.self.Name, "no", nil); !errors.Is(err, errBlocked) {
		t.Fatal("queued for a blocked friend")
	}
}

func TestDefaultOwnerCommands(t *testing.T) {
	useHome(t)
	a, _ := friends(t)
	me := localCLI(t, "setup")
	if !strings.HasPrefix(me["name"], "finch-") || me["link"] != localCLI(t, "me")["link"] {
		t.Fatal("expected persistent handle")
	}
	localCLI(t, "friend", a.card().encode(), Send)
	var out bytes.Buffer
	issue := func(data string) error {
		return liveCommand(t.Context(), []string{"send", "@" + a.self.Name}, strings.NewReader(data), &out)
	}
	for _, text := range []string{`{}`, `{"to":"other","text":"x"}`, `{"text":"x"}{}`, `{"files":["../identity.json"]}`, `{"text":"x","approve":true}`} {
		if issue(text) == nil {
			t.Fatal("unexpected send input")
		}
	}
	must(t, issue(`{"text":"check the build"}`))
	var result SendOutput
	must(t, json.Unmarshal(out.Bytes(), &result))
	if result.State != "awaiting_owner" || !validID.MatchString(result.ID) {
		t.Fatal("approval not honored")
	}
	p, err := myProfile(false, "")
	must(t, err)
	if rows := p.log(a.self.Name, 20, false); len(rows) != 1 || rows[0].ID != result.ID {
		t.Fatal("history missing")
	}
}

func TestFriendRoutesAndNegotiation(t *testing.T) {
	for _, s := range []string{"https://user:password@example.com", "http://example.com", "https://example.com/path", "file://test", "https://example.com#x", "https://example.com?q=1", "https://x:invalid/", "//other"} {
		if _, err := friendRoute(s, ""); err == nil {
			t.Fatal("bad origin")
		}
	}
	r, err := friendRoute("", "")
	must(t, err)
	if r.origin != friendOrigin || r.mode != "auto" || r.local || !r.friends || r.pilot != "" {
		t.Fatal("bad defaults")
	}
	if _, err := friendRoute("", "unexpected"); err == nil {
		t.Fatal("unexpected route")
	}
	a := onlineHello{Protocol: friendProtocol, Room: "room", Nonce: "nonce", Mode: "auto", Relay: true}
	for _, row := range []struct {
		one, two            string
		enabled, dir, relay bool
	}{
		{"auto", "auto", true, true, true}, {"auto", "relay", true, false, true}, {"direct", "auto", true, true, false},
		{"relay", "direct", true, false, false}, {"relay", "relay", false, false, false}, {"auto", "auto", false, true, false},
		{"auto", "bad", true, false, false},
	} {
		x, y := a, a
		x.Mode = row.one
		y.Mode = row.two
		y.Relay = row.enabled
		d, r := chooseRoute(x, y)
		if d != row.dir || r != row.relay {
			t.Fatal("route was not mutual")
		}
	}
	b := a
	b.Nonce = "other"
	if d, r := chooseRoute(a, b); d || r {
		t.Fatal("accepted another handshake")
	}
}

func TestFriendCertificates(t *testing.T) {
	a, b := friends(t)
	rogue, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	for _, change := range []string{"none", "leader", "follower"} {
		t.Run(change, func(t *testing.T) {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			must(t, err)
			defer ln.Close()
			left, err := net.DialTimeout("tcp4", ln.Addr().String(), time.Second)
			must(t, err)
			defer left.Close()
			right, err := ln.Accept()
			must(t, err)
			defer right.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			one, two := a.card(), b.card()
			if change == "leader" {
				two.Key = rogue
			}
			if change == "follower" {
				one.Key = rogue
			}
			failure := make(chan error, 1)
			go func() {
				defer right.Close()
				server, err := friendTLS(ctx, right, b, one, false)
				if err == nil {
					var data []byte
					data, err = getPacket(server)
					if err == nil {
						err = putPacket(server, data)
					}
				}
				failure <- err
			}()
			client, err := friendTLS(ctx, left, a, two, true)
			var packet []byte
			if err == nil {
				err = putPacket(client, []byte("hello"))
			}
			if err == nil {
				packet, err = getPacket(client)
			}
			left.Close()
			other := <-failure
			if change == "none" {
				must(t, err)
				must(t, other)
				if string(packet) != "hello" {
					t.Fatal("bad delivery")
				}
			} else if err == nil || other == nil || ctx.Err() != nil || !strings.Contains(err.Error()+other.Error(), "peer does not match pinned contact") {
				t.Fatal("a changed key passed authentication")
			}
		})
	}
}

func TestPacketBounds(t *testing.T) {
	for _, b := range [][]byte{nil, {0}, {0, 0}, {255, 255}, {0, 2, 1}} {
		if _, err := getPacket(bytes.NewReader(b)); err == nil {
			t.Fatal("invalid length")
		}
	}
	if putPacket(io.Discard, nil) == nil || putPacket(io.Discard, make([]byte, 32769)) == nil {
		t.Fatal("invalid output length")
	}
	var buf bytes.Buffer
	must(t, putPacket(&buf, []byte("1")))
	must(t, putPacket(&buf, []byte("2")))
	for _, want := range []string{"1", "2"} {
		got, err := getPacket(&buf)
		must(t, err)
		if string(got) != want {
			t.Fatal("crossed packet boundary")
		}
	}
}

func TestUseHomeIsolatesHost(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", testChatID)
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	t.Setenv("CLAUDE_CODE_MESSAGING_SOCKET", "synthetic-socket")
	t.Setenv("CLAUDE_CODE_MESSAGING_TOKEN", "synthetic-token")
	useHome(t)
	if _, state := inspectChat(""); state != sessionNone {
		t.Fatal("temporary profile inherited an active host")
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	if target, state := inspectChat(""); state != sessionSingle || target != (chatTarget{Host: "claude", Session: testChatID}) {
		t.Fatal("temporary session unavailable or inherited a messaging channel")
	}
}
