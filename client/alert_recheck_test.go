package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// Two bound local chats and the real observer. Only the host is simulated.
func TestAlertRecheckAfterUnconfirmed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := readyQuestionChats(t)
		before := readyQuestionCLI(t, "ready")
		b.enter(t)
		b.enableConnections()
		b.setConnection(a.self.Name, "local")
		target, err := detectChat("")
		must(t, err)
		opt, err := b.parseAlerts([]string{"on", "--from", "@builder", "--preview", "text", "--lang", "zh"})
		must(t, err)
		s := b.state
		s.From, s.Pin, s.Lang = opt.From, opt.Pin, opt.Lang
		idx := arrivalIndex{dir: filepath.Join(b.path, "inbox")}
		_, err = idx.scan(time.Now())
		must(t, err)
		s.Scanned = idx.scanned
		save := func() error { return writeJSON(filepath.Join(b.path, alertStateFile), s) }
		must(t, save())
		var cues, probes int
		adapter := chatAdapter{
			result: "queued",
			emit: func(context.Context, string) error {
				cues++
				if cues == 1 {
					return queueError("wait", context.DeadlineExceeded)
				}
				return nil
			},
			recheck: func(context.Context) error {
				probes++
				if probes == 1 {
					return errQueue
				}
				return nil
			},
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- b.observeArrivals(ctx, b.state.ID, opt, target, adapter, &s, &idx, save) }()
		defer func() {
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		}()
		tick := func() { time.Sleep(6 * time.Second); synctest.Wait() }
		synctest.Wait()
		storedAlert(t, b.Profile, a, false)
		tick()
		refresh := func() error { return b.alertCommand(ctx, []string{"refresh"}, nil, io.Discard) }
		if err := refresh(); !errors.Is(err, errPreviewPending) || probes != 0 || cues != 1 {
			t.Fatal("probed before reading", err)
		}
		if got := readReady(t, "ready"); got.Next != "read_preview" || len(readCodexPreview(t).Messages) != 1 {
			t.Fatal("missing original page")
		}
		tick()
		if got := readReady(t, "ready"); got.Next != "check_alerts" || got.PreviewStatus != "read" {
			t.Fatal("offered another question before recovery", got)
		}
		original, active := b.alertState()
		if !active || original.Result != "queue_unconfirmed" || probes != 0 || cues != 1 {
			t.Fatal("a read or timer retried the notice")
		}
		cursor := reviewBytes(t, filepath.Join(b.path, ".alerts-seen.json"))
		entryHost(t, entryA)
		readyQuestionCLI(t, "restore")
		if err := refresh(); !errors.Is(err, errAlreadyAlerting) {
			t.Fatal("other chat could probe", err)
		}
		b.enter(t)
		if err := refresh(); !errors.Is(err, errAlertRecheck) || !b.resumeExact(alertStateFile, original) {
			t.Fatal("a failed probe changed the run", err)
		}
		must(t, refresh())
		tick()
		original.Result = "ready"
		if !b.resumeExact(alertStateFile, original) || !bytes.Equal(cursor, reviewBytes(t, filepath.Join(b.path, ".alerts-seen.json"))) ||
			probes != 2 || cues != 1 || b.resumeValue(alertRecheckFile) != "" {
			t.Fatal("replayed an alert, lost a diagnostic or changed the subscription")
		}
		must(t, refresh())
		entryHost(t, entryA)
		if got := readyQuestionCLI(t, "ready"); got != before {
			t.Fatal("pair changed")
		}
		b.enter(t)
		storedAlert(t, b.Profile, a, false)
		tick()
		next, active := b.alertState()
		if !active || next.Notices != 1 || next.Attempts != 2 || next.Result != "queued" || probes != 2 || cues != 2 ||
			len(readCodexPreview(t).Messages) != 1 || len(readCodexPreview(t).Messages) != 0 {
			t.Fatal("expected exactly one new preview after recovery")
		}
	})
}

func TestAlertRecheckGuard(t *testing.T) {
	for _, change := range []string{"new failure", "no failure", "retry", "pending", "corrupt", "unbound", "changed key", "blocked", "stop", "cancelled", "wrong version", "deferred"} {
		t.Run(change, func(t *testing.T) {
			a, b := readyQuestionChats(t)
			b.enter(t)
			target, err := detectChat("")
			must(t, err)
			s := b.state
			s.From, s.Pin, s.Lang, s.Scanned = a.self.Name, hash(a.card().Key), "en", hash(nil)
			s.Result, s.Attempts, s.LastAttempt = "queue_unconfirmed", 1, s.Started
			s.LastFailure = queueError("wait", context.DeadlineExceeded)
			must(t, b.queuePreviews(&s, []string{storedAlert(t, b.Profile, a, false)}))
			cursor := filepath.Join(b.path, ".alerts-seen.json")
			must(t, writeJSON(cursor, previewCursor{Run: s.ID, Through: 1}))
			var revoke func()
			switch change {
			case "no failure":
				s.LastFailure = nil
			case "retry":
				s.RetryAt = 7
			case "pending":
				must(t, os.Remove(cursor))
			case "corrupt":
				must(t, os.WriteFile(cursor, append(reviewBytes(t, cursor), '{'), 0600))
			case "wrong version":
				s.Version = "0.1.0"
			case "deferred":
				s.Deferred = []string{randomID()}
			case "unbound":
				revoke = func() { must(t, os.Remove(filepath.Join(b.owner, ".chat-"+s.Session+".json"))) }
			case "changed key":
				revoke = func() { must(t, writeJSON(filepath.Join(b.path, "identity.json"), a.self)) }
			case "blocked":
				revoke = func() { must(t, b.policy(s.From, Blocked)) }
			case "stop":
				revoke = func() { must(t, os.Remove(filepath.Join(b.path, alertRequestFile))) }
			case "cancelled":
				revoke = func() { must(t, os.Remove(filepath.Join(b.path, alertRecheckFile))) }
			}
			must(t, writeJSON(filepath.Join(b.path, alertRecheckFile), s.recheckKey()+randomID()))
			if change == "new failure" {
				s.Attempts++
			}
			must(t, writeJSON(filepath.Join(b.path, alertStateFile), s))
			adapter := chatAdapter{recheck: func(context.Context) error {
				if revoke == nil {
					t.Fatal("unexpected probe")
				}
				revoke()
				revoke = nil
				return nil
			}}
			must(t, b.probeUnconfirmed(t.Context(), &s, target, adapter, func() error { t.Fatal("accepted stale probe"); return nil }))
			if s.Result != "queue_unconfirmed" || revoke != nil {
				t.Fatal("skipped an authority check")
			}
		})
	}
}
