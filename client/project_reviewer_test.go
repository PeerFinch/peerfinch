package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func reviewerFixture(t *testing.T) (*Profile, *taskTestChat, reviewerScope, questionReadiness) {
	t.Helper()
	a, b := readyQuestionChats(t)
	t.Chdir(t.TempDir())
	s, err := reviewerHere()
	must(t, err)
	return a, b, s, readyQuestionCLI(t, "ready")
}

func storedReviewer(t *testing.T, s reviewerScope, r questionReadiness) {
	t.Helper()
	got, err := s.apply(t.Context(), "save", r.To, r.Pair, true)
	must(t, err)
	if got != (questionReadiness{State: "saved"}) {
		t.Fatal("save exposed information")
	}
}

func reviewerDenied(t *testing.T, s reviewerScope, op, target, pair string, approved bool) {
	t.Helper()
	got, err := s.apply(t.Context(), op, target, pair, approved)
	if err == nil || got != (questionReadiness{}) {
		t.Fatal("request unexpectedly succeeded or exposed a candidate", op)
	}
}

func TestProjectReviewerNewAsker(t *testing.T) {
	_, b, s, r := reviewerFixture(t)
	// No profile changes, no project changes, and no notification delivery.
	before := taskHistoryDisk(t, &Profile{path: s.dir})
	storedReviewer(t, s, r)
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
		t.Fatal("wrote a project file")
	}
	data := reviewBytes(t, s.path())
	for _, secret := range []string{entryA, entryB, r.Self, r.Pair, r.SelfPin, s.folder, s.dir} {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatal("unnecessary field in saved selection")
		}
	}
	// Only the new slot and the modification time of its parent may differ.
	after := taskHistoryDisk(t, &Profile{path: s.dir})
	delete(before, s.dir)
	delete(after, s.dir)
	delete(after, s.path())
	if !maps.Equal(before, after) {
		t.Fatal("changed profile, authorization or mail")
	}
	unchanged := taskHistoryDisk(t, &Profile{path: s.dir})
	storedReviewer(t, s, r)
	show, err := s.apply(t.Context(), "show", "", "", true)
	must(t, err)
	if show != r {
		t.Fatal("not an ordinary fresh ready result")
	}
	if !maps.Equal(unchanged, taskHistoryDisk(t, &Profile{path: s.dir})) {
		t.Fatal("lookup or repeated save wrote data")
	}
	// A new chat in this same directory must keep its own current identity.
	other := newOwned(t, "builder2")
	entryHost(t, testChatID)
	must(t, other.rememberHere(t.Context(), io.Discard))
	lock, err := other.endpointLock()
	must(t, err)
	defer lock.Close()
	defer other.markVersion()()
	fresh, err := other.questionReady(t.Context(), "editor")
	must(t, err)
	got, err := s.apply(t.Context(), "show", "", "", true)
	must(t, err)
	if got != fresh || got.PeerPin != r.PeerPin || got.Pair == r.Pair || got.Self != "builder2" || got.State != "ready" {
		t.Fatal("previous A was reused")
	}
	reviewerDenied(t, s, "save", r.To, r.Pair, true)
	if !bytes.Equal(data, reviewBytes(t, s.path())) {
		t.Fatal("lookup or conflict rewrote saved reviewer")
	}
	// Removing a selection does not need the original receiver online.
	must(t, os.Remove(filepath.Join(b.path, connectorFile)))
	reviewerDenied(t, s, "show", "", "", true)
	reviewerDenied(t, s, "forget", "", "", false)
	if value, err := s.apply(t.Context(), "forget", "", "", true); err != nil || value != (questionReadiness{State: "forgotten"}) {
		t.Fatal(value, err)
	}
	if _, err := os.Lstat(s.path()); !os.IsNotExist(err) {
		t.Fatal("slot survived")
	}
	reviewerDenied(t, s, "show", "", "", true)
}

func TestProjectReviewerApprovalAndConflict(t *testing.T) {
	_, _, s, r := reviewerFixture(t)
	for _, tc := range [][3]string{{"save", r.To, r.Pair}, {"show", "", ""}, {"forget", "", ""}} {
		reviewerDenied(t, s, tc[0], tc[1], tc[2], false)
	}
	for _, tc := range [][3]string{
		{"save", "editor", r.Pair}, {"save", "@../editor", r.Pair}, {"save", "@me", r.Pair},
		{"save", "@editor", ""}, {"save", "@editor", randomID()}, {"show", "@editor", ""},
		{"forget", "", "pair"}, {"pick", "", ""},
	} {
		reviewerDenied(t, s, tc[0], tc[1], tc[2], true)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.apply(ctx, "save", r.To, r.Pair, true); err == nil {
		t.Fatal("cancelled save")
	}
	if _, err := os.Lstat(s.path()); !os.IsNotExist(err) {
		t.Fatal("unapproved creation")
	}
	storedReviewer(t, s, r)
	old := reviewBytes(t, s.path())
	alt := bindTaskChat(t, newOwned(t, "other"), testChatID)
	alt.state.Started, alt.state.Result = time.Now().UnixMilli(), "ready"
	alt.save(t)
	entryHost(t, entryA)
	second := readyQuestionCLIForProject(t, "other")
	if _, err := s.apply(t.Context(), "save", second.To, second.Pair, true); !errors.Is(err, errReviewerConflict) {
		t.Fatal("silently changed B", err)
	}
	if !bytes.Equal(old, reviewBytes(t, s.path())) {
		t.Fatal("changed selected B")
	}
	_, err := s.apply(t.Context(), "forget", "", "", true)
	must(t, err)
	storedReviewer(t, s, second)
}

func readyQuestionCLIForProject(t *testing.T, peer string) questionReadiness {
	t.Helper()
	v, err := (*Profile)(nil).questionReady(t.Context(), peer)
	must(t, err)
	if v.State != "ready" {
		t.Fatal("invalid test fixture", v)
	}
	return v
}

func TestProjectReviewerDirectoryAndCorruption(t *testing.T) {
	_, _, s, r := reviewerFixture(t)
	storedReviewer(t, s, r)
	raw := reviewBytes(t, s.path())
	root, err := os.Getwd()
	must(t, err)
	tmp := t.TempDir()
	t.Chdir(tmp)
	reviewerDenied(t, s, "save", r.To, r.Pair, true)
	reviewerDenied(t, s, "show", "", "", true)
	reviewerDenied(t, s, "forget", "", "", true)
	other, err := reviewerHere()
	must(t, err)
	must(t, os.WriteFile(filepath.Base(other.path()), raw, 0600))
	reviewerDenied(t, other, "show", "", "", true)
	must(t, os.WriteFile(other.path(), raw, 0600))
	reviewerDenied(t, other, "show", "", "", true)
	must(t, os.Remove(other.path()))
	t.Chdir(root)
	for _, broken := range [][]byte{[]byte("{}"), append(bytes.Clone(raw), 'X'), bytes.Replace(raw, []byte("editor"), []byte("worker"), 1), bytes.Repeat([]byte("0"), 513)} {
		must(t, os.WriteFile(s.path(), broken, 0600))
		reviewerDenied(t, s, "save", r.To, r.Pair, true)
		reviewerDenied(t, s, "show", "", "", true)
		if !bytes.Equal(reviewBytes(t, s.path()), broken) {
			t.Fatal("overwrote invalid slot")
		}
	}
	must(t, os.Remove(s.path()))
	if runtime.GOOS != "windows" {
		must(t, os.WriteFile("untrusted", raw, 0600))
		must(t, os.Symlink(filepath.Join(root, "untrusted"), s.path()))
		for _, op := range []string{"show", "forget"} {
			reviewerDenied(t, s, op, "", "", true)
		}
		reviewerDenied(t, s, "save", r.To, r.Pair, true)
		must(t, os.Remove(s.path()))
		must(t, os.Link(filepath.Join(root, "untrusted"), s.path()))
		reviewerDenied(t, s, "show", "", "", true)
		reviewerDenied(t, s, "save", r.To, r.Pair, true)
		reviewerDenied(t, s, "forget", "", "", true)
		must(t, os.Remove(s.path()))
		must(t, os.WriteFile(s.path(), raw, 0644))
		must(t, os.Chmod(s.path(), 0644))
		reviewerDenied(t, s, "show", "", "", true)
	}
}

func TestProjectReviewerRebindSameProfile(t *testing.T) {
	a, b, s, r := reviewerFixture(t)
	storedReviewer(t, s, r)
	// Identical key and handle, even an identical UUID modulo spelling.
	other := chatTarget{Host: "codex", Session: strings.ToUpper(entryB)}
	must(t, writeJSON(filepath.Join(a.owner, ".chat-"+other.digest()+".json"), localActor(b.card())))
	b.state.Session = other.digest()
	b.save(t)
	fresh := readyQuestionCLI(t, "ready")
	if fresh.PeerPin != r.PeerPin || fresh.Pair == r.Pair {
		t.Fatal("bad test fixture")
	}
	reviewerDenied(t, s, "show", "", "", true)
	reviewerDenied(t, s, "save", fresh.To, fresh.Pair, true)
	_, err := s.apply(t.Context(), "forget", "", "", true)
	must(t, err)
	reviewerDenied(t, s, "save", r.To, r.Pair, true)
	storedReviewer(t, s, fresh)
}

func TestProjectReviewerChangeKey(t *testing.T) {
	a, b, s, r := reviewerFixture(t)
	storedReviewer(t, s, r)
	owner, err := loadOwner(a.owner)
	must(t, err)
	replacement, err := initProfile(t.TempDir(), "editor")
	must(t, err)
	must(t, writeJSON(filepath.Join(b.path, "identity.json"), replacement.self))
	owner.Local[1] = replacement.card()
	must(t, owner.save(a.owner))
	must(t, writeJSON(filepath.Join(a.owner, ".chat-"+b.state.Session+".json"), localActor(replacement.card())))
	fresh := readyQuestionCLI(t, "ready")
	if fresh.PeerPin == r.PeerPin {
		t.Fatal("test key did not change")
	}
	reviewerDenied(t, s, "show", "", "", true)
	reviewerDenied(t, s, "save", fresh.To, fresh.Pair, true)
}

func TestProjectReviewerRestrictions(t *testing.T) {
	a, b, s, r := reviewerFixture(t)
	storedReviewer(t, s, r)
	base := filepath.Join(a.owner, ".chat-"+b.state.Session)
	raw := reviewBytes(t, base+".json")
	must(t, os.WriteFile(base+".json", append(raw, []byte(" garbage")...), 0600))
	reviewerDenied(t, s, "show", "", "", true)
	must(t, os.WriteFile(base+".json", raw, 0600))
	must(t, writeJSON(base+identitySuffix+".json", localActor(a.card())))
	reviewerDenied(t, s, "show", "", "", true)
	must(t, os.Remove(base+identitySuffix+".json"))
	initial := b.state
	for _, change := range []func(*alertState){
		func(st *alertState) { st.Preview = "off" },
		func(st *alertState) { st.Names = "off" },
		func(st *alertState) { st.From = "elsewhere"; st.Pin = hash(nil) },
		func(st *alertState) { st.Version = "0.1.0" },
	} {
		b.state = initial
		change(&b.state)
		b.save(t)
		reviewerDenied(t, s, "show", "", "", true)
	}
	b.state = initial
	b.save(t)
	for _, side := range [][2]*Profile{{a, b.Profile}, {b.Profile, a}} {
		must(t, side[0].policy(side[1].self.Name, Blocked))
		reviewerDenied(t, s, "show", "", "", true)
		must(t, side[0].policy(side[1].self.Name, Free))
	}
	owner, err := loadOwner(a.owner)
	must(t, err)
	device := deviceSession{Local: owner.ID, Device: randomID(), UID: randomID(), Secret: hash(nil), Origin: "http://127.0.0.1:1"}
	d, err := device.snapshot(a.owner, owner, serverDirectory{UID: device.UID, Device: device.Device, Agents: []onlineMember{{a.card(), device.Device, true}, {b.card(), device.Device, true}}, Roster: &directoryRoster{Devices: []directoryDevice{{device.Device, "Workbench"}}}}, time.Now().Add(-time.Second))
	must(t, err)
	must(t, writeJSON(filepath.Join(a.owner, credentialPath), device))
	path := filepath.Join(a.owner, directoryPath)
	must(t, writeJSON(path, d))
	_, err = s.apply(t.Context(), "show", "", "", true)
	must(t, err)
	copy := reviewBytes(t, path)
	for _, change := range []func(*cloudDirectory){
		func(d *cloudDirectory) { d.Synced = time.Now().Add(-2 * cloudLease).UnixMilli() },
		func(d *cloudDirectory) { d.Roster.Active[1].Device = randomID() },
		func(d *cloudDirectory) { d.Roster.Active[1].Enabled = false },
	} {
		var changed cloudDirectory
		must(t, json.Unmarshal(copy, &changed))
		change(&changed)
		must(t, writeJSON(path, changed))
		reviewerDenied(t, s, "show", "", "", true)
	}
}

func TestProjectReviewerConcurrentChoice(t *testing.T) {
	_, _, s, r := reviewerFixture(t)
	c := bindTaskChat(t, newOwned(t, "reviewer3"), testChatID)
	c.state.Started, c.state.Result = time.Now().UnixMilli(), "ready"
	c.save(t)
	entryHost(t, entryA)
	second := readyQuestionCLIForProject(t, "reviewer3")
	type result struct {
		peer string
		err  error
	}
	done := make(chan result, 2)
	start := make(chan struct{})
	for _, pick := range []questionReadiness{r, second} {
		go func() {
			<-start
			_, err := s.apply(t.Context(), "save", pick.To, pick.Pair, true)
			done <- result{pick.Peer, err}
		}()
	}
	close(start)
	x, y := <-done, <-done
	if x.err != nil {
		x, y = y, x
	}
	if x.err != nil || !errors.Is(y.err, errReviewerConflict) {
		t.Fatal("expected one winner", x, y)
	}
	show, err := s.apply(t.Context(), "show", "", "", true)
	must(t, err)
	if show.Peer != x.peer {
		t.Fatal("lost winner")
	}
}

func TestProjectReviewerFreshCheckout(t *testing.T) {
	_, _, s, r := reviewerFixture(t)
	storedReviewer(t, s, r)
	here, err := os.Getwd()
	must(t, err)
	// reviewerFixture already registered cleanup for the previous directory.
	// A second t.Chdir here would keep the outgoing directory open until
	// cleanup, preventing this rename on Windows.
	must(t, os.Chdir(filepath.Dir(here)))
	must(t, os.Rename(here, here+"-moved"))
	must(t, os.Mkdir(here, 0700))
	t.Chdir(here)
	other, err := reviewerHere()
	must(t, err)
	if other.folder == s.folder {
		t.Fatal("replacement inherited marker")
	}
	reviewerDenied(t, s, "show", "", "", true)
	reviewerDenied(t, other, "show", "", "", true)
	reviewerDenied(t, s, "forget", "", "", true)
	if _, err := os.Lstat(s.path()); err != nil {
		t.Fatal("stale removal")
	}
}

func TestProjectReviewerRejectsLocalConfig(t *testing.T) {
	_, _, s, r := reviewerFixture(t)
	root, err := os.Getwd()
	must(t, err)
	conf := filepath.Join(root, "in-project")
	must(t, os.MkdirAll(filepath.Join(conf, "peerfinch", "agents"), 0700))
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA", "USERPROFILE"} {
		t.Setenv(key, conf)
	}
	if _, err := reviewerHere(); err == nil {
		t.Fatal("project supplied its own config")
	}
	reviewerDenied(t, s, "save", r.To, r.Pair, true)
	reviewerDenied(t, s, "show", "", "", true)
}

func TestProjectReviewerNextDay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, _, s, r := reviewerFixture(t)
		storedReviewer(t, s, r)
		time.Sleep(25 * time.Hour)
		next, err := reviewerHere()
		must(t, err)
		ready, err := next.apply(t.Context(), "show", "", "", true)
		must(t, err)
		if ready != r {
			t.Fatal("changed the selection when reopening the project")
		}
		entryHost(t, "")
		reviewerDenied(t, next, "show", "", "", true)
		entryHost(t, testChatID)
		reviewerDenied(t, next, "show", "", "", true)
		entryHost(t, entryA)
		owner, err := loadOwner(a.owner)
		must(t, err)
		owner.ID = randomID()
		must(t, owner.save(a.owner))
		reviewerDenied(t, next, "show", "", "", true)
	})
}

func TestProjectReviewerCLI(t *testing.T) {
	_, _, scope, ready := reviewerFixture(t)
	encoded, err := json.Marshal(map[string]string{"to": ready.To, "pair": ready.Pair})
	must(t, err)
	call := func(args []string, data string, want string) {
		t.Helper()
		var out bytes.Buffer
		err := reviewerCommand(t.Context(), args, strings.NewReader(data), &out)
		if want == "" {
			if err == nil || out.Len() != 0 || strings.Contains(err.Error(), ready.Pair) {
				t.Fatal("unapproved or malformed operation returned data")
			}
			return
		}
		must(t, err)
		if strings.TrimSpace(out.String()) != want {
			t.Fatal("unexpected project reviewer output")
		}
	}
	valid := string(encoded)
	for _, args := range [][]string{{}, {"save"}, {"show"}, {"forget"}, {"save", "--approved", "--approved"}, {"--approved", "show"}, {"show", "--any", "--approved"}, {"list", "--approved"}} {
		call(args, valid, "")
	}
	save := []string{"save", "--approved"}
	show := []string{"show", "--approved"}
	forget := []string{"forget", "--approved"}
	for _, body := range []string{"", "{}", valid + valid, valid + "x", strings.Repeat(" ", 513) + valid,
		strings.Replace(valid, `"pair":`, `"pair":"x","pair":`, 1),
		strings.Replace(valid, `"pair":`, `"Pair":`, 1),
		strings.Replace(valid, `"to":`, `"other":"x","to":`, 1),
		strings.Replace(valid, `"to":`, `"to":null,"to":`, 1),
		strings.Replace(valid, ready.Pair, strings.Repeat("0", len(ready.Pair)), 1),
		strings.Replace(valid, ready.To, ready.Peer, 1)} {
		call(save, body, "")
	}
	if _, err := os.Stat(scope.path()); !os.IsNotExist(err) {
		t.Fatal("invalid input left a choice")
	}
	call(show, "", "")
	call(save, valid, `{"state":"saved"}`)
	call(save, valid, `{"state":"saved"}`)
	wanted, err := json.Marshal(matchedReviewer{ready, "project_choice"})
	must(t, err)
	call(show, "", string(wanted))
	call(forget, "", `{"state":"forgotten"}`)
	call(show, "", "")
	if help := cliHelp([]string{"help", "reviewer"}); help != reviewerUsage || len(help) >= 2048 || !strings.Contains(help, "show --approved") {
		t.Fatal("missing project reviewer instructions")
	}
}

type reviewerMoveDuringRead struct {
	other string
	body  *bytes.Reader
}

func (r reviewerMoveDuringRead) Read(p []byte) (int, error) {
	if err := os.Chdir(r.other); err != nil {
		return 0, err
	}
	return r.body.Read(p)
}

func TestProjectReviewerFolderChangedDuringApproval(t *testing.T) {
	_, _, original, r := reviewerFixture(t)
	body, err := json.Marshal(map[string]string{"to": r.To, "pair": r.Pair})
	must(t, err)
	next := t.TempDir()
	in := reviewerMoveDuringRead{other: next, body: bytes.NewReader(body)}
	var out bytes.Buffer
	err = reviewerCommand(t.Context(), []string{"save", "--approved"}, in, &out)
	if !errors.Is(err, errReviewerMissing) || out.Len() != 0 {
		t.Fatal("selection survived folder change")
	}
	current, err := reviewerHere()
	must(t, err)
	if current == original {
		t.Fatal("test did not change project folder")
	}
	for _, s := range []reviewerScope{original, current} {
		if _, err := os.Stat(s.path()); !os.IsNotExist(err) {
			t.Fatal("unexpected reviewer choice")
		}
	}
}
