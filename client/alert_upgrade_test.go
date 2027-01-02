package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func liveOlderAlerts(t *testing.T, release string) (*resumeFixture, *os.File) {
	t.Helper()
	f := interruptedAlerts(t)
	f.state.Version = release
	f.saveResumeScope(f.state, f.state.ManagedRun)
	must(t, writeJSON(filepath.Join(f.path, connectorFile), release+"/groups-7"))
	must(t, writeJSON(filepath.Join(f.path, alertStateFile), f.state))
	listener, err := f.profileLock(alertLockFile)
	must(t, err)
	t.Cleanup(func() { listener.Close() })
	if !f.liveAlertUpgrade(f.state) || f.resumeReceiver() != "" || f.resumeStatus(f.state) != "" {
		t.Fatal("live upgrade evidence changed ordinary restart authority")
	}
	return f, listener
}

func TestAlertUpgradeRequiresExactRelease(t *testing.T) {
	for _, release := range []string{version, "", "0.43.0", "0.46", "0.46.0-rc1", "0.46.1", "0.47", "0.47.0-rc", "0.47.1", "0.48", "0.48.0-rc", "0.48.1", "0.49", "0.49.0-rc", "0.49.1", "0.50", "0.50.0-rc", "0.50.1", "0.51", "0.51.0-rc", "0.51.1", "0.52", "0.52.0-rc", "0.52.1", "0.53", "0.53.0-rc", "0.53.1", "0.54", "0.54.0-rc", "0.54.1", "0.55", "0.55.0-rc", "0.55.1", "0.56", "0.56.0-rc", "0.56.1", "0.57", "0.57.0-rc", "0.57.1", "0.58", "0.58.0-rc", "0.58.1", "0.59", "0.59.0-rc", "0.59.1", "0.60", "0.60.0-rc", "0.60.1", "0.61", "0.61.0-rc", "0.61.1", "9.0.0"} {
		if (alertState{Version: release}).knownUpgradeVersion() {
			t.Errorf("unexpected upgrade source %q", release)
		}
	}
}

func TestAlertUpgradeOriginalReaderFirst(t *testing.T) {
	dir := t.TempDir()
	name := buildQueueFixture(t, dir)
	t.Setenv("PATH", dir)
	path, err := codexBinary()
	must(t, err)
	if path != filepath.Join(dir, name) {
		t.Fatal("untrusted queue probe")
	}
	for _, release := range []string{"0.44.0", "0.45.0", "0.46.0", "0.47.0", "0.48.0", "0.49.0", "0.50.0", "0.51.0", "0.52.0", "0.53.0", "0.54.0", "0.55.0", "0.56.0", "0.57.0", "0.58.0", "0.59.0", "0.60.0", "0.61.0"} {
		if release == version {
			continue
		}
		t.Run(release, func(t *testing.T) {
			f, listener := liveOlderAlerts(t, release)
			old := storedAlert(t, f.Profile, f.sender, false)
			must(t, f.queuePreviews(&f.state, []string{old}))
			f.state.Scanned = hash([]byte(old))
			f.state.Result, f.state.Attempts, f.state.LastAttempt = "queue_unconfirmed", 1, f.state.Started
			f.state.LastFailure = queueError("wait", context.DeadlineExceeded)
			must(t, writeJSON(filepath.Join(f.path, alertStateFile), f.state))
			if err := f.refresh(t.Context()); !errors.Is(err, errAlertUpgradeMail) || !f.liveAlertUpgrade(f.state) {
				t.Fatal("overrode unread page or stopped older receiver", err)
			}
			if readChatAlerts(t.Context(), io.Discard) == nil || savedRead(t, f, io.Discard) == nil {
				t.Fatal("new version read old preview")
			}
			if _, err := os.Lstat(filepath.Join(f.path, ".alerts-seen.json")); !os.IsNotExist(err) {
				t.Fatal("advanced older cursor")
			}
			// The original client's own authorized read has now completed.
			must(t, writeJSON(filepath.Join(f.path, ".alerts-seen.json"), previewCursor{Run: f.state.ID, Through: 1}))
			target, opt, err := f.prepareAlertUpgrade(t.Context(), f.state)
			must(t, err)
			if opt.Resume != "" || opt.Upgrade == "" || opt.Handoff == nil || !slices.Equal(opt.Handoff.ids, []string{old}) {
				t.Fatal("missing live handoff or unexpected cold resume")
			}
			// An arrival after the snapshot belongs to the next observer.
			fresh := storedAlert(t, f.Profile, f.sender, false)
			must(t, listener.Close())
			must(t, f.receiver.Close())
			f.startReceiver(t)
			opt.ExpectedRun = f.resumeReceiver()
			must(t, writeJSON(filepath.Join(f.path, alertRequestFile), randomID()))
			diagnostic, err := f.verifyAlertUpgrade(opt, target)
			must(t, err)
			if diagnostic == nil || *diagnostic != *f.state.LastFailure {
				t.Fatal("lost queue failure")
			}
			changed := opt
			changed.Names = "on"
			if _, err = f.verifyAlertUpgrade(changed, target); err == nil {
				t.Fatal("changed name visibility")
			}
			idx := arrivalIndex{dir: filepath.Join(f.path, "inbox")}
			must(t, f.resumeArrivals(&idx, opt, target, &alertState{Started: time.Now().UnixMilli()}))
			ids, err := idx.scan(time.Now())
			must(t, err)
			if !slices.Equal(ids, []string{fresh}) {
				t.Fatal("lost arrival or replayed earlier cue")
			}
			must(t, os.Remove(filepath.Join(f.owner, ".chat-"+f.state.Session+".json")))
			if _, err = f.verifyAlertUpgrade(opt, target); err == nil {
				t.Fatal("recreated a cancelled binding")
			}
		})
	}
}

func TestAlertUpgradeRejectsInterruptedOrChangedScope(t *testing.T) {
	for _, scenario := range []string{"listener exit", "receiver exit", "attached", "different session", "blocked", "different contact", "missing scope", "missing marker", "mixed versions", "unknown version", "off", "corrupt cursor", "deferred", "retry", "missing failure"} {
		t.Run(scenario, func(t *testing.T) {
			f, listener := liveOlderAlerts(t, "0.45.0")
			t.Setenv("PATH", t.TempDir())
			switch scenario {
			case "listener exit":
				must(t, listener.Close())
			case "receiver exit":
				must(t, f.receiver.Close())
			case "attached":
				must(t, f.managed.Close())
			case "different session":
				entryHost(t, entryB)
			case "blocked":
				must(t, f.policy(f.sender.self.Name, Blocked))
			case "different contact":
				must(t, writeJSON(f.file("contacts", "linux"), Contact{cloudCard(t, "linux"), Free}))
			case "missing scope":
				must(t, os.Remove(filepath.Join(f.path, alertResumeFile)))
			case "missing marker":
				must(t, os.Remove(filepath.Join(f.path, readyFile)))
			case "mixed versions":
				must(t, writeJSON(filepath.Join(f.path, connectorFile), "0.44.0/groups-7"))
			case "unknown version":
				f.state.Version = "9.0.0"
				f.saveResumeScope(f.state, f.state.ManagedRun)
				must(t, writeJSON(filepath.Join(f.path, connectorFile), "9.0.0/groups-7"))
			case "off":
				must(t, os.Remove(filepath.Join(f.path, alertRequestFile)))
			case "corrupt cursor":
				must(t, os.WriteFile(filepath.Join(f.path, ".alerts-seen.json"), []byte("{"), 0600))
			case "deferred":
				f.state.Deferred = []string{randomID()}
			case "retry":
				f.state.RetryAt = time.Now().Add(time.Minute).UnixMilli()
			case "missing failure":
				f.state.Result = "queue_unconfirmed"
			}
			must(t, writeJSON(filepath.Join(f.path, alertStateFile), f.state))
			if _, _, err := f.prepareAlertUpgrade(t.Context(), f.state); !errors.Is(err, errAlreadyAlerting) && !errors.Is(err, errAlertUpgradeMail) {
				t.Fatal("unsafe handoff reached host probe", err)
			}
			if !f.resumeExact(alertStateFile, f.state) || f.resumeStatus(f.state) != "" {
				t.Fatal("changed older listener or enabled cold resume")
			}
		})
	}
}

func TestAlertUpgradeHintIsLimitedToLiveOriginalChat(t *testing.T) {
	f, listener := liveOlderAlerts(t, "0.45.0")
	t.Setenv("PATH", t.TempDir())
	check := func(original bool) {
		t.Helper()
		for _, read := range []func(io.Writer) error{currentChat, f.printAlerts, func(o io.Writer) error { return chatReady(t.Context(), f.Profile, o) }} {
			var out bytes.Buffer
			must(t, read(&out))
			var status map[string]any
			must(t, json.Unmarshal(out.Bytes(), &status))
			if status["alerts_active"] == true || status["active"] == true || status["alerts_resume"] != nil || status["preview_status"] != nil {
				t.Fatal("old status looks actionable", out.String())
			}
			if original {
				if status["running_older_listener"] != "0.45.0" {
					t.Fatal("missing live original listener hint", out.String())
				}
				if status["next_action"] != nil && (status["next_action"] != "check_receiver" || status["receiver_notice"] == nil) {
					t.Fatal("bad status advice", out.String())
				}
			} else if status["running_older_listener"] != nil {
				t.Fatal("hint leaked or survived interruption", out.String())
			}
		}
	}
	check(true)
	t.Setenv("CODEX_THREAD_ID", "5d15e691-ef66-4afc-878e-e09e2df6ca9b")
	check(false)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	check(true)
	must(t, listener.Close())
	check(false)
}
