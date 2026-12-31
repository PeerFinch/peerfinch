package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two disposable profiles, actual bindings and held local locks. No host,
// receiver, network operation or real conversation is involved.
func readyQuestionChats(t *testing.T) (*Profile, *taskTestChat) {
	t.Helper()
	a, b := localReviewers(t)
	c := bindTaskChat(t, b, entryB)
	c.state.Started, c.state.Result = time.Now().UnixMilli(), "ready"
	c.save(t)
	entryHost(t, entryA)
	must(t, a.rememberHere(t.Context(), io.Discard))
	lock, err := a.endpointLock()
	must(t, err)
	t.Cleanup(func() { lock.Close() })
	t.Cleanup(a.markVersion())
	return a, c
}

func readyQuestionCLI(t *testing.T, state string, args ...string) questionReadiness {
	t.Helper()
	if len(args) == 0 {
		args = []string{"ready", "--for", "@editor"}
	}
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), args, nil, &out))
	for _, secret := range []string{entryA, entryB, "session", "codex", "claude", "secret", "unrelated", "queue_unconfirmed"} {
		if strings.Contains(out.String(), secret) {
			t.Fatalf("leaked %q in readiness output", secret)
		}
	}
	d := json.NewDecoder(&out)
	d.DisallowUnknownFields()
	var r questionReadiness
	must(t, d.Decode(&r))
	if d.Decode(&r) != io.EOF || r.Self != "builder" || r.Peer != "editor" || r.To != "@editor" ||
		r.State != state || r.Reason == "" || r.Notice == "" || r.Next == "" {
		t.Fatalf("wanted %s, got %+v", state, r)
	}
	if state != "ready" && (r.SelfPin != "" || r.PeerPin != "" || r.Pair != "") {
		t.Fatalf("pair exposed outside a ready check: %+v", r)
	}
	return r
}

func TestReadyQuestionBoundReadOnly(t *testing.T) {
	a, b := readyQuestionChats(t)
	ownName(t, b.Profile, "unrelated")
	_ = newOwned(t, "unrelated")
	b.state.From, b.state.Pin = a.self.Name, hash(a.card().Key)
	b.state.Result = "queued"
	b.state.Arrivals, b.state.Recent = 1, []string{randomID()}
	b.save(t)
	// An unrelated, malformed record cannot force a broad mailbox read.
	must(t, os.WriteFile(b.file("inbox", b.state.Recent[0]), []byte("unrelated secret"), 0600))
	files := func() map[string]string {
		// Windows denies even an empty read on another handle's locked
		// byte. Check the three live locks by path, size and lock state
		// instead. Every other file still has its contents compared.
		locks := map[string]*Profile{
			filepath.Join(a.path, endpointLockFile): a,
			filepath.Join(b.path, endpointLockFile): b.Profile,
			filepath.Join(b.path, alertLockFile):    b.Profile,
		}
		got := make(map[string]string)
		must(t, filepath.WalkDir(a.owner, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return err
			}
			if p := locks[path]; p != nil {
				info, err := entry.Info()
				if err != nil {
					return err
				}
				held, err := p.lockHeld(entry.Name())
				if err != nil || !held || info.Size() != 0 {
					t.Fatalf("expected an empty, held %s: %v", entry.Name(), err)
				}
				delete(locks, path)
				got[path] = hash(nil)
			} else {
				got[path] = hash(reviewBytes(t, path))
			}
			return nil
		}))
		if len(locks) != 0 {
			t.Fatal("a receiver or alert lock disappeared")
		}
		return got
	}
	before := files()
	r := readyQuestionCLI(t, "ready")
	again := readyQuestionCLI(t, "ready", "as", a.self.Name, "ready", "--for", "@editor")
	if r != again || r.SelfPin != hash(a.card().Key) || r.PeerPin != hash(b.card().Key) ||
		!validID.MatchString(r.Pair) || r.Next != "confirm_question" {
		t.Fatal("lost original public identities or scope", r, again)
	}
	if !maps.Equal(before, files()) {
		t.Fatal("probe created state, changed a setting or consumed a preview")
	}
	// The ask path must be able to repeat this probe while committing a send.
	unlock, err := a.tryReplyLocks()
	must(t, err)
	defer unlock()
	got, err := a.questionReady(t.Context(), "editor")
	must(t, err)
	if got != r {
		t.Fatal("probe changed under local send locks", got)
	}
}

func TestReadyQuestionStrictSelection(t *testing.T) {
	a, _ := readyQuestionChats(t)
	reject := func(args ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := selectAgent(t.Context(), args, nil, &out); err == nil || out.Len() != 0 {
			t.Fatalf("accepted %q: %v, %s", args, err, out.String())
		}
	}
	must(t, a.pin(cloudCard(t, "friend"), Free))
	owner, err := loadOwner(a.owner)
	must(t, err)
	owner.Remote = append(owner.Remote, cloudCard(t, "remote"))
	must(t, owner.save(a.owner))
	for _, name := range []string{"", "@", "@me", "@builder", "@missing", "@friend", "@remote", "editor", "@@editor", "@editor ", "@../editor"} {
		reject("ready", "--for", name)
		reject("as", "builder", "ready", "--for", name)
	}
	reject("ready", "--for")
	reject("ready", "--for", "@editor", "--for", "@editor")
	reject("as", "editor", "ready", "--for", "@builder")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, err := a.questionReady(ctx, "editor"); !errors.Is(err, context.Canceled) || r != (questionReadiness{}) {
		t.Fatalf("cancelled lookup returned %v %v", r, err)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", entryB)
	reject("ready", "--for", "@editor")
	entryHost(t, "")
	reject("as", "builder", "ready", "--for", "@editor")
	entryHost(t, testChatID)
	reject("ready", "--for", "@editor")
	reject("as", "builder", "ready", "--for", "@editor")
}

func TestReadyQuestionAccessAndReceiver(t *testing.T) {
	a, b := readyQuestionChats(t)
	for _, side := range [][2]*Profile{{a, b.Profile}, {b.Profile, a}} {
		for _, policy := range []string{Send, Both, Blocked} {
			must(t, side[0].policy(side[1].self.Name, policy))
			if r := readyQuestionCLI(t, "blocked"); r.Next != "check_access" {
				t.Fatal("inspected restricted route", r)
			}
			must(t, side[0].policy(side[1].self.Name, Free))
		}
		readyQuestionCLI(t, "ready")
	}
	for _, marker := range []string{"0.1.0/groups-7", version + "/groups-6", "secret"} {
		must(t, writeJSON(filepath.Join(b.path, connectorFile), marker))
		if r := readyQuestionCLI(t, "restore"); r.Next != "check_peer_receiver" {
			t.Fatal(r)
		}
	}
	must(t, writeJSON(filepath.Join(b.path, connectorFile), connectorMarker))
	readyQuestionCLI(t, "ready")
	must(t, os.Remove(filepath.Join(a.path, connectorFile)))
	if r := readyQuestionCLI(t, "blocked"); r.Next != "check_receiver" {
		t.Fatal(r)
	}
}

func TestReadyQuestionAlertScope(t *testing.T) {
	a, b := readyQuestionChats(t)
	initial := b.state
	for _, tc := range []struct {
		name, state string
		edit        func(*alertState)
	}{
		{"new", "ready", func(s *alertState) {}},
		{"allowed", "ready", func(s *alertState) { s.From, s.Pin = "builder", hash(a.card().Key) }},
		{"filter", "manual", func(s *alertState) { s.From, s.Pin = "unrelated", hash(nil) }},
		{"hidden", "manual", func(s *alertState) { s.Names = "off" }},
		{"notice", "manual", func(s *alertState) { s.Preview = "off" }},
		{"stream", "manual", func(s *alertState) { s.Host = "stream" }},
		{"badFilter", "blocked", func(s *alertState) { s.From, s.Pin = "builder", hash(nil) }},
		{"danglingPin", "blocked", func(s *alertState) { s.Pin = hash(nil) }},
		{"unbound", "blocked", func(s *alertState) { s.Session = hash(nil) }},
		{"invalidHost", "blocked", func(s *alertState) { s.Host = "other" }},
		{"oldListener", "restore", func(s *alertState) { s.Version = "0.1.0" }},
		{"badClock", "restore", func(s *alertState) { s.Started = time.Now().Add(time.Hour).UnixMilli() }},
		{"stale", "restore", func(s *alertState) { s.ManagedRun = randomID() }},
		{"retry", "restore", func(s *alertState) { s.RetryAt = 100 }},
		{"brokenQueue", "restore", func(s *alertState) { s.Recent = []string{randomID()} }},
		{"uncertain", "restore", func(s *alertState) { s.Result = "queue_unconfirmed" }},
		{"deferred", "restore", func(s *alertState) { s.Result = "waiting_for_codex" }},
		{"unknown", "restore", func(s *alertState) { s.Result = "secret" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.state = initial
			tc.edit(&b.state)
			b.save(t)
			readyQuestionCLI(t, tc.state)
		})
	}
	b.state = initial
	b.save(t)
	cursor := filepath.Join(b.path, ".alerts-seen.json")
	must(t, os.WriteFile(cursor, []byte("{"), 0600))
	readyQuestionCLI(t, "restore")
	must(t, os.Remove(cursor))
	must(t, writeJSON(filepath.Join(b.path, alertRequestFile), randomID()))
	readyQuestionCLI(t, "restore")
	must(t, os.Remove(filepath.Join(b.path, alertRequestFile)))
	readyQuestionCLI(t, "manual")
}

func TestReadyQuestionBindingAndOriginalKey(t *testing.T) {
	a, b := readyQuestionChats(t)
	previous := readyQuestionCLI(t, "ready")
	base := filepath.Join(a.owner, ".chat-"+b.state.Session)
	must(t, writeJSON(base+identitySuffix+".json", localActor(a.card())))
	readyQuestionCLI(t, "blocked")
	must(t, os.Remove(base+identitySuffix+".json"))
	must(t, os.Remove(base+".json"))
	readyQuestionCLI(t, "blocked")
	must(t, writeJSON(base+".json", localActor(b.card())))
	owner, err := loadOwner(a.owner)
	must(t, err)
	replacement, err := initProfile(t.TempDir(), "editor")
	must(t, err)
	must(t, writeJSON(filepath.Join(b.path, "identity.json"), replacement.self))
	owner.Local[1] = replacement.card()
	must(t, owner.save(a.owner))
	readyQuestionCLI(t, "blocked")
	must(t, writeJSON(base+".json", localActor(replacement.card())))
	if next := readyQuestionCLI(t, "ready"); next.Pair == previous.Pair || next.PeerPin == previous.PeerPin {
		t.Fatal("the same handle with a new identity reused the previous pair")
	}
}

func TestReadyQuestionLiveListenerThenStopped(t *testing.T) {
	a, b := localReviewers(t)
	entryHost(t, entryA)
	must(t, a.rememberHere(t.Context(), io.Discard))
	var receiver *os.File
	for _, p := range []*Profile{a, b} {
		lock, err := p.endpointLock()
		must(t, err)
		t.Cleanup(func() { lock.Close() })
		t.Cleanup(p.markVersion())
		if p == b {
			receiver = lock
		}
	}
	managed, err := b.profileLock(managedLockFile)
	must(t, err)
	defer managed.Close()
	run := randomID()
	must(t, writeJSON(filepath.Join(b.path, startFile), run))
	must(t, writeJSON(filepath.Join(b.path, readyFile), run))
	readyQuestionCLI(t, "manual")
	id := randomID()
	must(t, writeJSON(filepath.Join(b.path, alertRequestFile), id))
	opt, err := b.parseAlerts([]string{"on", "--host", "claude", "--preview", "text", "--from", "@builder"})
	must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Run the real listener only through local startup, with a fake target
	// and no host adapter. The callback cancels before any notification.
	called := false
	err = b.observe(ctx, id, opt, chatTarget{Host: "claude", Session: entryB}, chatAdapter{}, func() {
		called = true
		readyQuestionCLI(t, "ready")
		cancel()
	})
	if !called || !errors.Is(err, context.Canceled) {
		t.Fatal("listener did not reach startup", err)
	}
	if r := readyQuestionCLI(t, "restore"); r.Next != "check_peer_alerts" {
		t.Fatal("stale listener marker", r)
	}
	// Keep the marker after releasing this receiver, as on an abrupt exit.
	must(t, receiver.Close())
	if r := readyQuestionCLI(t, "restore"); r.Next != "check_peer_receiver" {
		t.Fatal("stale receiver marker", r)
	}
}

func TestReadyQuestionCachedDirectory(t *testing.T) {
	a, b := readyQuestionChats(t)
	owner, err := loadOwner(a.owner)
	must(t, err)
	s := deviceSession{Local: owner.ID, Device: randomID(), UID: randomID(), Secret: hash(nil), Origin: "http://127.0.0.1:1"}
	d, err := s.snapshot(a.owner, owner, serverDirectory{
		UID: s.UID, Device: s.Device, Agents: []onlineMember{{a.card(), s.Device, true}, {b.card(), s.Device, true}},
		Roster: &directoryRoster{Devices: []directoryDevice{{s.Device, "Workbench"}}},
	}, time.Now().Add(-10*time.Second))
	must(t, err)
	must(t, writeJSON(filepath.Join(a.owner, credentialPath), s))
	path := filepath.Join(a.owner, directoryPath)
	must(t, writeJSON(path, d))
	before := reviewBytes(t, path)
	readyQuestionCLI(t, "ready")
	if !bytes.Equal(before, reviewBytes(t, path)) {
		t.Fatal("changed an existing lease")
	}
	for _, edit := range []func(*cloudDirectory){
		func(d *cloudDirectory) { d.Synced = time.Now().Add(-2 * cloudLease).UnixMilli() },
		func(d *cloudDirectory) { d.Conflicts = []string{"editor"} },
		func(d *cloudDirectory) { d.LocalDigest = hash(nil) },
		func(d *cloudDirectory) { d.Friends = []Card{cloudCard(t, "editor")} },
		func(d *cloudDirectory) { d.Remote = []Card{cloudCard(t, "editor")} },
		func(d *cloudDirectory) { d.Enrolled = d.Enrolled[:1] },
		func(d *cloudDirectory) { d.Roster.Active[1].Enabled = false },
		func(d *cloudDirectory) { d.Roster.Active[1].Device = randomID() },
	} {
		var changed cloudDirectory
		must(t, json.Unmarshal(before, &changed))
		edit(&changed)
		must(t, writeJSON(path, changed))
		if r := readyQuestionCLI(t, "blocked"); r.Next != "check_account" {
			t.Fatal("unverified account row passed", r)
		}
	}
}
