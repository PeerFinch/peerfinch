package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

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
