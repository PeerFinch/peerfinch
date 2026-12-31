package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadyLocalAgentNamesAndPolicy(t *testing.T) {
	useHome(t)
	a := newOwned(t, "builder")
	bindTaskChat(t, a, testChatID)
	if r := readReady(t, "ready"); r.LocalAgentCount != 0 || r.LocalAgent != nil {
		t.Fatal(r)
	}
	b := newOwned(t, "tester")
	ownName(t, b, "上传测试")
	r := readReady(t, "ready")
	if r.LocalAgentCount != 1 || r.LocalAgent == nil || r.LocalAgent.Name != "tester" ||
		r.LocalAgent.DisplayName != "上传测试" || r.LocalAgent.Connection != "waiting" || r.Next != "wait_for_peer" {
		t.Fatal("lost the only local contact or overstated availability", r)
	}
	namePeer(t, a, "@tester", "团队", "验收")
	r = readReady(t, "ready")
	if r.LocalAgent == nil || r.LocalAgent.DisplayName != "团队 · 验收" || *r.LocalAgent != r.Contacts[0] {
		t.Fatal("local alias was lost or changed the destination", r)
	}
	// A prior hint must not bypass the current contact policy.
	input := SendInput{To: "@" + r.LocalAgent.Name, Text: "上传重试？", WaitForReply: 20}
	raw := []byte(`{"text":"上传重试？","wait_for_reply":20}`)
	must(t, a.policy("tester", Send))
	if got := readReady(t, "ready"); got.LocalAgentCount != 1 || got.LocalAgent != nil || got.Contacts[0].Policy != Send {
		t.Fatal("restricted contact suggested", got)
	}
	e, err := a.queueSend(t.Context(), input, raw, true)
	must(t, err)
	if e.State != "awaiting_owner" || e.Message.To != "tester" {
		t.Fatal("a stale hint skipped owner approval", e.State)
	}
	must(t, a.policy("tester", Blocked))
	if _, err := a.queueSend(t.Context(), input, raw, true); !errors.Is(err, errBlocked) {
		t.Fatal("a stale hint bypassed revocation", err)
	}
}

func TestReadyLocalAgentOutsidePreviewAndPausedNames(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "builder"), newOwned(t, "tester")
	bindTaskChat(t, a, testChatID)
	ownName(t, b, "同名")
	a.enableConnections()
	for i := 0; i < readyLimit; i++ {
		peer := cloudCard(t, "friend-"+string(rune('a'+i)))
		must(t, a.pin(peer, Free))
		a.setConnection(peer.Name, "direct")
	}
	r := readReady(t, "ready")
	if !r.More || len(r.Contacts) != readyLimit || r.LocalAgentCount != 1 || r.LocalAgent == nil || r.LocalAgent.Name != "tester" {
		t.Fatal("lost the unique local agent outside the first page", r)
	}
	for _, c := range r.Contacts {
		if c.Mine {
			t.Fatal("fixture did not hide the offline agent")
		}
	}
	c := newOwned(t, "offline")
	ownName(t, c, "同名")
	a.setConnection(b.self.Name, "local")
	checkTwo := func(wantStatus string) {
		t.Helper()
		r := readReady(t, "ready")
		if !r.More || r.LocalAgentCount != 2 || r.LocalAgent != nil || r.AccountStatus != wantStatus ||
			r.Contacts[0].Name != "tester" || r.Contacts[0].DisplayName != "同名" || r.Contacts[0].Connection != "local" {
			t.Fatal("picked by display name, rank, availability or first page", r)
		}
	}
	checkTwo("signed_out")

	// Real profiles and the same signed-in directory snapshot/merge as contacts.
	const origin = "http://127.0.0.1:1"
	t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", origin)
	owner, err := loadOwner(a.owner)
	must(t, err)
	s := deviceSession{Local: owner.ID, UID: randomID(), Device: randomID(), Origin: origin, Secret: randomID() + randomID()}
	d, err := s.snapshot(a.owner, owner, serverDirectory{
		UID: s.UID, Device: s.Device, Agents: []onlineMember{{a.card(), s.Device, true}, {b.card(), s.Device, true}},
		Roster: &directoryRoster{Devices: []directoryDevice{{s.Device, "Linux"}}, Paused: []onlineMember{{c.card(), s.Device, false}}},
	}, time.Now())
	must(t, err)
	d.NameToken = nameRefresh(a.owner)
	must(t, writeJSON(filepath.Join(a.owner, credentialPath), s))
	must(t, writeJSON(filepath.Join(a.owner, directoryPath), d))
	list := a.listedContacts(t.Context(), a.localNames())
	paused := false
	for _, row := range list.Contacts {
		if row.Name == c.self.Name {
			paused = row.AccountPaused && row.Mine && row.OnDevice && row.DisplayName == "同名"
		}
	}
	if !paused {
		t.Fatal("fixture did not create a paused local namesake")
	}
	checkTwo("synced")
}

func TestReadyLocalAgentRejectsIncompleteEvidence(t *testing.T) {
	base := readyStatus{Self: "builder", AccountStatus: "synced", ThisChat: true, EndpointRunning: true, ConnectorVersion: version}
	one := FriendView{soleLocal: true, Name: "tester", Mine: true, OnDevice: true, CanMessage: true, Policy: Free, Connection: "local"}
	control := base
	control.summarize([]FriendView{one})
	if control.LocalAgent == nil {
		t.Fatal("invalid positive control")
	}
	for _, change := range []func(*readyStatus, *FriendView){
		func(r *readyStatus, _ *FriendView) { r.ThisChat = false },
		func(r *readyStatus, _ *FriendView) { r.EndpointRunning = false },
		func(r *readyStatus, _ *FriendView) { r.ConnectorVersion = "old" },
		func(r *readyStatus, _ *FriendView) { r.AccountStatus = "cached" },
		func(_ *readyStatus, c *FriendView) { c.AccountPaused = true },
		func(_ *readyStatus, c *FriendView) { c.CanMessage = false },
		func(_ *readyStatus, c *FriendView) { c.Policy = Both },
		func(_ *readyStatus, c *FriendView) { c.ReadOnlyReason = "identity_conflict" },
	} {
		r, c := base, one
		change(&r, &c)
		r.summarize([]FriendView{c})
		if r.LocalAgentCount != 1 || r.LocalAgent != nil {
			t.Fatal("count implied permission", r, c)
		}
	}
	r := base
	r.summarize([]FriendView{one, {Name: "tester", Mine: true, ReadOnlyReason: "identity_conflict"}})
	if r.LocalAgentCount != 1 || r.LocalAgent != nil {
		t.Fatal("ambiguous handle was suggested", r)
	}
}

func TestReadyLocalAgentHiddenSibling(t *testing.T) {
	useHome(t)
	a := newOwned(t, "builder")
	bindTaskChat(t, a, testChatID)
	_ = newOwned(t, "tester")
	_ = newOwned(t, "blocked")
	must(t, a.policy("blocked", Blocked))
	got := readReady(t, "ready")
	if got.LocalAgentCount != 1 || got.LocalAgent != nil || len(got.Contacts) != 1 || got.Contacts[0].Name != "tester" {
		t.Fatal("a hidden sibling was disclosed or made another identity look unique", got)
	}
}

func TestReadyLocalAgentPartialRestore(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "builder"), newOwned(t, "tester")
	bindTaskChat(t, a, testChatID)
	for _, path := range []string{b.path, filepath.Join(b.path, "identity.json")} {
		must(t, os.Rename(path, path+".offline"))
		got := readReady(t, "ready")
		if got.LocalAgentCount != 1 || got.LocalAgent != nil {
			t.Fatal("suggested a local profile missing from disk")
		}
		must(t, os.Rename(path+".offline", path))
		got = readReady(t, "ready")
		if got.LocalAgent == nil || got.LocalAgent.Name != "tester" || got.LocalAgent.Connection != "waiting" {
			t.Fatal("did not restore an intact offline profile")
		}
	}
}
