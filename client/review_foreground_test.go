package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestForegroundInvitationOnly(t *testing.T) {
	code := newReviewCode()
	for _, op := range []string{"read", "status"} {
		args := []string{op, code, "--wait", "240"}
		r, err := parseReview(args)
		must(t, err)
		if r.wait != 240*time.Second || r.writesMail() {
			t.Fatal("wrong scope")
		}
		input, err := json.Marshal(reviewInput{Op: op, Code: code, WaitSeconds: 240})
		must(t, err)
		m, err := parseReviewTool(input)
		must(t, err)
		if m != r {
			t.Fatal("MCP and CLI selectors differ")
		}
	}
	for _, args := range [][]string{
		{"read", code, "--wait", "241"}, {"status", code, "--wait", "241"},
		{"answer", code, "--wait", "240"}, {"ask", code, "--wait", "240"},
		{"accept", code, "--wait", "240"}, {"preview", code, "--wait", "240"},
		{"read", "--peer", "editor", "--question", randomID(), "--wait", "121"},
	} {
		if _, err := parseReview(args); err == nil {
			t.Fatal("out-of-scope wait")
		}
	}
}

func TestForegroundThreeHumanPauses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := localChecks(t)
		a, b := f.a, f.b
		code := runReview(t, a, "invite").Code
		start := time.Now()
		go func() {
			time.Sleep(125 * time.Second)
			runReview(t, b, "accept", code, "--from", a.self.Name)
		}()
		v := runReview(t, a, "status", code, "--wait", "240")
		if v.State != "accepted" || v.Peer != b.self.Name || v.PeerConnectorVersion != version || v.Question != nil {
			t.Fatal("status not ready")
		}
		if n := len(names(filepath.Join(a.path, "sent"))); n != 0 {
			t.Fatal("approval was bypassed")
		}
		go func() {
			time.Sleep(125 * time.Second)
			reviewMsg(t, a, "approved question", "ask", code, "--to", b.self.Name)
			deliver(t, f.x)
		}()
		q := runReview(t, b, "read", code, "--wait", "240")
		if q.Phase != "question_received" || q.Question.Text != "approved question" {
			t.Fatal("wrong question")
		}
		go func() {
			time.Sleep(125 * time.Second)
			reviewMsg(t, b, "approved answer", "answer", code, "--reply-to", q.Question.ID)
			deliver(t, f.y)
		}()
		answer := runReview(t, a, "read", code, "--wait", "240")
		if answer.Phase != "answer_received" || answer.Answer.ReplyTo != q.Question.ID ||
			answer.Answer.Text != "approved answer" || time.Since(start) < 375*time.Second {
			t.Fatal("lost answer")
		}
		for _, p := range []*Profile{a, b} {
			if len(names(filepath.Join(p.path, "sent"))) != 1 {
				t.Fatal("more than one send")
			}
		}
	})
}

func TestForegroundBoundedAndGuarded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := localChecks(t)
		code := reviewPair(t, f.a, f.b)
		start := time.Now()
		v := runReview(t, f.b, "read", code, "--wait", "240")
		if v.Phase != "waiting_for_question" || time.Since(start) != 240*time.Second {
			t.Fatal("unsafe timeout")
		}
		must(t, f.a.policy(f.b.self.Name, Both))
		start = time.Now()
		v = runReview(t, f.b, "read", code, "--wait", "240")
		if v.Phase != "waiting_for_question" || time.Since(start) > 90*time.Second {
			t.Fatal("hid contact approval")
		}
	})
}

func observeReview(t *testing.T, p *Profile, code, seconds string) foregroundObservation {
	t.Helper()
	var out bytes.Buffer
	must(t, p.reviewCommand(t.Context(), []string{"status", code, "--foreground", seconds}, nil, &out))
	var result foregroundObservation
	must(t, json.Unmarshal(out.Bytes(), &result))
	if result.Question != nil || result.Answer != nil || result.Receipt != nil || result.Code != "" {
		t.Fatal("observer exposed mail")
	}
	return result
}

func TestScopedReviewMetadataOfflineWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := localReviewers(t)
		code := runReview(t, a, "invite").Code
		original := reviewBytes(t, filepath.Join(a.owner, reviewFile))
		start := time.Now()
		if v := runReview(t, a, "status", code, "--wait", "240"); v.State != "waiting" || v.ForegroundStatus != "" || time.Since(start) != 0 {
			t.Fatal("legacy CLI fast return changed")
		}
		input, _ := json.Marshal(reviewInput{Op: "status", Code: code, WaitSeconds: 240})
		req, err := parseReviewTool(input)
		must(t, err)
		v, err := a.runReview(t.Context(), req)
		must(t, err)
		if req.foreground != 0 || v.State != "waiting" || v.ForegroundStatus != "" || time.Since(start) != 0 {
			t.Fatal("MCP wait changed")
		}
		if _, err = parseReviewTool([]byte(`{"op":"status","code":"` + code + `","foreground":240}`)); err == nil {
			t.Fatal("MCP accepted CLI-only argument")
		}
		timed := observeReview(t, a, code, "240")
		if timed.State != "waiting" || timed.ForegroundStatus != "waiting_for_reviewer" || time.Since(start) != 240*time.Second ||
			timed.SelfForeground || timed.PeerForeground || timed.PeerRunning != nil {
			t.Fatal("offline status ended early or claimed acceptance")
		}
		if !bytes.Equal(original, reviewBytes(t, filepath.Join(a.owner, reviewFile))) {
			t.Fatal("observer changed invitation")
		}
		for _, p := range []*Profile{a, b} {
			for _, file := range []string{endpointLockFile, foregroundLock(reviewKey(code)), connectorFile, ".review-port-" + reviewKey(code) + ".json"} {
				if _, e := os.Lstat(filepath.Join(p.path, file)); !os.IsNotExist(e) {
					t.Fatal("observer created endpoint state", file)
				}
			}
		}
		start = time.Now()
		go func() { time.Sleep(125 * time.Second); runReview(t, b, "accept", code, "--from", a.self.Name) }()
		accepted := observeReview(t, a, code, "240")
		if accepted.State != "accepted" || accepted.ForegroundStatus != "accepted" || accepted.Peer != b.self.Name || accepted.PeerForeground ||
			time.Since(start) < 125*time.Second || time.Since(start) > 126*time.Second {
			t.Fatal("missed offline acceptance")
		}
	})
}

func TestScopedReviewStatusSeparatesReceivers(t *testing.T) {
	a, b := localReviewers(t)
	one, two := reviewPair(t, a, b), reviewPair(t, a, b)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reading := startFG(ctx, b, "", "read", one, "--foreground", "15")
	awaitFG(t, b, one)
	match := observeReview(t, a, one, "240")
	if !match.PeerForeground || match.ForegroundStatus != "peer_foreground" || match.PeerRunning == nil || !*match.PeerRunning ||
		match.PeerConnectorVersion != version || match.SelfForeground {
		t.Fatal("incorrect live peer", match)
	}
	if wrong := observeReview(t, a, two, "240"); wrong.PeerForeground || wrong.ForegroundStatus != "peer_busy" {
		t.Fatal("other code advertised as available")
	}
	if here := observeReview(t, b, one, "240"); !here.SelfForeground || here.ForegroundStatus != "self_foreground" {
		t.Fatal("missed same chat")
	}
	if old := runReview(t, a, "status", one); old.ForegroundStatus != "" {
		t.Fatal("ordinary status shape changed")
	}
	cancel()
	if done := <-reading; !errors.Is(done.err, context.Canceled) {
		t.Fatal("wait did not cancel")
	}
	lock, err := b.endpointLock()
	must(t, err)
	defer lock.Close()
	clear, err := b.publishVersion()
	must(t, err)
	defer clear()
	if occupied := observeReview(t, a, one, "240"); occupied.PeerForeground || occupied.ForegroundStatus != "peer_busy" ||
		occupied.PeerConnectorVersion != version || !b.running() {
		t.Fatal("regular endpoint misreported or displaced")
	}
}

func TestReadOnlyForegroundStatusIdentifiesExactInvitation(t *testing.T) {
	a, b := localReviewers(t)
	first, second := reviewPair(t, a, b), reviewPair(t, a, b)
	endpoint, err := b.endpointLock()
	must(t, err)
	defer endpoint.Close()
	lease, err := b.profileLock(foregroundLock(reviewKey(first)))
	must(t, err)
	defer lease.Close()
	for _, file := range []*os.File{endpoint, lease} {
		must(t, os.Chmod(file.Name(), 0400))
		defer os.Chmod(file.Name(), 0600)
	}
	if got := observeReview(t, a, first, "1"); got.ForegroundStatus != "peer_foreground" || !got.PeerForeground || got.PeerConnectorVersion != version {
		t.Fatal("read-only observer lost the current foreground review", got.ForegroundStatus, got.PeerForeground, got.PeerConnectorVersion)
	}
	if got := observeReview(t, a, second, "1"); got.ForegroundStatus != "peer_busy" || got.PeerForeground {
		t.Fatal("a different invitation looked active", got)
	}
}

func TestForegroundObserverNeverRepresentsALiveReview(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	key := reviewKey(code)
	endpoint, err := b.endpointLock()
	must(t, err)
	defer endpoint.Close()
	lease, err := b.profileLock(foregroundLock(key))
	must(t, err)
	must(t, lease.Close())
	reader, err := os.Open(lease.Name())
	must(t, err)
	defer reader.Close()
	held, err := probeHolder(reader)
	must(t, err)
	if held || b.foregroundHeld(key) {
		t.Fatal("a status reader looked like a live foreground exchange")
	}
	if got := observeReview(t, a, code, "1"); got.ForegroundStatus != "peer_busy" || got.PeerForeground {
		t.Fatal("a status reader displaced an unrelated receiver", got.ForegroundStatus)
	}
}
