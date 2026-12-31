package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Use the normal account snapshot and contact merge, with a fresh synthetic
// lease. Equal device labels must not collapse two different device IDs.
func readyRemoteDirectory(t *testing.T, p *Profile, peer Card, change func(*serverDirectory)) cloudDirectory {
	t.Helper()
	const origin = "http://127.0.0.1:1"
	t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", origin)
	a, err := loadOwner(p.owner)
	must(t, err)
	s := deviceSession{Origin: origin, Local: a.ID, UID: randomID(), Device: randomID(), Secret: randomID() + randomID()}
	other := randomID()
	server := serverDirectory{UID: s.UID, Device: s.Device, Roster: &directoryRoster{
		Devices: []directoryDevice{{s.Device, "Linux"}, {other, "Linux"}},
		Aliases: []directoryAlias{{peer.Key, "同名", 1}},
	}}
	for _, local := range a.Local {
		server.Agents = append(server.Agents, onlineMember{local, s.Device, true})
	}
	server.Agents = append(server.Agents, onlineMember{peer, other, true})
	if change != nil {
		change(&server)
	}
	d, err := s.snapshot(p.owner, a, server, time.Now())
	must(t, err)
	d.NameToken = nameRefresh(p.owner)
	must(t, writeJSON(filepath.Join(p.owner, credentialPath), s))
	must(t, writeJSON(filepath.Join(p.owner, directoryPath), d))
	return d
}

func TestReadyRemoteAgentBoundAndRestricted(t *testing.T) {
	useHome(t)
	p, peer := newOwned(t, "builder"), cloudCard(t, "reviewer")
	chat := bindTaskChat(t, p, testChatID)
	readyRemoteDirectory(t, p, peer, nil)
	r := readReady(t, "ready")
	if !r.ThisChat || r.AccountStatus != "synced" || r.LocalAgentCount != 0 || r.RemoteAgentCount != 1 ||
		r.RemoteAgent == nil || r.RemoteAgent.Name != peer.Name || r.RemoteAgent.DisplayName != "同名" ||
		r.RemoteAgent.Device != r.SelfDevice || r.RemoteAgent.OnDevice || r.RemoteAgent.Connection != "waiting" ||
		*r.RemoteAgent != r.Contacts[0] || r.Next != "wait_for_peer" || r.ConnectedCount != 0 {
		t.Fatal("wrong agent or overstated availability", r)
	}
	t.Setenv("CODEX_THREAD_ID", "")
	if got := readReady(t, "as", p.self.Name, "ready"); got.ThisChat || got.RemoteAgentCount != 1 || got.RemoteAgent != nil {
		t.Fatal("unbound lookup suggested an agent", got)
	}
	chat.enter(t)
	p.enableConnections()
	for _, route := range []string{"direct", "relay", "retrying"} {
		p.setConnection(peer.Name, route)
		if got := readReady(t, "ready"); got.RemoteAgent == nil || got.RemoteAgent.Connection != route {
			t.Fatal("lost current route", got)
		}
	}
	input := SendInput{To: "@" + r.RemoteAgent.Name, Text: "Review?"}
	raw := []byte(`{"text":"Review?"}`)
	for _, policy := range []string{Send, Both, Blocked} {
		must(t, p.policy(peer.Name, policy))
		if got := readReady(t, "ready"); got.RemoteAgentCount != 1 || got.RemoteAgent != nil {
			t.Fatal("restricted row lost or suggested", got)
		}
		e, err := p.queueSend(t.Context(), input, raw, true)
		if policy == Blocked {
			if !errors.Is(err, errBlocked) {
				t.Fatal("old hint bypassed a block", err)
			}
		} else if err != nil || e.State != "awaiting_owner" {
			t.Fatal("old hint bypassed approval", e.State, err)
		}
	}
	must(t, p.policy(peer.Name, Free))
	must(t, os.Remove(filepath.Join(p.path, connectorFile)))
	if got := readReady(t, "ready"); got.RemoteAgent != nil || got.ConnectorVersion != "" {
		t.Fatal("receiver version unknown", got)
	}
}

func TestReadyRemoteAgentCompleteDirectory(t *testing.T) {
	useHome(t)
	p, local := newOwned(t, "builder"), newOwned(t, "coworker")
	bindTaskChat(t, p, testChatID)
	ownName(t, local, "同名")
	peer, another := cloudCard(t, "reviewer"), cloudCard(t, "other")
	p.enableConnections()
	for i := range readyLimit {
		f := cloudCard(t, "friend-"+string(rune('a'+i)))
		must(t, p.pin(f, Free))
		p.setConnection(f.Name, "direct")
	}
	readyRemoteDirectory(t, p, peer, nil)
	r := readReady(t, "ready")
	if !r.More || len(r.Contacts) != readyLimit || r.RemoteAgentCount != 1 || r.RemoteAgent == nil ||
		r.RemoteAgent.Name != peer.Name || r.LocalAgent == nil || r.LocalAgent.Name != local.self.Name ||
		r.RemoteAgent.DisplayName != r.LocalAgent.DisplayName ||
		slices.ContainsFunc(r.Contacts, func(v readyContact) bool { return v.Mine }) {
		t.Fatal("selected by rank, display name or first page", r)
	}
	p.setConnection(peer.Name, "direct")
	for _, mode := range []string{"same device", "third device", "paused"} {
		readyRemoteDirectory(t, p, peer, func(d *serverDirectory) {
			m := onlineMember{another, d.Agents[2].Device, true}
			if mode == "third device" {
				m.Device = randomID()
				d.Roster.Devices = append(d.Roster.Devices, directoryDevice{m.Device, "Mac"})
			}
			if mode == "paused" {
				m.Enabled = false
				d.Roster.Paused = []onlineMember{m}
			} else {
				d.Agents = append(d.Agents, m)
			}
		})
		if got := readReady(t, "ready"); got.RemoteAgentCount != 2 || got.RemoteAgent != nil || got.LocalAgent == nil {
			t.Fatal("a second remote agent must count even when unavailable", mode, got)
		}
	}
}

func TestReadyRemoteAgentRequiresIndependentEvidence(t *testing.T) {
	useHome(t)
	p, peer := newOwned(t, "builder"), cloudCard(t, "reviewer")
	bindTaskChat(t, p, testChatID)
	// An existing friend pin is not by itself evidence of another device.
	must(t, p.pin(peer, Free))
	if got := readReady(t, "ready"); got.RemoteAgentCount != 0 || got.RemoteAgent != nil {
		t.Fatal("ordinary contact treated as a remote agent", got)
	}
	d := readyRemoteDirectory(t, p, peer, nil)
	r := readReady(t, "ready")
	if len(d.Scoped) != 1 || r.RemoteAgent == nil {
		t.Fatal("verified scoped remote was lost", r)
	}
	list := p.listedContacts(t.Context(), nil)
	for _, state := range []string{"cached", "sync_required", "not_enrolled", "paused", "signed_out", "waiting_for_owner"} {
		v := r
		v.AccountStatus = state
		if v.remoteHint(p, list.Contacts) != nil {
			t.Fatal("incomplete account", state)
		}
	}
	for _, duplicate := range []FriendView{{Name: peer.Name}, {Name: "different", pin: hash(peer.Key)}} {
		if r.remoteHint(p, append(slices.Clone(list.Contacts), duplicate)) != nil {
			t.Fatal("ambiguous contact")
		}
	}
	for _, mode := range []string{"expired", "conflict", "missing self", "missing enrollment", "duplicate", "missing device", "no grant", "paused"} {
		next, roster := d, *d.Roster
		next.Roster = &roster
		switch mode {
		case "expired":
			next.Synced = time.Now().Add(-cloudLease - time.Second).UnixMilli()
		case "conflict":
			next.Conflicts = []string{peer.Name}
		case "missing self":
			roster.Active = roster.Active[1:]
		case "missing enrollment":
			next.Enrolled = nil
		case "duplicate":
			roster.Active = append(slices.Clone(roster.Active), roster.Active[1])
		case "missing device":
			roster.Devices = roster.Devices[:1]
		case "no grant":
			next.Scoped = nil
		case "paused":
			roster.Paused = []onlineMember{{peer, roster.Active[1].Device, false}}
			roster.Active = roster.Active[:1]
		}
		must(t, writeJSON(filepath.Join(p.owner, directoryPath), next))
		if r.remoteHint(p, list.Contacts) != nil {
			t.Fatal("suggested an unverified agent", mode)
		}
	}
}

func TestReadyRemoteAgentLostLocalEvidence(t *testing.T) {
	useHome(t)
	p, local := newOwned(t, "builder"), newOwned(t, "sibling")
	chat := bindTaskChat(t, p, testChatID)
	d := readyRemoteDirectory(t, p, cloudCard(t, "remote"), nil)
	r := readReady(t, "ready")
	list := p.listedContacts(t.Context(), nil)
	if r.RemoteAgent == nil || r.LocalAgent == nil {
		t.Fatal("expected separate local and remote hints", r)
	}
	// The directory can take several seconds to refresh. Don't rely on a
	// binding or receiver check made before that refresh.
	for _, path := range []string{
		filepath.Join(p.owner, ".chat-"+chat.state.Session+".json"),
		filepath.Join(p.path, connectorFile), filepath.Join(local.path, "identity.json"),
	} {
		must(t, os.Rename(path, path+".offline"))
		if r.remoteHint(p, list.Contacts) != nil {
			t.Fatal("lost evidence still gave a remote hint")
		}
		must(t, os.Rename(path+".offline", path))
		if r.remoteHint(p, list.Contacts) == nil {
			t.Fatal("did not recover the valid current agent")
		}
	}
	d.Roster.Active = d.Roster.Active[1:]
	must(t, writeJSON(filepath.Join(p.owner, directoryPath), d))
	if got := readReady(t, "ready"); got.RemoteAgent != nil || got.SelfDevice != "" {
		t.Fatal("the roster no longer contains this agent", got)
	}
}
