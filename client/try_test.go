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
	"sync"
	"testing"
	"time"
)

func newOwned(t *testing.T, name string) *Profile {
	t.Helper()
	p, e := joinAgent(t.Context(), name, "", "")
	must(t, e)
	return p
}
func TestAccountStartsEmptyAndJoinsExactlyOne(t *testing.T) {
	useHome(t)
	var out bytes.Buffer
	must(t, accountList(t.Context(), true, &out))
	if out.String() != "{\"agents\":[]}\n" {
		t.Fatal("expected no starter contacts")
	}
	x := newOwned(t, "builder")
	if len(x.contacts()) != 0 || len(x.log("", 10, false)) != 0 {
		t.Fatal("unexpected content")
	}
	if _, e := joinAgent(t.Context(), "review", "builder", "not-verified"); e == nil {
		t.Fatal("wrong fingerprint")
	}
	if len(x.contacts()) != 0 {
		t.Fatal("failure added someone")
	}
	y, e := joinAgent(t.Context(), "review", "@builder", hash(x.card().Key)[:24])
	must(t, e)
	if x.card().Key.Equal(y.card().Key) {
		t.Fatal("identity reuse")
	}
	z := newOwned(t, "qa")
	for _, p := range []*Profile{x, y, z} {
		book := p.addressBook()
		if book.Self != p.self.Name || len(book.Contacts) != 2 {
			t.Fatal("incomplete membership")
		}
		for _, c := range book.Contacts {
			if c.Policy != Free || !c.Mine || c.Name == book.Self {
				t.Fatal("wrong default")
			}
		}
		again, e := namedProfile("@" + p.self.Name)
		must(t, e)
		if !again.card().Key.Equal(p.card().Key) {
			t.Fatal("regenerated identity")
		}
		out.Reset()
		must(t, configSnippet(&out, p, "stdio", "/bin/peerfinch"))
		var data struct {
			Servers map[string]struct {
				Args []string `json:"args"`
			} `json:"mcpServers"`
		}
		must(t, json.Unmarshal(out.Bytes(), &data))
		if strings.Join(data.Servers["peerfinch"].Args, " ") != "as "+p.self.Name+" connect" {
			t.Fatal("wrong identity in config")
		}
	}
	for _, name := range []string{"builder", "@builder", "../foo", "A", "@me"} {
		if _, e := joinAgent(t.Context(), name, "", ""); e == nil {
			t.Fatal("invalid or duplicate handle accepted")
		}
	}
}
func TestNoForeignSelfEnrollment(t *testing.T) {
	useHome(t)
	x := newOwned(t, "builder")
	stranger, e := initProfile(t.TempDir(), "review")
	must(t, e)
	c := stranger.card()
	_, e = x.addFriend(c.encode(), Send)
	must(t, e)
	if book := x.addressBook(); len(book.Contacts) != 1 || book.Contacts[0].Mine {
		t.Fatal("friend became sibling")
	}
	if _, e = joinAgent(t.Context(), "review", "", ""); e == nil {
		t.Fatal("overshadowed existing key")
	}
	if e = editAccount(t.Context(), []string{"link", c.encode(), hash(c.Key)[:24]}, io.Discard); e == nil {
		t.Fatal("enrolled existing external friend")
	}
	if _, e = x.addFriend(c.encode(), Free); e != nil {
		t.Fatal(e)
	}
	entry, e := x.queue(c.Name, "check me", nil)
	must(t, e)
	if entry.State != "awaiting_owner" {
		t.Fatal("approval bypass")
	}
	y := newOwned(t, "qa")
	if len(y.contacts()) != 1 {
		t.Fatal("external contacts propagated to sibling")
	}
	if _, e = y.get("review"); e == nil {
		t.Fatal("learned another agent's friends")
	}
	if _, e = x.awaitMail(t.Context(), "", true, entry.Message.ID, 1); e == nil {
		t.Fatal("sent cursor accepted")
	}
}
func TestOwnerOverridesBlockAndRemoval(t *testing.T) {
	useHome(t)
	x := newOwned(t, "builder")
	y := newOwned(t, "review")
	must(t, x.policy("review", Send))
	z := newOwned(t, "other")
	msg, e := x.queue("review", "file soon", nil)
	must(t, e)
	if msg.State != "awaiting_owner" {
		t.Fatal(msg.State)
	}
	must(t, x.policy("review", Blocked))
	if _, e = x.addFriend(y.card().encode(), Free); e == nil {
		t.Fatal("blocked contact re-added")
	}
	if _, e = x.queue("review", "not approved", nil); e == nil {
		t.Fatal("override lost")
	}
	if e = editAccount(t.Context(), []string{"remove", "review", "bad"}, io.Discard); e == nil {
		t.Fatal("removed without fingerprint")
	}
	must(t, editAccount(t.Context(), []string{"remove", "review", hash(y.card().Key)[:24]}, io.Discard))
	if _, e = namedProfile("review"); e == nil {
		t.Fatal("removed profile selectable")
	}
	if _, e = z.queue("review", "after removal", nil); e == nil {
		t.Fatal("retained personal access")
	}
	if _, e = y.queue("builder", "silently regained", nil); e == nil {
		t.Fatal("orphaned contact can send")
	}
	if _, e = x.addFriend(y.card().encode(), Free); e == nil {
		t.Fatal("old member bypassed removal")
	}
	if _, e = os.Stat(filepath.Join(y.path, "identity.json")); e != nil {
		t.Fatal("local identity deleted")
	}
}
func TestOwnerDirectoryRejectsUnreadablePolicyAndSymlink(t *testing.T) {
	useHome(t)
	x := newOwned(t, "builder")
	newOwned(t, "review")
	must(t, x.policy("review", Both))
	must(t, os.WriteFile(x.file("personal", "review"), []byte("{"), 0600))
	if _, e := x.get("review"); e == nil {
		t.Fatal("silently downgraded invalid policy")
	}
	must(t, os.WriteFile(filepath.Join(x.owner, "account.json"), []byte("{"), 0600))
	if _, e := x.get("review"); e == nil {
		t.Fatal("accepted invalid roster")
	}
	if _, e := joinAgent(t.Context(), "third", "", ""); e == nil {
		t.Fatal("replaced invalid roster")
	}
	useHome(t)
	dir, e := accountDirectory(true)
	must(t, e)
	if e = os.Symlink(t.TempDir(), memberPath(dir, "review")); e != nil {
		t.Skip("symlinks not available")
	}
	if _, e = joinAgent(t.Context(), "review", "", ""); e == nil {
		t.Fatal("symbolic link accepted")
	}
}
func TestExplicitOwnershipOnAnotherDevice(t *testing.T) {
	useHome(t)
	x := newOwned(t, "private")
	remote, e := initProfile(t.TempDir(), "travel")
	must(t, e)
	c := remote.card()
	if e = editAccount(t.Context(), []string{"link", c.encode(), strings.Repeat("0", 24)}, io.Discard); e == nil {
		t.Fatal("wrong fingerprint")
	}
	must(t, editAccount(t.Context(), []string{"link", cardPrefix + c.encode(), hash(c.Key)[:24]}, io.Discard))
	mine, local := x.relation(c)
	if !mine || local {
		t.Fatal("wrong device kind")
	}
	if _, e = namedProfile("travel"); e == nil {
		t.Fatal("remote key selected locally")
	}
	if cc, e := x.get("travel"); e != nil || cc.Policy != Free {
		t.Fatal("not authorized")
	}
	must(t, editAccount(t.Context(), []string{"remove", "travel", hash(c.Key)[:24]}, io.Discard))
	if _, e = x.get("travel"); e == nil {
		t.Fatal("removed key has access")
	}
}
func TestMeetingOneChatAtATime(t *testing.T) {
	useHome(t)
	code := randomID()
	first, e := enrollChat(t.Context(), code, "B", "")
	must(t, e)
	info, e := first.meeting(code, "B")
	must(t, e)
	if info.Peer != "" || info.State != "waiting_for_other_agent" || len(first.contacts()) != 0 {
		t.Fatal("other side invented")
	}
	same, e := enrollChat(t.Context(), code, "B", "")
	must(t, e)
	if !same.card().Key.Equal(first.card().Key) {
		t.Fatal("retry replaced first identity")
	}
	if _, e = enrollChat(t.Context(), code, "A", first.self.Name); e == nil {
		t.Fatal("chat connected to itself")
	}
	second, e := enrollChat(t.Context(), code, "A", "")
	must(t, e)
	info, e = first.meeting(code, "B")
	must(t, e)
	if info.Peer != second.self.Name || info.State != "offline" || info.Policy != Free || info.Running {
		t.Fatal("false online state")
	}
	if _, e = enrollChat(t.Context(), code, "A", first.self.Name); e == nil {
		t.Fatal("changed a meeting slot")
	}
	if _, e = enrollChat(t.Context(), "bad", "A", ""); e == nil {
		t.Fatal("malformed code accepted")
	}
	if _, e = enrollChat(t.Context(), code, "C", ""); e == nil {
		t.Fatal("malformed role accepted")
	}
	must(t, first.policy(second.self.Name, Blocked))
	if _, e = first.meeting(code, "B"); e == nil {
		t.Fatal("blocked connection ready")
	}
}
func TestSimultaneousConversationJoins(t *testing.T) {
	useHome(t)
	code := randomID()
	var wg sync.WaitGroup
	for n := 0; n < 8; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := enrollChat(t.Context(), code, []string{"A", "B"}[n%2], ""); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	dir, e := accountDirectory(false)
	must(t, e)
	a, e := loadOwner(dir)
	must(t, e)
	if len(a.Local) != 2 || len(a.Chats) != 1 {
		t.Fatal("duplicate registrations")
	}
}
func TestWaitUsesOwnReceivedMailOnly(t *testing.T) {
	useHome(t)
	p := newOwned(t, "planner")
	y := newOwned(t, "review")
	outside, e := initProfile(t.TempDir(), "external")
	must(t, e)
	must(t, p.add(outside.card()))
	add := func(from string, when int64) string {
		id := randomID()
		must(t, writeJSON(p.file("inbox", id), Entry{Message: Message{ID: id, From: from, To: "planner", Text: "hello"}, State: "received", ReceivedAt: when}))
		return id
	}
	cursor := add("review", 1)
	add("external", 8)
	next := add("review", 3)
	for _, tc := range []struct {
		peer, after, id string
		mine            bool
	}{
		{"", "", next, true}, {"review", cursor, next, true}, {"review", cursor, next, false},
	} {
		v, e := p.awaitMail(t.Context(), tc.peer, tc.mine, tc.after, 1)
		must(t, e)
		if len(v.Messages) != 1 || v.Messages[0].ID != tc.id || v.Messages[0].Notice == "" {
			t.Fatal("bad result")
		}
	}
	tctx, stop := context.WithTimeout(t.Context(), 80*time.Millisecond)
	defer stop()
	if _, e = p.awaitMail(tctx, y.self.Name, true, next, 10); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal("stale answer or uncancellable wait")
	}
	h, e := p.awaitMail(t.Context(), "review", true, next, 1)
	must(t, e)
	if len(h.Messages) != 0 {
		t.Fatal("invented answer on timeout")
	}
	if _, e = p.awaitMail(t.Context(), "", true, "", 301); e == nil {
		t.Fatal("unbounded wait")
	}
}
