package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readyCheckCLI(t *testing.T, p *Profile, target, state, self, peer string) checkReadiness {
	t.Helper()
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), []string{"as", p.self.Name, "check", target, "ready"}, nil, &out))
	var got checkReadiness
	d := json.NewDecoder(&out)
	d.DisallowUnknownFields()
	must(t, d.Decode(&got))
	if d.Decode(new(any)) != io.EOF || got.State != state || got.Receiver != self || got.PeerReceiver != peer || got.ReceiverNotice == "" {
		t.Fatalf("check ready: %+v, want %s / %s / %s", got, state, self, peer)
	}
	return got
}

func rejectCheckCLI(t *testing.T, p *Profile, want error, args ...string) {
	t.Helper()
	var out bytes.Buffer
	body := strings.NewReader(`{"text":"Check this boundary","sha256":"` + hash(nil) + `"}`)
	err := selectAgent(t.Context(), append([]string{"as", p.self.Name, "check"}, args...), body, &out)
	if err == nil || want != nil && !errors.Is(err, want) || out.Len() != 0 {
		t.Fatalf("check returned %v, %d bytes, want %v and no output", err, out.Len(), want)
	}
}

func TestCheckReadyAfterBriefReview(t *testing.T) {
	useHome(t)
	entryHost(t, entryA)
	invite := enterReview(t, "invite", "--create-if-missing")
	entryHost(t, "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", entryB)
	accepted := enterReview(t, "accept", invite.Code, "--from", invite.Self, "--create-if-missing")
	a, err := namedProfile(invite.Self)
	must(t, err)
	b, err := namedProfile(accepted.Self)
	must(t, err)
	target := "@" + b.self.Name
	entryHost(t, entryA)
	// A version marker left by an exited process is never proof of a live receiver.
	must(t, writeJSON(filepath.Join(b.path, connectorFile), "0.19.0/groups-7"))
	book := filepath.Join(a.owner, reviewFile)
	before := reviewBytes(t, book)
	v := readyCheckCLI(t, a, target, "stopped", "stopped", "stopped")
	if !strings.Contains(v.ReceiverNotice, "Ask in each chat") || strings.Contains(v.ReceiverNotice, "refresh") {
		t.Fatal(v.ReceiverNotice)
	}
	for _, p := range []*Profile{a, b} {
		for _, name := range []string{endpointLockFile, startFile, readyFile, alertRequestFile, ".outbox.lock"} {
			if _, err := os.Lstat(filepath.Join(p.path, name)); !os.IsNotExist(err) {
				t.Fatal("created state while checking receivers", name, err)
			}
		}
	}
	for _, args := range [][]string{
		{invite.Code, "ready"}, {strings.ToLower(invite.Code), "ready"}, {b.self.Name, "ready"},
		{target, "ready", "--wait", "2"}, {target, "ready", "--before", randomID()}, {target, "ready", randomID()},
		{"@missing", "ready"}, {"@" + a.self.Name, "ready"}, {"@", "ready"}, {"ready"},
	} {
		rejectCheckCLI(t, a, nil, args...)
	}
	rejectCheckCLI(t, a, errCheckOffline, target, "ask")
	if !bytes.Equal(before, reviewBytes(t, book)) || len(names(filepath.Join(a.path, "sent"))) != 0 {
		t.Fatal("changed a summary invitation or queued a check")
	}
	entryCount(t, 2)

	// The remote-only stop still permits the ordinary queue. No readiness
	// read starts another identity, sends mail or grants approval.
	lock, err := a.endpointLock()
	must(t, err)
	defer lock.Close()
	defer a.markVersion()()
	readyCheckCLI(t, a, target, "stopped", "ready", "stopped")
	entryHost(t, "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", entryB)
	readyCheckCLI(t, b, "@"+a.self.Name, "stopped", "stopped", "ready")
	rejectCheckCLI(t, b, errCheckSelfOff, "@"+a.self.Name, "ask")
	entryHost(t, entryA)
	q, err := a.writeCheck(t.Context(), target, "ask", "", checkInput{Text: "Adjacent slots?", SHA256: hash(nil)})
	must(t, err)
	if q.State != "queued" || b.running() || len(names(filepath.Join(b.path, "inbox"))) != 0 {
		t.Fatal("offline delivery changed", q.State)
	}
}

func TestCheckReadyReceiverEvidence(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	peer := "@" + b.self.Name
	marker := filepath.Join(b.path, connectorFile)
	readyCheckCLI(t, a, f.code, "ready", "ready", "ready")
	for _, bad := range []string{"99.1.0/groups-7", "0.09.0/groups-7", "0.1.4294967296/groups-7", version + "/groups-6", b.path} {
		must(t, writeJSON(marker, bad))
		v := readyCheckCLI(t, a, peer, "unknown", "ready", "unknown")
		if strings.Contains(v.ReceiverNotice, bad) || strings.Contains(v.ReceiverNotice, "updat") {
			t.Fatal("claimed an upgrade or echoed private data", v)
		}
	}
	must(t, os.WriteFile(marker, []byte(`"`+connectorMarker+`" {}`), 0600))
	readyCheckCLI(t, a, f.code, "unknown", "ready", "unknown")
	rejectCheckCLI(t, a, errCheckUnknown, peer, "ask")
	must(t, os.Remove(marker))
	readyCheckCLI(t, b, f.code, "unknown", "unknown", "ready")
	must(t, writeJSON(marker, "0.9.0/groups-7"))
	readyCheckCLI(t, a, f.code, "update_required", "ready", "update_required")
	readyCheckCLI(t, b, f.code, "update_required", "update_required", "ready")
	rejectCheckCLI(t, a, errCheckUpgrade, peer, "ask")
	if len(names(filepath.Join(a.path, "sent"))) != 0 {
		t.Fatal("failed check reserved a message")
	}
	must(t, writeJSON(marker, connectorMarker))
	readyCheckCLI(t, a, peer, "ready", "ready", "ready")
}

func TestCheckReadyUnknownLockAndRemote(t *testing.T) {
	a, b := localReviewers(t)
	peer := "@" + b.self.Name
	must(t, os.Mkdir(filepath.Join(b.path, endpointLockFile), 0700))
	readyCheckCLI(t, a, peer, "unknown", "stopped", "unknown")
	rejectCheckCLI(t, a, errCheckUnknown, peer, "ask")
	owner, err := loadOwner(a.owner)
	must(t, err)
	owner.Local = []Card{a.card()}
	owner.Remote = []Card{b.card()}
	must(t, owner.save(a.owner))
	rejectCheckCLI(t, a, errCheckPair, peer, "ready")
}

func TestCheckReadyPermissionsAndMCP(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	target := "@" + b.self.Name
	cs := checkClient(t, a, true)
	// Neither the peer's mailbox nor this chat's mail is needed for readiness.
	for _, p := range []*Profile{a, b} {
		must(t, os.WriteFile(p.file("inbox", randomID()), []byte("{"), 0600))
	}
	v := readyCheckCLI(t, a, f.code, "ready", "ready", "ready")
	for _, in := range []checkToolInput{{Op: "ready", Peer: b.self.Name}, {Op: "ready", Code: f.code}} {
		got := callCheck(t, cs, in)
		if got != (checkToolOutput{State: v.State, Receiver: v.Receiver, PeerReceiver: v.PeerReceiver, ReceiverNotice: v.ReceiverNotice}) {
			t.Fatal("tool disagreed with CLI or exposed other fields", got)
		}
	}
	for _, in := range []string{
		`{"op":"ready"}`, `{"op":"ready","code":"XYZ"}`, `{"op":"ready","code":"` + f.code + `","peer":"` + b.self.Name + `"}`,
		`{"op":"ready","peer":"` + b.self.Name + `","text":""}`, `{"op":"ready","peer":"` + b.self.Name + `","wait_seconds":0}`,
		`{"op":"ready","code":"` + f.code + `","before":""}`, `{"op":"ready","code":"` + f.code + `","sha256":"` + hash(nil) + `"}`,
	} {
		rejectCheckTool(t, cs, json.RawMessage(in))
	}
	entryHost(t, entryA)
	rejectCheckCLI(t, a, errFollowIdentity, f.code, "ready")
	rejectCheckTool(t, cs, checkToolInput{Op: "ready", Peer: b.self.Name})
	must(t, a.rememberHere(t.Context(), io.Discard))
	readyCheckCLI(t, a, f.code, "ready", "ready", "ready")
	rejectCheckCLI(t, b, errChatConflict, f.code, "ready")
	must(t, b.policy(a.self.Name, Blocked))
	rejectCheckCLI(t, a, errCheckPair, target, "ready")
	rejectCheckTool(t, cs, checkToolInput{Op: "ready", Code: f.code})
	rejectCheckCLI(t, a, errCheckPair, target, "ask")
	must(t, b.policy(a.self.Name, Free))
	must(t, a.policy(b.self.Name, Blocked))
	rejectCheckCLI(t, a, errCheckPair, f.code, "ready")
	if len(names(filepath.Join(a.path, "sent"))) != 0 {
		t.Fatal("a stale readiness result bypassed a block")
	}
}
