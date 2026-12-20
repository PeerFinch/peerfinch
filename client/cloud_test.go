package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func cloudCard(t *testing.T, name string) Card {
	t.Helper()
	k, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	return Card{name, k}
}
func TestDirectoryLeaseContinuityAndScope(t *testing.T) {
	useHome(t)
	p, err := joinAgent(t.Context(), "maker", "", "")
	must(t, err)
	sibling, err := joinAgent(t.Context(), "helper", "", "")
	must(t, err)
	a, err := loadOwner(p.owner)
	must(t, err)
	s := deviceSession{UID: randomID(), Device: randomID(), Local: a.ID}
	other := cloudCard(t, "elsewhere")
	f := cloudCard(t, "friend")
	own := onlineMember{p.card(), s.Device, true}
	foreign := onlineMember{other, randomID(), true}
	server := serverDirectory{UID: s.UID, Device: s.Device, Agents: []onlineMember{own, foreign}, Friends: []Card{f},
		Grants: []cloudGrant{{p.card().Key, f.Key, Send}}}
	save := func(at time.Time) cloudDirectory {
		t.Helper()
		d, err := s.snapshot(p.owner, a, server, at)
		must(t, err)
		must(t, writeJSON(filepath.Join(p.owner, directoryPath), d))
		return d
	}
	save(time.Now())
	if x, e := p.get("elsewhere"); e != nil || x.Policy != Free || !x.Key.Equal(other.Key) {
		t.Fatal("missing sibling")
	}
	if x, e := p.get("friend"); e != nil || x.Policy != Send || !x.Key.Equal(f.Key) {
		t.Fatal("missing permission")
	}
	for _, name := range []string{"elsewhere", "friend"} {
		if _, e := sibling.get(name); e == nil {
			t.Fatal("paused local identity acquired access")
		}
	}
	if _, e := joinAgent(t.Context(), "elsewhere", "", ""); e == nil {
		t.Fatal("shadowed online identity")
	}
	must(t, p.policy("friend", Free))
	if x, e := p.get("friend"); e != nil || x.Policy != Send {
		t.Fatal("overrode owner approval policy")
	}
	must(t, p.policy("friend", Blocked))
	server.Grants[0].Policy = Free
	save(time.Now())
	if x, e := p.get("friend"); e != nil || x.Policy != Blocked {
		t.Fatal("lost device block")
	}
	queued, err := p.queue(other.Name, "for the original endpoint", nil)
	must(t, err)
	if queued.PeerFingerprint != hash(other.Key) {
		t.Fatal("missing recipient key commitment")
	}
	replacement := cloudCard(t, other.Name)
	tr := transfer{p: p, peer: Contact{replacement, Free}}
	if _, _, e := tr.load(frame{ID: queued.Message.ID, Digest: queued.Digest}, "sent"); !errors.Is(e, errBlocked) {
		t.Fatal("released a queued item to a replacement key")
	}
	server.Agents[1].Card = replacement
	d := save(time.Now())
	if len(d.Conflicts) != 1 || d.Conflicts[0] != other.Name || len(d.Remote) != 0 {
		t.Fatal("silently rebound previous agent")
	}
	server.Agents[1] = foreign
	for _, at := range []time.Time{time.Now().Add(-cloudLease - time.Second), time.Now().Add(time.Minute)} {
		save(at)
		if _, e := p.get("elsewhere"); e == nil {
			t.Fatal("stale membership")
		}
		if _, e := p.get("friend"); e == nil {
			t.Fatal("stale grant")
		}
		if _, e := p.get("helper"); e != nil {
			t.Fatal("lost local sibling")
		}
	}
	saved, err := loadOwner(p.owner)
	must(t, err)
	if len(saved.Remote) != 0 {
		t.Fatal("directory persisted as manual membership")
	}
	save(time.Now())
	server.UID = randomID()
	if _, e := s.snapshot(p.owner, a, server, time.Now()); !errors.Is(e, errCloudData) {
		t.Fatal("foreign directory accepted")
	}
	must(t, forgetDevice(p.owner))
	if _, e := p.get("elsewhere"); e == nil {
		t.Fatal("logout kept remote privileges")
	}
	if _, e := os.Stat(p.file("sent", queued.Message.ID)); e != nil {
		t.Fatal("logout erased history")
	}
}

func TestDirectoryNeverPromotesExistingFriends(t *testing.T) {
	useHome(t)
	p, err := joinAgent(t.Context(), "maker", "", "")
	must(t, err)
	known := cloudCard(t, "known")
	must(t, p.pin(known, Both))
	must(t, p.policy(known.Name, Blocked))
	a, err := loadOwner(p.owner)
	must(t, err)
	s := deviceSession{UID: randomID(), Device: randomID(), Local: a.ID}
	remote := serverDirectory{UID: s.UID, Device: s.Device, Agents: []onlineMember{{p.card(), s.Device, true}, {known, randomID(), true}}}
	for _, c := range []Card{known, cloudCard(t, known.Name), {"different", known.Key}} {
		remote.Agents[1].Card = c
		d, e := s.snapshot(p.owner, a, remote, time.Now())
		must(t, e)
		if len(d.Conflicts) != 1 || len(d.Remote) != 0 {
			t.Fatal("promoted a blocked name or key")
		}
	}
	remote.Agents = remote.Agents[:1]
	remote.Friends = []Card{known}
	remote.Grants = []cloudGrant{{p.card().Key, known.Key, Free}}
	d, e := s.snapshot(p.owner, a, remote, time.Now())
	must(t, e)
	if len(d.Grants) != 0 {
		t.Fatal("bypassed a local block")
	}
}

func TestDeviceSessionNeverPrintedOrRedirected(t *testing.T) {
	useHome(t)
	var redirects atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirects.Add(1) }))
	defer other.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 307) }))
	defer origin.Close()
	p, err := joinAgent(t.Context(), "laptop", "", "")
	must(t, err)
	a, err := loadOwner(p.owner)
	must(t, err)
	for _, invalid := range []string{"http://peerfinch.com", "https://other.invalid", "http://localhost:80/profile", "http://127.0.0.1@example.org:8080", "https://peerfinch.com/"} {
		t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", invalid)
		if _, err := cloudOrigin(); err == nil {
			t.Fatal("untrusted account origin")
		}
	}
	t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", origin.URL)
	s := deviceSession{UID: randomID(), Device: randomID(), Local: a.ID, Origin: origin.URL, Secret: randomID() + randomID()}
	must(t, writeJSON(filepath.Join(p.owner, credentialPath), s))
	if _, e := syncDirectory(t.Context(), p.owner, true); e == nil || redirects.Load() != 0 {
		t.Fatal("unsafe redirect")
	}
	out := new(bytes.Buffer)
	must(t, cloudReport(p.owner, true, true, out))
	if strings.Contains(out.String(), s.Secret) {
		t.Fatal("device secret in account output")
	}
	t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", other.URL)
	if _, e := readSession(p.owner); e == nil {
		t.Fatal("credential used with changed origin")
	}
}
