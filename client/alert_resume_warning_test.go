package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestAlertsResumeWarningOnlyInLiveOriginalChat(t *testing.T) {
	target := identityChat(t)
	f := &resumeFixture{Profile: newOwned(t, "desk"), target: target}
	f.startReceiver(t)
	opt, err := f.parseAlerts([]string{"on", "--preview", "off"})
	must(t, err)
	f.runBriefly(t, opt)
	listener, err := f.profileLock(alertLockFile)
	must(t, err)
	defer listener.Close()
	check := func(warn bool) {
		t.Helper()
		for _, read := range []func(io.Writer) error{currentChat, f.printAlerts, func(w io.Writer) error {
			return chatReady(t.Context(), f.Profile, w)
		}} {
			var out bytes.Buffer
			must(t, read(&out))
			var status map[string]any
			must(t, json.Unmarshal(out.Bytes(), &status))
			got, shown := status["alerts_resume_warning"]
			if shown != warn || shown && (got != alertResumeWarning || status["alerts_resume"] != nil ||
				status["active"] != true && status["alerts_active"] != true) {
				t.Fatalf("unexpected recovery warning: %s", out.String())
			}
		}
	}
	check(false)
	scope := filepath.Join(f.path, alertResumeFile)
	must(t, os.Remove(scope))
	// A reader can arrive between status publication and scope publication.
	control, err := f.profileLock(".alerts-control.lock")
	must(t, err)
	defer control.Close()
	check(false)
	if f.liveResumeWarning(f.state, randomID()) != "" || f.liveResumeWarning(f.state, f.state.ID) != alertResumeWarning {
		t.Fatal("startup confirmation did not match the exact listener")
	}
	must(t, control.Close())
	check(true)
	if _, err := os.Lstat(scope); !os.IsNotExist(err) {
		t.Fatal("a status check repaired missing evidence")
	}
	must(t, os.WriteFile(scope, []byte("{"), 0600))
	check(true)
	must(t, writeJSON(scope, f.resumeScope(f.state, randomID())))
	check(true)
	other := chatTarget{Host: target.Host, Session: "22334455-1234-5678-9012-34567890abcd"}
	must(t, other.remember(f.Profile))
	t.Setenv("CLAUDE_CODE_SESSION_ID", other.Session)
	check(false)
	t.Setenv("CLAUDE_CODE_SESSION_ID", target.Session)
	check(true)
	f.saveResumeScope(f.state, f.state.ManagedRun)
	check(false)
	must(t, os.Remove(scope))
	for _, change := range []func(*alertState){
		func(s *alertState) { s.ManagedRun = "" },
		func(s *alertState) { s.ManagedRun = randomID() },
		func(s *alertState) { s.Version = "0.31.0" },
		func(s *alertState) { s.Host, s.Session = "stream", "" },
	} {
		s := f.state
		change(&s)
		must(t, writeJSON(filepath.Join(f.path, alertStateFile), s))
		check(false)
	}
	must(t, writeJSON(filepath.Join(f.path, alertStateFile), f.state))
	must(t, listener.Close())
	check(false)
}

// Fail the actual atomic rename while leaving the live status writable.
// Reading the diagnostic must not consume mail or switch the approved scope.
func TestAlertsResumeWarningKeepsLiveDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := interruptedAlerts(t)
		path := filepath.Join(f.path, alertResumeFile)
		must(t, os.Remove(path))
		must(t, os.Mkdir(path, 0700))
		opt, err := f.parseAlerts(f.state.restartArgs())
		must(t, err)
		id := randomID()
		must(t, writeJSON(filepath.Join(f.path, alertRequestFile), id))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ready, done := make(chan struct{}), make(chan error, 1)
		cues := make(chan string, 2)
		adapter := chatAdapter{result: "queued", emit: func(_ context.Context, cue string) error {
			cues <- cue
			return nil
		}}
		go func() {
			done <- f.observe(ctx, id, opt, f.target, adapter, func() { close(ready) })
		}()
		select {
		case <-ready:
		case err := <-done:
			t.Fatalf("checkpoint failure stopped live delivery: %v", err)
		}
		defer func() {
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		}()
		for _, args := range [][]string{f.state.restartArgs(), {"refresh"}, {"status"}} {
			var out bytes.Buffer
			must(t, f.alertCommand(ctx, args, nil, &out))
			var status map[string]any
			must(t, json.Unmarshal(out.Bytes(), &status))
			if status["active"] != true || status["this_chat"] != true || status["alerts_resume_warning"] != alertResumeWarning ||
				status["alerts_resume"] != nil || status["from"] != f.state.From || status["preview"] != "text" || status["show_aliases"] != false {
				t.Fatal("unexpected live status", status)
			}
		}
		storeCodexArrival(t, f.Profile, f.sender, false)
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if got := readReady(t, "ready"); got.AlertsResumeWarning != alertResumeWarning || got.Next != "read_preview" ||
			got.PreviewStatus != "pending" || got.AlertsResume != "" || !got.AlertsActive {
			t.Fatal("warning hid a pending preview", got)
		}
		if status := previewStatusFields(t, f.Profile); status["next_action"] != "peerfinch alerts read" ||
			status["alerts_resume_warning"] != alertResumeWarning || !f.hasRunID(alertRequestFile, id) {
			t.Fatal("changed the listener or its next action")
		}
		if len(cues) != 1 || len(readCodexPreview(t).Messages) != 1 || len(readCodexPreview(t).Messages) != 0 {
			t.Fatal("lost or repeated a live alert")
		}
	})
}
