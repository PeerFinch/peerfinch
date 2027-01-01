package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func interruptedPage(t *testing.T, n int, names string) *resumeFixture {
	t.Helper()
	f := interruptedAlerts(t)
	f.state.Names = names
	f.saveResumeScope(f.state, f.resumeReceiver())
	var ids []string
	for i := range n {
		ids = append(ids, storedAlert(t, f.Profile, f.sender, i%2 == 0))
	}
	must(t, f.queuePreviews(&f.state, ids))
	_, digest, err := inboxIDs(filepath.Join(f.path, "inbox"))
	must(t, err)
	f.state.Scanned = digest
	must(t, writeJSON(filepath.Join(f.path, alertStateFile), f.state))
	must(t, f.receiver.Close())
	f.startReceiver(t)
	if f.resumeStatus(f.state) != "check_saved_mail" {
		t.Fatal("missing interrupted page")
	}
	return f
}

func savedRead(t *testing.T, f *resumeFixture, out io.Writer) error {
	t.Helper()
	return selectAgent(t.Context(), []string{"as", f.self.Name, "alerts", "read", "--saved"}, nil, out)
}

func TestAlertSavedInterruptedPages(t *testing.T) {
	f := interruptedPage(t, alertBacklog+1, "on")
	if err := readChatAlerts(t.Context(), io.Discard); !errors.Is(err, errPreviewUnavailable) {
		t.Fatal("automatic cue read saved mail")
	}
	// Additional mail received while down never joins the interrupted run.
	storedAlert(t, f.Profile, f.sender, false)
	var total int
	for {
		var out bytes.Buffer
		must(t, savedRead(t, f, &out))
		for _, private := range []string{"reply", "task", "file_ref", "check_ref", "review_ref", "never open", testChatID, f.state.ID} {
			if strings.Contains(strings.TrimPrefix(out.String(), `{"source_notice":"`+savedPreviewNotice+`"`), private) {
				t.Fatalf("leaked %q", private)
			}
		}
		var page previewPage
		must(t, json.Unmarshal(out.Bytes(), &page))
		if page.Source != savedPreviewNotice || len(page.Messages) == 0 || len(page.Messages) > 12 {
			t.Fatal("not a display-only page")
		}
		for _, m := range page.Messages {
			if m.From != f.sender.self.Name || m.Text == "" {
				t.Fatal("wrong saved sender")
			}
		}
		total += len(page.Messages)
		if !f.resumeExact(".alerts-seen.json", previewCursor{Run: f.state.ID, Through: int64(total)}) ||
			!f.resumeExact(alertStateFile, f.state) || f.alertRunning() {
			t.Fatal("advanced beyond this page or started a listener")
		}
		if !page.More {
			break
		}
		if f.resumeStatus(f.state) != "check_saved_mail" {
			t.Fatal("skipped another page")
		}
	}
	if total != alertBacklog+1 || f.resumeStatus(f.state) != "available" || savedRead(t, f, io.Discard) == nil {
		t.Fatal("replayed, dropped, or included unrelated mail")
	}
	_, opt, err := f.resumePlan(f.state)
	must(t, err)
	f.runBriefly(t, opt)
	if f.state.From != "linux" || f.state.Names != "on" || f.state.Lang != "zh" || f.state.Arrivals != 0 {
		t.Fatal("resumed outside original scope")
	}
}

func TestAlertSavedCommit(t *testing.T) {
	f := interruptedPage(t, 2, "off")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for _, scenario := range []string{"short", "error", "cancel", "another reader"} {
		out := replyWriter(func(data []byte) (int, error) {
			if f.alertRunning() || !f.resumeExact(alertStateFile, f.state) {
				t.Fatal("reader impersonated live listener")
			}
			switch scenario {
			case "short":
				return len(data) - 1, nil
			case "error":
				return len(data), io.ErrClosedPipe
			case "cancel":
				cancel()
			case "another reader":
				if savedRead(t, f, io.Discard) == nil {
					t.Fatal("two readers received one page")
				}
				if strings.Contains(string(data), f.sender.self.Name) || bytes.Contains(data, []byte("display_name")) ||
					!bytes.Contains(data, []byte("dangerous-name.exe")) {
					t.Fatal("changed name visibility or lost filename")
				}
			}
			return len(data), nil
		})
		if scenario == "another reader" {
			must(t, savedRead(t, f, out))
			if f.resumeStatus(f.state) != "available" {
				t.Fatal("complete output not recorded")
			}
			return
		}
		if err := f.alertCommand(ctx, []string{"read", "--saved"}, nil, out); err == nil || f.resumeStatus(f.state) != "check_saved_mail" {
			t.Fatal("committed an incomplete or cancelled page", err)
		}
	}
}

func TestAlertSavedRefusesUnverifiedScope(t *testing.T) {
	for _, scenario := range []string{"other chat", "ambiguous", "old version", "active", "off", "stop", "blocked", "changed contact", "lost tail", "incomplete scan", "deferred", "cursor", "missing checkpoint", "wake", "changed filter", "wrong id"} {
		t.Run(scenario, func(t *testing.T) {
			f := interruptedPage(t, 1, "on")
			switch scenario {
			case "other chat":
				entryHost(t, entryB)
			case "ambiguous":
				t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
			case "old version":
				f.state.Version = "0.44.0"
				f.saveResumeScope(f.state, f.resumeReceiver())
			case "active":
				lock, err := f.profileLock(alertLockFile)
				must(t, err)
				defer lock.Close()
			case "off":
				must(t, f.stopAlerts(t.Context()))
			case "stop":
				must(t, f.managed.Close())
			case "blocked":
				must(t, f.policy("linux", Blocked))
			case "changed contact":
				must(t, writeJSON(f.file("contacts", "linux"), Contact{cloudCard(t, "linux"), Free}))
			case "lost tail":
				f.state.Arrivals++
			case "incomplete scan":
				f.state.Scanned = ""
			case "deferred":
				f.state.Deferred = []string{randomID()}
			case "cursor":
				must(t, os.WriteFile(filepath.Join(f.path, ".alerts-seen.json"), []byte("{"), 0600))
			case "missing checkpoint":
				must(t, os.Remove(filepath.Join(f.path, alertResumeFile)))
			case "wake":
				must(t, writeJSON(f.file("", "wake"), wakeBinding{}))
			case "changed filter":
				f.state.From, f.state.Pin = "", ""
			case "wrong id":
				f.state.Recent[0] = "../identity"
			}
			must(t, writeJSON(filepath.Join(f.path, alertStateFile), f.state))
			var out bytes.Buffer
			if err := savedRead(t, f, &out); err == nil || out.Len() != 0 || !f.resumeExact(alertStateFile, f.state) {
				t.Fatal("read or changed an unauthorized page", err)
			}
			if _, err := os.Stat(filepath.Join(f.path, ".alerts-seen.json")); scenario != "cursor" && !os.IsNotExist(err) {
				t.Fatal("unexpected cursor write")
			}
		})
	}
}

func TestAlertSavedRejectsDamagedIDPage(t *testing.T) {
	f := interruptedPage(t, alertBacklog+1, "on")
	path := f.previewFile(f.state.ID, 0)
	data := reviewBytes(t, path)
	var ids []string
	must(t, json.Unmarshal(data, &ids))
	for _, corrupt := range []string{"extra JSON", "duplicate", "tail overlap"} {
		switch corrupt {
		case "extra JSON":
			must(t, os.WriteFile(path, append(data, '{', '}'), 0600))
		case "duplicate":
			ids[0] = ids[1]
			must(t, writeJSON(path, ids))
		case "tail overlap":
			ids[0] = f.state.Recent[0]
			must(t, writeJSON(path, ids))
		}
		var out bytes.Buffer
		if err := savedRead(t, f, &out); err == nil || out.Len() != 0 {
			t.Fatal("displayed an invalid queue", corrupt)
		}
		if _, err := os.Stat(filepath.Join(f.path, ".alerts-seen.json")); !os.IsNotExist(err) {
			t.Fatal("advanced past an invalid page")
		}
	}
}

func TestAlertSavedFiltersDeletedAndRevoked(t *testing.T) {
	f := interruptedPage(t, 1, "on")
	peer := newOwned(t, "trusted")
	f.state.From, f.state.Pin = "", ""
	f.saveResumeScope(f.state, f.resumeReceiver())
	deleted := storedAlert(t, f.Profile, peer, false)
	allowed := storedAlert(t, f.Profile, peer, false)
	must(t, f.queuePreviews(&f.state, []string{deleted, allowed}))
	_, digest, err := inboxIDs(filepath.Join(f.path, "inbox"))
	must(t, err)
	f.state.Scanned = digest
	must(t, writeJSON(filepath.Join(f.path, alertStateFile), f.state))
	must(t, os.Remove(f.file("inbox", deleted)))
	must(t, f.policy(f.sender.self.Name, Blocked))
	var out bytes.Buffer
	must(t, savedRead(t, f, &out))
	var page previewPage
	must(t, json.Unmarshal(out.Bytes(), &page))
	if len(page.Messages) != 1 || page.Messages[0].From != peer.self.Name || page.More || f.resumeStatus(f.state) != "available" {
		t.Fatal("included deleted or revoked mail, or skipped the remaining preview")
	}
}
