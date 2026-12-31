package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func verifyBackgroundState(t *testing.T, running, background bool) {
	t.Helper()
	for _, view := range [][]string{{"ready"}, {"as", "author", "status"}, {"as", "author", "ready"}} {
		var out bytes.Buffer
		must(t, selectAgent(t.Context(), view, nil, &out))
		var row map[string]any
		must(t, json.Unmarshal(out.Bytes(), &row))
		if row["endpoint_running"] != running || row["background_verified"] != background {
			t.Fatalf("unexpected %v state: %s", view, out.String())
		}
	}
	current := currentFields(t)
	if current["endpoint_running"] != running || current["background_verified"] != background {
		t.Fatal("unexpected current state", current)
	}
}

func TestStartDoesNotAdoptForegroundReceiver(t *testing.T) {
	for _, kind := range []string{"listen", "temporary_wait"} {
		t.Run(kind, func(t *testing.T) {
			identityChat(t)
			p, err := joinChat(t.Context(), "author", "", "", true)
			must(t, err)
			// A crash may leave matching run IDs. Neither those nor the
			// version published by the next foreground receiver prove ownership.
			old := randomID()
			for _, name := range []string{startFile, readyFile} {
				must(t, writeJSON(filepath.Join(p.path, name), old))
			}
			var owned chan struct{}
			if kind == "temporary_wait" {
				owned = make(chan struct{}) // same lifecycle as cliSendResult
			}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				_ = p.runEndpoint(ctx, routeConfig{local: true}, false, owned)
			}()
			stop := func() { cancel(); <-done }
			defer stop()
			deadline := time.Now().Add(3 * time.Second)
			for p.resumeReceiver() != old {
				if time.Now().After(deadline) {
					t.Fatal("foreground receiver did not publish its version")
				}
				time.Sleep(time.Millisecond)
			}
			verifyBackgroundState(t, true, false)
			var out bytes.Buffer
			err = selectAgent(t.Context(), []string{"as", "author", "start"}, nil, &out)
			if err == nil || out.Len() != 0 || !strings.Contains(err.Error(), "background") {
				t.Fatal("start must explain that background receiving was not started", err)
			}
			if !p.running() || p.resumeReceiver() != old {
				t.Fatal("changed the existing receiver")
			}
			stop()
			verifyBackgroundState(t, false, false)
			if got := readReady(t, "ready"); got.EndpointRunning || got.Self != "author" || !got.ThisChat {
				t.Fatal("start took over or changed this chat's identity")
			}
		})
	}
}

func TestStartKeepsManagedReceiverAndRespectsConcurrentChange(t *testing.T) {
	target := identityChat(t)
	p := newOwned(t, "author")
	must(t, target.remember(p))
	f := &resumeFixture{Profile: p}
	f.startReceiver(t)
	run := p.resumeReceiver()
	verifyBackgroundState(t, true, true)
	must(t, p.start(t.Context()))
	lock, err := p.profileLock(".start.lock")
	must(t, err)
	// A concurrent start/stop owns the control lock. Do not advise
	// stopping that process or queue a delayed start behind it.
	err = p.start(t.Context())
	must(t, lock.Close())
	if err == nil || !strings.Contains(err.Error(), "in progress") {
		t.Fatal("expected a concurrent change notice", err)
	}
	must(t, p.start(t.Context()))
	if !p.liveManagedRun(run) || !p.running() {
		t.Fatal("replaced or stopped the original managed receiver")
	}
}
