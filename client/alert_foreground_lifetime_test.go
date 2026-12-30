package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestForegroundAlertsCannotFollowRestartedReceiver(t *testing.T) {
	for _, mode := range []string{"stream", "next"} {
		t.Run(mode, func(t *testing.T) {
			f := interruptedAlerts(t)
			opt, err := f.parseAlerts([]string{mode, "--from", "@linux", "--preview", "text"})
			must(t, err)
			id := randomID()
			must(t, writeJSON(filepath.Join(f.path, alertRequestFile), id))
			previous := f.resumeValue(alertResumeFile)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			adapter := chatAdapter{emit: func(context.Context, string) error {
				t.Fatal("the old foreground observer exposed a new arrival")
				return nil
			}}
			err = f.observe(ctx, id, opt, chatTarget{}, adapter, func() {
				s, active := f.alertState()
				if !active || s.Host != mode || s.ManagedRun != f.resumeReceiver() || s.Session != "" {
					t.Fatal("foreground observer did not bind to the current receiver")
				}
				// A deliberate stop and start can both finish before the
				// observer's first poll, with the endpoint online again.
				next := randomID()
				must(t, writeJSON(filepath.Join(f.path, startFile), next))
				must(t, writeJSON(filepath.Join(f.path, readyFile), next))
				storedAlert(t, f.Profile, f.sender, false)
				if _, active = f.alertState(); active {
					t.Fatal("old foreground observer still advertised as active")
				}
			})
			if !errors.Is(err, errAlertsStopped) || f.resumeValue(alertResumeFile) != previous {
				t.Fatal("unexpected exit or foreground subscription persisted", err)
			}
		})
	}
}

func TestAlertsResumeDelayedSetupCannotChangeReceivers(t *testing.T) {
	for _, mode := range []string{"on", "stream", "next"} {
		t.Run(mode, func(t *testing.T) {
			f := interruptedAlerts(t)
			opt, err := f.parseAlerts([]string{mode, "--from", "@linux", "--preview", "text"})
			must(t, err)
			id := randomID()
			must(t, writeJSON(filepath.Join(f.path, alertRequestFile), id))
			opt.ExpectedRun = f.resumeReceiver()
			must(t, f.receiver.Close())
			must(t, f.stop(t.Context()))
			f.startReceiver(t)
			if opt.ExpectedRun == "" || f.resumeReceiver() == opt.ExpectedRun {
				t.Fatal("test did not replace the managed receiver")
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if err = f.observe(ctx, id, opt, f.target, chatAdapter{}, cancel); !errors.Is(err, errAlertsStopped) {
				t.Fatal("an interrupted setup attached to a different receiver", err)
			}
			if state, active := f.alertState(); active || state.ID != f.state.ID {
				t.Fatal("old setup could publish after stop")
			}
		})
	}
}
