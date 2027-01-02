package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

type resumeFixture struct {
	*Profile
	sender   *Profile
	receiver *os.File
	managed  *os.File
	target   chatTarget
	state    alertState
}

func interruptedAlerts(t *testing.T) *resumeFixture {
	t.Helper()
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	p := newOwned(t, "desk")
	sender, err := initProfile(t.TempDir(), "linux")
	must(t, err)
	must(t, p.add(sender.card()))
	target, err := detectChat("")
	must(t, err)
	f := &resumeFixture{Profile: p, sender: sender, target: target}
	f.startReceiver(t)
	opt, err := p.parseAlerts([]string{"on", "--from", "@linux", "--lang", "zh", "--preview", "text", "--names", "off"})
	must(t, err)
	f.runBriefly(t, opt)
	if f.resumeStatus(f.state) != "available" {
		t.Fatal("missing explicit recovery path")
	}
	return f
}

func (f *resumeFixture) startReceiver(t *testing.T) {
	t.Helper()
	id := randomID()
	f.carryInterruptedScope(id)
	must(t, writeJSON(filepath.Join(f.path, startFile), id))
	lk, err := f.endpointLock()
	must(t, err)
	t.Cleanup(func() { _ = lk.Close() })
	f.receiver = lk
	if f.managed != nil {
		_ = f.managed.Close()
	}
	managed, err := f.profileLock(managedLockFile)
	must(t, err)
	f.managed = managed
	t.Cleanup(func() { _ = managed.Close() })
	clear, err := f.publishReady(id)
	must(t, err)
	t.Cleanup(clear)
}

func (f *resumeFixture) runBriefly(t *testing.T, opt alertOptions) {
	t.Helper()
	id := randomID()
	if opt.Resume != "" {
		must(t, f.beginResume(f.state, id))
	} else {
		must(t, writeJSON(filepath.Join(f.path, alertRequestFile), id))
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := func() {
		s, active := f.alertState()
		if !active || s.ID != id || !f.resumeRecorded(s, id) {
			t.Error("listener acknowledged before saving its recovery scope")
		}
		cancel()
	}
	if err := f.observe(ctx, id, opt, f.target, chatAdapter{}, ready); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var active bool
	f.state, active = f.alertState()
	if active || f.state.ID != id {
		t.Fatal("unexpected listener state")
	}
}

func TestAlertsResumeScopeAndFreshBaseline(t *testing.T) {
	f := interruptedAlerts(t)
	old := f.state
	must(t, f.receiver.Close())
	if got := readReady(t, "ready"); got.Next != "start_receiver" || got.AlertsResume != "" {
		t.Fatal(got)
	}
	if err := f.alertCommand(t.Context(), []string{"resume"}, nil, io.Discard); !errors.Is(err, errAlertResume) || f.running() {
		t.Fatal("started an offline receiver", err)
	}
	f.startReceiver(t)
	storedAlert(t, f.Profile, f.sender, false)
	if got := readReady(t, "ready"); got.Next != "check_alerts" || got.AlertsResume != "available" || got.AlertsActive || got.AlertFrom != "" {
		t.Fatal(got)
	}
	if got := previewStatusFields(t, f.Profile); got["alerts_resume"] != "available" || got["active"] != false {
		t.Fatal(got)
	}
	for _, args := range [][]string{{"refresh"}, {"resume", "--names", "on"}, {"resume", "--from", "@other"}, {"resume", "--preview", "off"}} {
		if err := f.alertCommand(t.Context(), args, nil, io.Discard); err == nil {
			t.Fatal("accepted alternate settings")
		}
	}
	if !f.hasRunID(alertRequestFile, old.ID) {
		t.Fatal("status or rejected command changed the run")
	}
	opt, err := f.resumeOptions(old, f.target)
	must(t, err)
	f.runBriefly(t, opt)
	s := f.state
	if s.ID == old.ID || s.Session != old.Session || s.Host != "codex" || s.Lang != "zh" || s.Names != "off" || s.Preview != "text" || s.From != "linux" || s.Pin != hash(f.sender.card().Key) || s.Arrivals != 0 || s.Scanned == old.Scanned {
		t.Fatal("replayed mail or changed the subscription")
	}
	if _, err = os.Lstat(filepath.Join(f.path, ".alerts-seen.json")); !os.IsNotExist(err) {
		t.Fatal("recovery advanced the cursor")
	}
}

func TestAlertsResumeRequiresOriginalAuthority(t *testing.T) {
	cases := map[string]func(*testing.T, *resumeFixture){
		"off": func(t *testing.T, f *resumeFixture) { must(t, f.stopAlerts(t.Context())) },
		"stop": func(t *testing.T, f *resumeFixture) {
			must(t, f.receiver.Close())
			must(t, f.stop(t.Context()))
			f.startReceiver(t)
		},
		"clean exit": func(t *testing.T, f *resumeFixture) {
			must(t, f.receiver.Close())
			must(t, os.Remove(filepath.Join(f.path, readyFile)))
			f.startReceiver(t)
		},
		"legacy receiver": func(t *testing.T, f *resumeFixture) {
			must(t, writeJSON(filepath.Join(f.path, connectorFile), "0.31.0/groups-7"))
		},
		"legacy listener": func(t *testing.T, f *resumeFixture) { must(t, os.Remove(filepath.Join(f.path, alertResumeFile))) },
		"new request": func(t *testing.T, f *resumeFixture) {
			must(t, writeJSON(filepath.Join(f.path, alertRequestFile), randomID()))
		},
		"different thread": func(t *testing.T, f *resumeFixture) {
			t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
		},
		"multiple hosts": func(t *testing.T, f *resumeFixture) { t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID) },
		"unbound": func(t *testing.T, f *resumeFixture) {
			must(t, os.Remove(filepath.Join(f.owner, ".chat-"+f.target.digest()+".json")))
		},
		"conflict": func(t *testing.T, f *resumeFixture) {
			must(t, writeJSON(filepath.Join(f.owner, ".chat-"+f.target.digest()+identitySuffix+".json"), localActor(f.sender.card())))
		},
		"new key": func(t *testing.T, f *resumeFixture) {
			must(t, writeJSON(f.file("contacts", "linux"), Contact{cloudCard(t, "linux"), Free}))
		},
		"blocked": func(t *testing.T, f *resumeFixture) { must(t, f.policy("linux", Blocked)) },
		"wake":    func(t *testing.T, f *resumeFixture) { must(t, writeJSON(f.file("", "wake"), wakeBinding{})) },
		"scope removed": func(t *testing.T, f *resumeFixture) {
			f.state.From, f.state.Pin = "", ""
			must(t, writeJSON(filepath.Join(f.path, alertStateFile), f.state))
		},
		"active": func(t *testing.T, f *resumeFixture) {
			lk, err := f.profileLock(alertLockFile)
			must(t, err)
			t.Cleanup(func() { lk.Close() })
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := interruptedAlerts(t)
			change(t, f)
			s, _ := f.alertState()
			if state := f.resumeStatus(s); state != "" {
				t.Fatal(state)
			}
			request := f.resumeValue(alertRequestFile)
			if err := f.alertCommand(t.Context(), []string{"resume"}, nil, io.Discard); !errors.Is(err, errAlertResume) || f.resumeValue(alertRequestFile) != request {
				t.Fatal("changed subscription", err)
			}
		})
	}
}

func TestAlertsResumeProtectsPendingOrInvalidPreview(t *testing.T) {
	for _, kind := range []string{"pending", "lost tail", "broken cursor", "deferred", "missing page", "invalid scan"} {
		t.Run(kind, func(t *testing.T) {
			f := interruptedAlerts(t)
			switch kind {
			case "pending":
				must(t, f.queuePreviews(&f.state, []string{storedAlert(t, f.Profile, f.sender, false)}))
			case "lost tail":
				f.state.Arrivals = 1
			case "broken cursor":
				must(t, os.WriteFile(filepath.Join(f.path, ".alerts-seen.json"), []byte("{"), 0600))
			case "deferred":
				f.state.Deferred = []string{randomID()}
			case "missing page":
				f.state.Paged, f.state.Arrivals = true, alertBacklog
			case "invalid scan":
				f.state.Scanned = ""
			}
			path := filepath.Join(f.path, alertStateFile)
			must(t, writeJSON(path, f.state))
			before, err := os.ReadFile(path)
			must(t, err)
			got := readReady(t, "ready")
			if got.AlertsResume != "check_saved_mail" || got.Next != "check_alerts" {
				t.Fatal(got)
			}
			if err = f.alertCommand(t.Context(), []string{"resume"}, nil, io.Discard); !errors.Is(err, errAlertResumeMail) {
				t.Fatal(err)
			}
			after, err := os.ReadFile(path)
			must(t, err)
			if string(before) != string(after) || !f.hasRunID(alertRequestFile, f.state.ID) {
				t.Fatal("lost old queue")
			}
		})
	}
}

func TestAlertsResumeRechecksAtChildStartup(t *testing.T) {
	f := interruptedAlerts(t)
	opt, err := f.resumeOptions(f.state, f.target)
	must(t, err)
	id := randomID()
	must(t, f.beginResume(f.state, id))
	must(t, f.verifyResume(id, opt, f.target))
	altered := opt
	altered.Names = "on"
	if err = f.verifyResume(id, altered, f.target); err == nil {
		t.Fatal("accepted changed settings")
	}
	must(t, f.policy("linux", Blocked))
	if err = f.verifyResume(id, opt, f.target); err == nil {
		t.Fatal("accepted revoked contact")
	}
}

func TestAlertsResumeNoticeOnlyAndCompletedPage(t *testing.T) {
	f := interruptedAlerts(t)
	must(t, f.queuePreviews(&f.state, []string{storedAlert(t, f.Profile, f.sender, false)}))
	must(t, writeJSON(filepath.Join(f.path, alertStateFile), f.state))
	path := filepath.Join(f.path, ".alerts-seen.json")
	must(t, writeJSON(path, previewCursor{Run: f.state.ID, Through: f.state.Arrivals}))
	if f.resumeStatus(f.state) != "available" {
		t.Fatal("already collected preview blocked resume")
	}
	data, err := os.ReadFile(path)
	must(t, err)
	must(t, os.WriteFile(path, append(data, '{'), 0600))
	if f.resumeStatus(f.state) != "check_saved_mail" {
		t.Fatal("accepted a damaged cursor")
	}
	opt, err := f.parseAlerts([]string{"on", "--names", "on", "--preview", "off", "--lang", "en"})
	must(t, err)
	f.runBriefly(t, opt)
	_, restored, err := f.resumePlan(f.state)
	must(t, err)
	if restored.From != "" || restored.Pin != "" || restored.Names != "on" || restored.Preview != "off" || restored.Lang != "en" {
		t.Fatal("notice-only settings changed")
	}
	f.runBriefly(t, restored)
	if f.state.Preview != "off" {
		t.Fatal("enabled previews for a notice-only listener")
	}
}

func TestAlertsResumeRejectsForegroundAfterCrash(t *testing.T) {
	f := interruptedAlerts(t)
	must(t, f.managed.Close())
	must(t, f.receiver.Close())
	// MCP may take the standard endpoint lock and publish its version
	// before a managed restart. Crash markers alone are insufficient.
	attached, err := f.endpointLock()
	must(t, err)
	defer attached.Close()
	defer f.markVersion()()
	if got := readReady(t, "ready"); !got.EndpointRunning || got.AlertsResume != "" {
		t.Fatal(got)
	}
	if err := f.alertCommand(t.Context(), []string{"resume"}, nil, io.Discard); !errors.Is(err, errAlertResume) {
		t.Fatal("resumed on an attached receiver", err)
	}
	// Two readers of the abandoned marker must not prove liveness.
	probe, err := os.Open(filepath.Join(f.path, managedLockFile))
	must(t, err)
	defer probe.Close()
	if exclusiveHolder(probe) || f.liveManagedRun(f.resumeReceiver()) {
		t.Fatal("an overlapping read made a crashed receiver look live")
	}
}

func TestAlertsResumeAfterTemporarySend(t *testing.T) {
	for _, action := range []string{"interrupted", "stop", "off", "missing version", "legacy version", "missing record"} {
		t.Run(action, func(t *testing.T) {
			f := interruptedAlerts(t)
			must(t, f.managed.Close())
			must(t, f.receiver.Close())
			switch action {
			case "stop":
				must(t, f.stop(t.Context()))
			case "off":
				must(t, f.stopAlerts(t.Context()))
			case "missing version":
				must(t, os.Remove(filepath.Join(f.path, connectorFile)))
			case "legacy version":
				must(t, writeJSON(filepath.Join(f.path, connectorFile), "other-version"))
			case "missing record":
				must(t, os.Remove(filepath.Join(f.path, alertResumeFile)))
			}
			for range 2 {
				attached, err := f.endpointLock()
				must(t, err)
				cleanup := f.markVersion()
				if f.connectorVersion() != version || f.resumeStatus(f.state) != "" {
					t.Fatal("temporary endpoint must identify its version but never authorize resume")
				}
				cleanup()
				must(t, attached.Close())
				if f.running() || f.connectorVersion() != "" || f.alertRunning() {
					t.Fatal("temporary send left a receiver or listener")
				}
			}
			f.startReceiver(t)
			want := ""
			if action == "interrupted" {
				want = "available"
			}
			if got := f.resumeStatus(f.state); got != want || f.alertRunning() {
				t.Fatalf("manual resume status %q, want %q without starting alerts", got, want)
			}
		})
	}
}

func TestAlertsResumeInterruptedWhileStarting(t *testing.T) {
	f := interruptedAlerts(t)
	old := f.state
	_, opt, err := f.resumePlan(old)
	must(t, err)
	for i := 0; i < 3; i++ {
		previous := f.resumeValue(alertRequestFile)
		id := randomID()
		// Lost power after preparing a new attempt but before its new request.
		must(t, writeJSON(filepath.Join(f.path, alertResumeAttempt), resumeAttempt{old.ID, previous, id}))
		if f.resumeStatus(old) != "available" || f.verifyResume(id, opt, f.target) == nil {
			t.Fatal("accepted an unpublished request or forgot the earlier one")
		}
		must(t, f.beginResume(old, id))
		must(t, f.verifyResume(id, opt, f.target))
		if previous != old.ID && f.verifyResume(previous, opt, f.target) == nil {
			t.Fatal("old child could take over")
		}
		// Lost power while the replacement child was checking its host.
		must(t, f.receiver.Close())
		f.startReceiver(t)
		if f.resumeStatus(old) != "available" {
			t.Fatal("forgot interrupted request")
		}
	}
	must(t, f.stopAlerts(t.Context()))
	if f.resumeStatus(old) != "" || f.beginResume(old, randomID()) == nil {
		t.Fatal("a pending journal overrode off")
	}
}

func TestAlertsResumeAttemptIsInertWithoutMatchingRequest(t *testing.T) {
	for _, scenario := range []string{"unrelated", "damaged", "missing", "stopped", "tampered run"} {
		t.Run(scenario, func(t *testing.T) {
			f := interruptedAlerts(t)
			id := randomID()
			must(t, f.beginResume(f.state, id))
			path := filepath.Join(f.path, alertResumeAttempt)
			switch scenario {
			case "unrelated":
				must(t, writeJSON(filepath.Join(f.path, alertRequestFile), randomID()))
			case "damaged":
				must(t, os.WriteFile(path, []byte("{"), 0600))
			case "missing":
				must(t, os.Remove(path))
			case "stopped":
				must(t, f.receiver.Close())
				must(t, f.stop(t.Context()))
				f.startReceiver(t)
			case "tampered run":
				f.state.ManagedRun = randomID()
				must(t, writeJSON(filepath.Join(f.path, alertStateFile), f.state))
			}
			if f.resumeStatus(f.state) != "" || f.beginResume(f.state, randomID()) == nil {
				t.Fatal("invalid attempt restored")
			}
		})
	}
}

func TestInterruptedAlertStatusWithAnotherReader(t *testing.T) {
	f := interruptedAlerts(t)
	path := filepath.Join(f.path, alertLockFile)
	reader, err := os.Open(path)
	must(t, err)
	defer reader.Close()
	held, err := probeHolder(reader)
	must(t, err)
	if held {
		t.Fatal("unexpected live listener")
	}
	check := func() {
		t.Helper()
		if got := readReady(t, "ready"); got.AlertsActive || got.AlertsResume != "available" || got.Next != "check_alerts" {
			t.Errorf("another reader hid an interrupted listener: %+v", got)
		}
		if got := previewStatusFields(t, f.Profile); got["active"] != false || got["alerts_resume"] != "available" {
			t.Errorf("inconsistent alert status: %v", got)
		}
	}
	check()
	// Status can share the existing reader's lock. Starting a replacement
	// still requires exclusive, writable access.
	if _, _, err = f.resumePlan(f.state); !errors.Is(err, errAlertResume) {
		t.Fatal("actual resume skipped the exclusive check", err)
	}
	must(t, reader.Close())
	must(t, os.Chmod(path, 0400))
	defer os.Chmod(path, 0600)
	check()
	if !f.hasRunID(alertRequestFile, f.state.ID) || f.alertRunning() {
		t.Fatal("a status read changed the interrupted subscription")
	}
	must(t, f.stopAlerts(t.Context()))
	if got := readReady(t, "ready"); got.AlertsActive || got.AlertsResume != "" {
		t.Fatal("explicitly disabled alerts became resumable", got)
	}
}

func TestInterruptedAlertStatusRequiresExistingLock(t *testing.T) {
	f := interruptedAlerts(t)
	path := filepath.Join(f.path, alertLockFile)
	must(t, os.Remove(path))
	if got := readReady(t, "ready"); got.AlertsActive || got.AlertsResume != "" {
		t.Fatal("missing listener lock offered recovery", got)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("status created a listener lock", err)
	}
}

// An active status can outlive its writer or appear before the recovery
// scope is committed. The parent needs both this child's acknowledgment
// and its exact live status before it can report a successful startup.
func TestAlertsResumeStartupWaitsForCheckpoint(t *testing.T) {
	for _, scenario := range []string{"saved", "write failure", "temporary read failure", "interrupted", "stopped", "cancelled", "timeout"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := interruptedAlerts(t)
				lock, err := f.profileLock(alertLockFile)
				must(t, err)
				defer lock.Close()
				must(t, os.Remove(filepath.Join(f.path, alertResumeFile)))
				if _, active := f.alertState(); !active {
					t.Fatal("listener should already look active")
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				ack, done := make(alertStartupAck, 1), make(chan struct{})
				result := make(chan error, 1)
				go func() {
					result <- f.waitAlertStartup(ctx, f.state.ID, alertOptions{ExpectedRun: f.state.ManagedRun}, f.target, ack, done)
				}()
				pending := func() {
					t.Helper()
					time.Sleep(200 * time.Millisecond)
					synctest.Wait()
					select {
					case err := <-result:
						t.Fatalf("startup finished without matching confirmation: %v", err)
					default:
					}
				}
				pending()
				send := func() {
					_, err := ack.Write([]byte{1})
					must(t, err)
				}
				switch scenario {
				case "interrupted":
					close(done)
				case "stopped":
					must(t, os.Remove(filepath.Join(f.path, startFile)))
					send()
					pending()
					close(done)
				case "cancelled":
					cancel()
				case "timeout":
					time.Sleep(11 * time.Second)
				default:
					if scenario != "write failure" {
						f.saveResumeScope(f.state, f.state.ManagedRun)
					}
					status := filepath.Join(f.path, alertStateFile)
					if scenario == "temporary read failure" {
						must(t, os.Remove(status))
					}
					send()
					if scenario == "temporary read failure" {
						pending()
						must(t, writeJSON(status, f.state))
					}
					must(t, <-result)
					must(t, lock.Close())
					want := "available"
					if scenario == "write failure" {
						want = ""
					}
					if got := f.resumeStatus(f.state); got != want {
						t.Fatalf("recovery status %q, want %q", got, want)
					}
					return
				}
				if err := <-result; err == nil {
					t.Fatal("unconfirmed listener reported success")
				}
			})
		})
	}
}
