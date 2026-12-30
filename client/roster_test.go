package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestAgentsLocalEmpty(t *testing.T) {
	useHome(t)
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), []string{"agents", "--local"}, nil, &out))
	path, err := defaultPath()
	must(t, err)
	if _, e := os.Lstat(filepath.Dir(path)); !os.IsNotExist(e) || out.String() != "{\"agents\":[]}\n" {
		t.Fatal("local lookup initialized an account or failed to return an empty list")
	}
	for _, args := range [][]string{{"agents", "--local", "--here"}, {"agents", "--local", "--local"}, {"agents", "--other"}} {
		out.Reset()
		if selectAgent(t.Context(), args, nil, &out) == nil || out.Len() != 0 {
			t.Fatal("unexpected local lookup arguments accepted")
		}
	}
	p := newOwned(t, "review")
	must(t, selectAgent(t.Context(), []string{"agents"}, nil, &out))
	if !bytes.Contains(out.Bytes(), []byte(hash(p.card().Key)[:24])) {
		t.Fatal("plain agents lost the original fingerprint")
	}
}

func TestAgentsLocalReadOnly(t *testing.T) {
	p, calls := rosterServer(t, nil)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	must(t, p.rememberHere(t.Context(), io.Discard))
	q, gone := newOwned(t, "review"), newOwned(t, "removed")
	namePeer(t, p, "review", "Private", "Note")
	must(t, p.pin(cloudCard(t, "friend"), Both))
	a, err := loadOwner(p.owner)
	must(t, err)
	a.Local, a.Removed = a.Local[:2], []Card{gone.card()} // The old profile remains on disk.
	a.Remote = []Card{cloudCard(t, "linked")}
	must(t, a.save(p.owner))
	home := &Profile{path: os.Getenv("HOME")}
	check := func(want string) {
		t.Helper()
		before := taskHistoryDisk(t, home)
		var out bytes.Buffer
		must(t, selectAgent(t.Context(), []string{"agents", "--local"}, nil, &out))
		if calls.Load() != 0 || out.String() != want+"\n" || !maps.Equal(before, taskHistoryDisk(t, home)) {
			t.Fatal("local lookup synced, changed the profile tree or returned unexpected identity fields")
		}
	}
	check(`{"agents":[{"name":"deck"},{"name":"review"}]}`)
	s, err := readSession(p.owner)
	must(t, err)
	cache := cloudDirectory{Local: a.ID, UID: s.UID, Device: s.Device, Synced: time.Now().UnixMilli(),
		Remote: []Card{cloudCard(t, "cloud")}, Roster: &directoryRoster{
			Aliases: []directoryAlias{{p.card().Key, "Old", 1}},
			Paused:  []onlineMember{{cloudCard(t, "paused"), s.Device, false}}}}
	must(t, writeJSON(filepath.Join(p.owner, directoryPath), cache))
	alias := func(agent *Profile, pin, label string) {
		t.Helper()
		must(t, writeJSON(filepath.Join(agent.path, selfAliasFile), sharedName{agent.self.Name, pin, label}))
	}
	alias(p, hash(p.card().Key), "审查")
	alias(q, hash(q.card().Key), "审查")
	check(`{"agents":[{"name":"deck","self_alias":"审查"},{"name":"review","self_alias":"审查"}]}`)
	alias(p, hash(p.card().Key), "编辑")
	alias(q, hash(p.card().Key), "Stale")
	check(`{"agents":[{"name":"deck","self_alias":"编辑"},{"name":"review"}]}`)
	alias(q, hash(q.card().Key), "Previous")
	must(t, writeJSON(filepath.Join(q.path, "identity.json"), identity{q.self.Name, p.self.Key}))
	check(`{"agents":[{"name":"deck","self_alias":"编辑"}]}`)
	must(t, os.Remove(filepath.Join(q.path, "identity.json")))
	check(`{"agents":[{"name":"deck","self_alias":"编辑"}]}`)
	a.Remote = append(a.Remote, p.card())
	must(t, writeJSON(filepath.Join(p.owner, "account.json"), a))
	var out bytes.Buffer
	if selectAgent(t.Context(), []string{"agents", "--local"}, nil, &out) != errMembership || out.Len() != 0 {
		t.Fatal("conflicting registry disclosed candidates")
	}
}

func TestRosterPreviouslyPinnedSibling(t *testing.T) {
	useHome(t)
	work := newOwned(t, "deck")
	second := newOwned(t, "research")
	ownName(t, work, "Slide writing")
	ownName(t, second, "Research")
	// A previously independent conversation added Windows as a friend before
	// both machines joined the same account.
	desktop := cloudCard(t, "desktop")
	must(t, second.pin(desktop, Both))
	a, err := loadOwner(work.owner)
	must(t, err)
	s := deviceSession{UID: randomID(), Device: randomID(), Local: a.ID}
	remoteID := randomID()
	guest := cloudCard(t, "outside")
	enabled := []onlineMember{{work.card(), s.Device, true}, {second.card(), s.Device, true}, {desktop, remoteID, true}}
	server := serverDirectory{UID: s.UID, Device: s.Device, Agents: enabled, Friends: []Card{guest}}
	capture := func() cloudDirectory {
		server.Roster = &directoryRoster{Devices: []directoryDevice{{s.Device, "Linux"}, {remoteID, "Windows"}},
			Aliases: []directoryAlias{{desktop.Key, "Code review", 1}, {guest.Key, "Design", 1}}}
		d, e := s.snapshot(work.owner, a, server, time.Now())
		must(t, e)
		must(t, writeJSON(filepath.Join(work.owner, directoryPath), d))
		return d
	}
	d := capture()
	if len(d.Conflicts) > 0 || len(d.Scoped) != 1 || len(d.Remote) != 0 {
		t.Fatal("an exact pre-existing pin hid a sibling")
	}
	if pin, e := second.get(desktop.Name); e != nil || pin.Policy != Both || !pin.Key.Equal(desktop.Key) {
		t.Fatal("pin was upgraded")
	}
	if mine, _ := second.relation(desktop); mine {
		t.Fatal("manual pin was promoted")
	}
	if remote, e := work.get(desktop.Name); e != nil || remote.Policy != Free || !remote.Key.Equal(desktop.Key) {
		t.Fatal("missing verified device")
	}
	find := func(p *Profile, name string) FriendView {
		t.Helper()
		book := p.mergeRoster(p.addressBook(), nil, &d)
		var v FriendView
		for _, x := range book.Contacts {
			if x.Name == name {
				if v.Name != "" {
					t.Fatal("duplicate row")
				}
				v = x
			}
		}
		if v.Name == "" {
			t.Fatal("missing row", name)
		}
		return v
	}
	for _, p := range []*Profile{work, second} {
		w := find(p, "desktop")
		if !w.Mine || w.OnDevice || w.Device != "Windows" || w.DisplayName != "Code review" || !w.CanMessage {
			t.Fatal("incorrect device", w)
		}
		f := find(p, "outside")
		if f.Mine || !f.Account || f.CanMessage || f.DisplayName != "Design" || f.ReadOnlyReason != "not_granted" {
			t.Fatal("incorrect account-only friend", f)
		}
		if _, e := p.get(guest.Name); e == nil {
			t.Fatal("read-only row granted access")
		}
	}
	if v := find(work, second.self.Name); !v.Mine || !v.OnDevice || v.DisplayName != "Research" || v.Device != "Linux" {
		t.Fatal(v)
	}
	if v := find(second, work.self.Name); v.DisplayName != "Slide writing" {
		t.Fatal(v)
	}
	if _, e := work.queue(guest.Name, "never send", nil); e == nil {
		t.Fatal("ungranted send")
	}
	must(t, second.policy(desktop.Name, Blocked))
	d = capture()
	if len(d.Scoped) != 0 || len(d.Conflicts) != 1 || find(second, desktop.Name).CanMessage {
		t.Fatal("previous block bypassed")
	}
	if _, e := work.get(desktop.Name); e == nil {
		t.Fatal("blocked address was promoted")
	}
	// A different key must never be merged, even when a display name matches.
	changed := cloudCard(t, "desktop")
	server.Agents[2].Card = changed
	server.Roster = nil
	invalid, e := s.snapshot(work.owner, a, server, time.Now())
	must(t, e)
	if len(invalid.remotes()) != 0 || len(invalid.Conflicts) != 1 {
		t.Fatal("different key was promoted")
	}
}

func TestRosterConsentAndBoundProofs(t *testing.T) {
	useHome(t)
	p := newOwned(t, "build")
	from := p.card()
	old := sharedName{from.Name, hash(from.Key), "Build checks"}
	must(t, writeJSON(filepath.Join(p.path, selfAliasFile), old))
	s := deviceSession{UID: randomID(), Device: randomID()}
	if x := p.enrollCard(s); x.Alias != nil || x.Revision != 0 {
		t.Fatal("legacy name was uploaded")
	}
	var output bytes.Buffer
	must(t, p.aliasCommand(t.Context(), []string{"sync"}, &output))
	var result AliasResult
	must(t, json.Unmarshal(output.Bytes(), &result))
	if !result.DirectoryName || result.SelfAlias != old.Alias {
		t.Fatal("could not migrate approved name")
	}
	x := p.enrollCard(s)
	if x.Alias == nil || *x.Alias != old.Alias || x.Revision == 0 {
		t.Fatal("missing chosen name")
	}
	to := cloudCard(t, "review")
	f, e := p.signedName(to, *x.Alias, x.Revision)
	must(t, e)
	if _, e = readSignedName(f.Data, from, to); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []Card{cloudCard(t, to.Name), {Name: "other", Key: to.Key}} {
		if _, e = readSignedName(f.Data, from, bad); e == nil {
			t.Fatal("transferred to another recipient")
		}
	}
	if _, e = readSignedName(bytes.ReplaceAll(f.Data, []byte("checks"), []byte("change")), from, to); e == nil {
		t.Fatal("accepted a forged name")
	}
	if _, e = readSignedName(append(f.Data, []byte("{}")...), from, to); e == nil {
		t.Fatal("accepted trailing data")
	}
	old.Alias = "Older local name"
	must(t, writeJSON(filepath.Join(p.path, selfAliasFile), old))
	if p.enrollCard(s).Alias != nil {
		t.Fatal("opt-in was not bound to exact name")
	}
	ownName(t, p, "")
	cleared := p.enrollCard(s)
	if cleared.Alias == nil || *cleared.Alias != "" || cleared.Revision <= x.Revision {
		t.Fatal("missing name removal")
	}
	if _, e = os.Stat(filepath.Join(p.path, selfAliasFile)); !os.IsNotExist(e) {
		t.Fatal("legacy name file not cleared")
	}
}

func TestRosterSameFriendSavedLocallyAndOnline(t *testing.T) {
	useHome(t)
	p := newOwned(t, "writer")
	friend, err := initProfile(filepath.Join(t.TempDir(), "friend"), "external")
	must(t, err)
	c := friend.card()
	must(t, p.pin(c, Both))
	a, err := loadOwner(p.owner)
	must(t, err)
	s := deviceSession{UID: randomID(), Device: randomID(), Local: a.ID}
	server := serverDirectory{UID: s.UID, Device: s.Device, Agents: []onlineMember{{p.card(), s.Device, true}},
		Friends: []Card{c}, Grants: []cloudGrant{{p.card().Key, c.Key, Free}}, Roster: &directoryRoster{Devices: []directoryDevice{{s.Device, "Writer"}}}}
	refresh := func() cloudDirectory {
		d, e := s.snapshot(p.owner, a, server, time.Now())
		must(t, e)
		must(t, writeJSON(filepath.Join(p.owner, directoryPath), d))
		return d
	}
	d := refresh()
	if len(d.Grants) != 0 || len(d.NamePins[p.self.Name]) != 1 || len(d.Conflicts) != 0 {
		t.Fatal("manual grant was replaced or misclassified")
	}
	f, e := friend.signedName(p.card(), "Review", 4)
	must(t, e)
	proof, e := readSignedName(f.Data, c, p.card())
	must(t, e)
	p.rememberProof(c, proof)
	if profiles := s.friendNames(p.owner, a); len(profiles) != 1 || profiles[0].Alias != "Review" {
		t.Fatal("missed name for authorized saved contact")
	}
	if pin, e := p.get(c.Name); e != nil || pin.Policy != Both {
		t.Fatal("manual policy changed")
	}
	server.Grants = nil
	refresh()
	if len(s.friendNames(p.owner, a)) != 0 {
		t.Fatal("reported a name without a grant")
	}
	if pin, e := p.get(c.Name); e != nil || pin.Policy != Both {
		t.Fatal("lost independently pinned contact")
	}
}

// Use a real local account endpoint, with an already approved device. Only
// the name/roster exchange is permitted during a contacts request.
func rosterServer(t *testing.T, before func(http.ResponseWriter, *http.Request, int32) bool) (*Profile, *atomic.Int32) {
	t.Helper()
	useHome(t)
	p := newOwned(t, "deck")
	a, err := loadOwner(p.owner)
	must(t, err)
	other := cloudCard(t, "desk")
	s := deviceSession{UID: randomID(), Device: randomID(), Local: a.ID, Secret: randomID() + randomID()}
	remote := randomID()
	reply := serverDirectory{UID: s.UID, Device: s.Device, Agents: []onlineMember{{p.card(), s.Device, true}, {other, remote, true}},
		Roster: &directoryRoster{Devices: []directoryDevice{{s.Device, "Linux"}, {remote, "Windows"}},
			Aliases: []directoryAlias{{other.Key, "Research", 1}}}}
	var count atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := count.Add(1)
		if r.Method != "POST" || r.URL.Path != "/api/account/device/sync" {
			t.Error("a list request triggered another action")
			w.WriteHeader(400)
			return
		}
		if before != nil && !before(w, r, n) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(reply); err != nil && r.Context().Err() == nil {
			t.Error(err)
		}
	}))
	t.Cleanup(h.Close)
	t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", h.URL)
	s.Origin = h.URL
	must(t, writeJSON(filepath.Join(p.owner, credentialPath), s))
	return p, &count
}

func TestRosterColdReadWaitsForRemote(t *testing.T) {
	if testing.Short() {
		t.Skip("cold-start timing check")
	}
	p, calls := rosterServer(t, func(_ http.ResponseWriter, r *http.Request, _ int32) bool {
		select {
		case <-time.After(4300 * time.Millisecond):
			return true
		case <-r.Context().Done():
			return false
		}
	})
	list := p.listedContacts(t.Context(), nil)
	if calls.Load() != 1 || list.AccountStatus != "synced" || list.AccountNotice != "" ||
		list.AccountCounts == nil || list.AccountCounts.Agents != 2 || len(list.Contacts) != 1 ||
		list.Contacts[0].Device != "Windows" || list.Contacts[0].DisplayName != "Research" {
		t.Fatal("cold read did not wait for the complete account")
	}
}

func TestRosterOneTransientRetry(t *testing.T) {
	var first []byte
	p, calls := rosterServer(t, func(w http.ResponseWriter, r *http.Request, n int32) bool {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if n == 1 {
			first = b
			w.WriteHeader(503)
			return false
		}
		if n != 2 || !bytes.Equal(b, first) {
			t.Error("retried a different enrollment")
		}
		return true
	})
	list := p.listedContacts(t.Context(), nil)
	if list.AccountStatus != "synced" || list.AccountNotice != "" || len(list.Contacts) != 1 || calls.Load() != 2 {
		t.Fatal("single retry did not recover")
	}
	for range 3 {
		_ = p.listedContacts(t.Context(), nil)
	}
	if calls.Load() != 2 {
		t.Fatal("duplicate refresh on a fresh snapshot")
	}
}

func TestRosterIncompleteReadIsNotAnEmptyAccount(t *testing.T) {
	for _, test := range []struct {
		name     string
		status   int
		after    string
		attempts int32
	}{
		{"rate limited", 429, "", 1}, {"server backoff", 503, "30", 1}, {"account rejected", 403, "", 1}, {"outage", 502, "", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			p, calls := rosterServer(t, func(w http.ResponseWriter, _ *http.Request, _ int32) bool {
				if test.after != "" {
					w.Header().Set("Retry-After", test.after)
				}
				w.WriteHeader(test.status)
				return false
			})
			list := p.listedContacts(t.Context(), nil)
			if calls.Load() != test.attempts || list.AccountNotice == "" || list.AccountStatus != "sync_required" || list.AccountCounts != nil {
				t.Fatal("partial directory looked complete or disregarded backoff")
			}
		})
	}
}

func TestRosterRespectsChangedLoginAndCancellation(t *testing.T) {
	p, calls := rosterServer(t, nil)
	prev, err := readSession(p.owner)
	must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	list := p.listedContacts(ctx, nil)
	if list.AccountStatus != "sync_required" || calls.Load() != 0 {
		t.Fatal("cancelled refresh contacted the service")
	}
	next := prev
	next.UID, next.Device, next.Code = "", "", randomID()
	next.Expires = time.Now().Add(time.Minute).UnixMilli()
	must(t, writeJSON(filepath.Join(p.owner, credentialPath), next))
	if ok, e := refreshDirectory(t.Context(), p.owner, true, &prev); ok || e == nil || calls.Load() != 0 {
		t.Fatal("a delayed refresh polled a different login")
	}
	s, err := readSession(p.owner)
	must(t, err)
	if s != next {
		t.Fatal("changed login was removed")
	}
}

func TestRosterShowsCacheAgeWithoutExtendingAccess(t *testing.T) {
	p, calls := rosterServer(t, func(w http.ResponseWriter, r *http.Request, n int32) bool {
		if n == 1 {
			return true
		}
		w.WriteHeader(http.StatusTooManyRequests)
		return false
	})
	initial := p.listedContacts(t.Context(), nil)
	if initial.AccountStatus != "synced" || len(initial.Contacts) != 1 {
		t.Fatal("missing initial account")
	}
	file := filepath.Join(p.owner, directoryPath)
	var d cloudDirectory
	must(t, readJSON(file, &d))
	d.Synced = time.Now().Add(-3 * time.Second).UnixMilli()
	must(t, writeJSON(file, d))
	cached := p.listedContacts(t.Context(), nil)
	if cached.AccountStatus != "cached" || cached.AccountNotice == "" || len(cached.Contacts) != 1 || cached.Contacts[0].DisplayName != "Research" {
		t.Fatal("verified list unavailable during a transient outage")
	}
	var after cloudDirectory
	must(t, readJSON(file, &after))
	if after.Synced != d.Synced {
		t.Fatal("refresh failure extended a lease")
	}
	d.Synced = time.Now().Add(-cloudLease - time.Second).UnixMilli()
	must(t, writeJSON(file, d))
	expired := p.listedContacts(t.Context(), nil)
	if calls.Load() != 3 || expired.AccountNotice == "" || expired.AccountStatus != "sync_required" || expired.AccountCounts != nil || len(expired.Contacts) != 0 {
		t.Fatal("expired account rights survived a failed refresh")
	}
}

func TestRosterReusesConcurrentRefresh(t *testing.T) {
	p, calls := rosterServer(t, nil)
	session, err := readSession(p.owner)
	must(t, err)
	if ok, err := syncDirectory(t.Context(), p.owner, true); err != nil || !ok {
		t.Fatal("refresh failed")
	}
	if ok, err := refreshDirectory(t.Context(), p.owner, true, &session); err != nil || !ok || calls.Load() != 1 {
		t.Fatal("a second foreground read ignored the receiver's successful refresh")
	}
}
