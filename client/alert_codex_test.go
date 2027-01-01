package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestCodexAlertRegisteredUpdate(t *testing.T) {
	root := t.TempDir()
	name := "codex"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	makeCLI := func(dir, data string) string {
		path := filepath.Join(root, dir, name)
		must(t, os.MkdirAll(filepath.Dir(path), 0700))
		must(t, os.WriteFile(path, []byte(data), 0700))
		return path
	}
	old, other := makeCLI("old", "old"), makeCLI("other", "old")
	t.Setenv("PATH", filepath.Dir(old)+string(os.PathListSeparator)+filepath.Dir(other))
	registered := old
	resolve := codexResolver(old, func() string { return registered })
	must(t, os.Remove(old))
	registered = ""
	if path, err := resolve(); !errors.Is(err, os.ErrNotExist) || path != "" {
		t.Fatal("switched Store installation to unrelated PATH executable")
	}
	registered = makeCLI("next", "new build")
	if path, err := resolve(); err != nil || path != registered {
		t.Fatal("new registered app not found outside old PATH")
	}
}

func TestCodexAlertRejectChangedCopy(t *testing.T) {
	root := t.TempDir()
	name := "codex"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	old, other := filepath.Join(root, name), filepath.Join(root, "other", name)
	must(t, os.Mkdir(filepath.Dir(other), 0700))
	for _, path := range []string{old, other} {
		must(t, os.WriteFile(path, []byte("old"), 0700))
	}
	t.Setenv("PATH", filepath.Dir(old)+string(os.PathListSeparator)+filepath.Dir(other))
	resolve := codexResolver(old, func() string { return "" })
	must(t, os.Remove(old))
	must(t, os.WriteFile(other, []byte("new"), 0700))
	if path, err := resolve(); err == nil || path != "" {
		t.Fatal("accepted a replaced PATH fallback")
	}
}

func readCodexPreview(t *testing.T) previewPage {
	t.Helper()
	var out bytes.Buffer
	must(t, readChatAlerts(t.Context(), &out))
	var page previewPage
	must(t, json.Unmarshal(out.Bytes(), &page))
	return page
}

// The simulated clock advances instantly. Real writes can share the
// directory mtime, deferring the scan until its five-second fallback.
// These tests measure alert handling at the first poll after a delivery.
func storeCodexArrival(t *testing.T, p, from *Profile, file bool) {
	t.Helper()
	storedAlert(t, p, from, file)
	now := time.Now()
	must(t, os.Chtimes(filepath.Join(p.path, "inbox"), now, now))
}

func TestCodexAlertRecovery(t *testing.T) {
	for _, name := range []string{"gap", "launch", "gap_single", "launch_single", "gap_read", "launch_read", "timeout", "nonzero_exit", "nonzero_exit_read", "blocked", "off", "unbound"} {
		t.Run(name, func(t *testing.T) {
			scenario, single := strings.CutSuffix(name, "_single")
			scenario, readEarly := strings.CutSuffix(scenario, "_read")
			unconfirmed := scenario == "timeout" || scenario == "nonzero_exit"
			var queue codexQueue
			if scenario == "nonzero_exit" {
				if runtime.GOOS == "windows" {
					t.Skip("temporary queue uses a POSIX shell")
				}
				queue.thread, queue.path = testChatID, filepath.Join(t.TempDir(), "test-queue")
				must(t, os.WriteFile(queue.path, []byte("#!/bin/sh\necho private-error >&2\nexit 7\n"), 0700))
			}
			synctest.Test(t, func(t *testing.T) {
				useHome(t)
				t.Setenv("CODEX_THREAD_ID", testChatID)
				t.Setenv("CLAUDE_CODE_SESSION_ID", "")
				from, p := newOwned(t, "sender"), newOwned(t, "receiver")
				target, err := detectChat("")
				must(t, err)
				lk, err := p.endpointLock()
				must(t, err)
				defer lk.Close()
				opt, err := p.parseAlerts([]string{"on", "--lang", "zh", "--preview", "text", "--from", "sender"})
				must(t, err)
				run := randomID()
				must(t, writeJSON(filepath.Join(p.path, alertRequestFile), run))
				var probes, starts int
				var cues []string
				adapter := chatAdapter{result: "queued", prepare: func(context.Context) error {
					probes++
					if probes == 1 && scenario != "launch" && !unconfirmed {
						return queueError("resolve", &os.PathError{Path: "private/path", Op: "stat", Err: syscall.ENOENT})
					}
					return nil
				}, emit: func(ctx context.Context, cue string) error {
					starts++
					if scenario == "launch" && starts == 1 {
						return queueError("start", os.ErrNotExist)
					}
					cues = append(cues, cue)
					if scenario == "nonzero_exit" && starts == 1 {
						return queue.emit(ctx, cue)
					}
					if scenario == "timeout" && starts == 1 {
						return queueError("wait", context.DeadlineExceeded)
					}
					return nil
				}}
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan struct{})
				var stopped error
				go func() { defer close(done); stopped = p.observe(ctx, run, opt, target, adapter, nil) }()
				defer func() { cancel(); <-done }()
				synctest.Wait()
				wait := func(d time.Duration) { time.Sleep(d); synctest.Wait() }
				storeCodexArrival(t, p, from, false)
				wait(600 * time.Millisecond)
				s, active := p.alertState()
				if !active {
					t.Fatalf("listener stopped early: %v", stopped)
				}
				if unconfirmed {
					if s.Result != "queue_unconfirmed" || s.RetryAt != 0 || s.Notices != 0 || len(s.Recent) != 1 || s.LastFailure == nil ||
						s.LastFailure.Kind != scenario || s.LastFailure.Stage != "wait" {
						t.Fatal("ambiguous attempt not recorded")
					}
					fields := previewStatusFields(t, p)
					if fields["preview_status"] != "pending" || fields["next_action"] != "peerfinch alerts read" {
						t.Fatal("missing recovery step", fields)
					}
					public, err := json.Marshal(fields)
					must(t, err)
					for _, v := range []string{"private-error", testChatID, run, s.Recent[0], "untrusted content"} {
						if bytes.Contains(public, []byte(v)) {
							t.Fatal("unconfirmed status exposed private data")
						}
					}
					wait(125 * time.Second)
					if starts != 1 {
						t.Fatal("replayed a possibly queued alert")
					}
				} else {
					if s.Result != "waiting_for_codex" || s.RetryAt <= time.Now().UnixMilli() || s.LastFailure == nil || s.LastFailure.Kind != "not_found" {
						t.Fatalf("no recovery scheduled: %+v", s)
					}
					var public bytes.Buffer
					must(t, p.printAlerts(&public))
					for _, v := range []string{"private/path", testChatID, run, "untrusted content"} {
						if strings.Contains(public.String(), v) {
							t.Fatal("status exposed private data")
						}
					}
				}
				if readEarly {
					if page := readCodexPreview(t); len(page.Messages) != 1 {
						t.Fatal("preview unavailable while waiting for Codex", page)
					}
					wait(8 * time.Second)
					s, active = p.alertState()
					if !active || (len(cues) != 0 && !unconfirmed) || s.RetryAt != 0 || s.Arrivals != 1 {
						t.Fatalf("retried a consumed preview: %+v cues %q", s, cues)
					}
					fields := previewStatusFields(t, p)
					if fields["preview_status"] != "read" || fields["next_action"] != nil ||
						unconfirmed && (starts != 1 || s.Result != "queue_unconfirmed" || s.Notices != 0) {
						t.Fatal("preview retrieval changed host result or prompted a replay", fields)
					}
					return
				}
				switch scenario {
				case "off", "blocked", "unbound":
					switch scenario {
					case "off":
						must(t, os.Remove(filepath.Join(p.path, alertRequestFile)))
					case "blocked":
						must(t, p.policy("sender", Blocked))
					case "unbound":
						must(t, os.Remove(filepath.Join(p.owner, ".chat-"+target.digest()+".json")))
					}
					wait(4 * time.Second)
					if _, active := p.alertState(); active || starts != 0 {
						t.Fatal("recovered after disable or revocation")
					}
					return
				}
				// One pending receipt must recover even if nothing else arrives
				// to wake the observer. Also retain the two-arrival batch cases.
				arrivals := 1
				if !single {
					storeCodexArrival(t, p, from, true)
					arrivals++
				}
				wait(8 * time.Second)
				s, active = p.alertState()
				expected := 1
				if unconfirmed {
					expected = 2
				}
				if !active || s.Result != "queued" || s.Notices != 1 || len(cues) != expected || s.LastSuccess == 0 || s.RetryAt != 0 || s.Arrivals != int64(arrivals) {
					t.Fatalf("recovery state %+v cues %q", s, cues)
				}
				for _, want := range []int{arrivals, 0} {
					if status := p.previewStatus(s, active); want > 0 && status != "pending" || want == 0 && status != "read" {
						t.Fatal("queue success reported an incorrect preview state", status)
					}
					page := readCodexPreview(t)
					if len(page.Messages) != want {
						t.Fatalf("expected %d previews, got %d", want, len(page.Messages))
					}
					if single && want == 1 && (page.Messages[0].From != "sender" || len(page.Messages[0].Filenames) != 0) {
						t.Fatal("wrong preview after single-arrival recovery")
					}
				}
			})
		})
	}
}

// Use a real bound reader and inbox with a fake host. Advancing the clock
// returns all cues handed to the host, independent of the listener's counters.
func watchCodexPreviews(t *testing.T, p *Profile) func(time.Duration) []string {
	t.Helper()
	chat := bindTaskChat(t, p, testChatID)
	chat.state.Dispatch = true
	chat.save(t)
	target, err := detectChat("")
	must(t, err)
	index := arrivalIndex{dir: filepath.Join(p.path, "inbox")}
	_, err = index.scan(time.Now())
	must(t, err)
	var cues []string
	var mu sync.Mutex
	adapter := chatAdapter{result: "queued", emit: func(_ context.Context, text string) error {
		mu.Lock()
		defer mu.Unlock()
		cues = append(cues, text)
		return nil
	}}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	opt := alertOptions{Mode: "on", Preview: "text", Names: "on"}
	go func() {
		done <- p.observeArrivals(ctx, chat.state.ID, opt, target, adapter, &chat.state, &index,
			func() error { return writeJSON(filepath.Join(p.path, alertStateFile), chat.state) })
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("listener stopped early: %v", err)
		}
	})
	synctest.Wait()
	return func(d time.Duration) []string {
		time.Sleep(d)
		synctest.Wait()
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), cues...)
	}
}

func TestCodexAlertActiveChat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		lead, sender, p := newOwned(t, "lead"), newOwned(t, "sender"), newOwned(t, "worker")
		room := newGroupTest(t, lead, "Checks", "worker")
		copyTaskEvent(t, lead, p, room)
		wait := watchCodexPreviews(t, p)
		const batches = 22
		for i := 1; i <= batches; i++ {
			storedAlert(t, p, sender, false)
			cues := wait(6 * time.Second)
			page := readCodexPreview(t)
			if len(cues) != i || len(page.Messages) != 1 || page.Messages[0].From != "sender" {
				t.Fatalf("batch %d: %d cues, page %+v", i, len(cues), page)
			}
		}
		job := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID,
			Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "Check totals"}})
		storedAlert(t, p, sender, true)
		copyTaskEvent(t, lead, p, job)
		cues := wait(6 * time.Second)
		page := readCodexPreview(t)
		if len(cues) != batches+1 || len(page.Messages) != 2 || page.More || len(page.TaskOffers) != 1 ||
			page.TaskOffers[0].TaskID != job.TaskID || len(page.Executions) != 0 {
			t.Fatal("missing combined preview after a busy chat", len(cues), page)
		}
		for _, item := range page.Messages {
			if item.From == "sender" && item.Group == nil && len(item.Filenames) == 1 {
				return
			}
		}
		t.Fatal("private file missing from group assignment batch", page)
	})
}

func TestCodexAlertBurstKeepsEarlyMailAndAssignment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		lead, sender, p := newOwned(t, "lead"), newOwned(t, "sender"), newOwned(t, "worker")
		room := newGroupTest(t, lead, "Checks", "worker")
		copyTaskEvent(t, lead, p, room)
		wait := watchCodexPreviews(t, p)
		const total = 350
		want := make(map[string]bool)
		post := func(n int) {
			t.Helper()
			m := Message{ID: randomID(), From: sender.self.Name, To: p.self.Name, Text: fmt.Sprintf("Private %d", n), Created: 1}
			want[m.Text] = true
			must(t, writeJSON(p.file("inbox", m.ID), Entry{Message: m, PeerFingerprint: hash(sender.card().Key),
				State: "received", ReceivedAt: time.Now().UnixMilli()}))
		}
		// Observe these two before the large scan so their position does
		// not depend on the random IDs used for directory enumeration.
		post(1)
		job := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID,
			Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "Check totals"}})
		copyTaskEvent(t, lead, p, job)
		if cues := wait(time.Second); len(cues) != 1 {
			t.Fatal("missing first cue", cues)
		}
		for i := 3; i <= total; i++ {
			post(i)
		}
		wait(6 * time.Second)
		offers, groups := 0, 0
		for n := 0; ; n++ {
			if p.previewStatus(p.alertState()) != "pending" {
				t.Fatal("unread page hidden by a successful queue operation", n)
			}
			page := readCodexPreview(t)
			if page.Overflow || len(page.Messages) == 0 || len(page.Messages) > 12 || n >= total {
				t.Fatalf("bad burst page %d: %d messages, overflow=%v", n, len(page.Messages), page.Overflow)
			}
			for _, item := range page.Messages {
				if item.Group != nil {
					if item.From != "lead" || item.Group.PostID != job.TaskID || item.Text != "Check totals" {
						t.Fatal("unexpected group entry", item)
					}
					groups++
					continue
				}
				if item.From != "sender" || !want[item.Text] {
					t.Fatal("unexpected or duplicate private preview", item)
				}
				delete(want, item.Text)
			}
			for _, offer := range page.TaskOffers {
				if offer.TaskID != job.TaskID || offer.GroupID != room.ID {
					t.Fatal("wrong assignment", offer)
				}
				offers++
			}
			if !page.More {
				break
			}
		}
		if len(want) != 0 || groups != 1 || offers != 1 {
			t.Fatalf("missing %d private previews (first missing=%v), %d group messages and %d offers", len(want), want["Private 1"], groups, offers)
		}
		if page := readCodexPreview(t); page.More || page.Overflow || len(page.Messages)+len(page.TaskOffers) != 0 ||
			p.previewStatus(p.alertState()) != "read" {
			t.Fatal("old page replayed", page)
		}
		if cues := wait(35 * time.Second); len(cues) != 1 {
			t.Fatal("queued redundant wake after draining burst", cues)
		}
	})
}

func TestCodexAlertUnreadBatch(t *testing.T) {
	for _, scenario := range []string{"read", "unread", "blocked"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				useHome(t)
				sender, p := newOwned(t, "sender"), newOwned(t, "receiver")
				wait := watchCodexPreviews(t, p)
				storeCodexArrival(t, p, sender, false)
				if cues := wait(600 * time.Millisecond); len(cues) != 1 {
					t.Fatal("missing first cue", cues)
				}
				storeCodexArrival(t, p, sender, true)
				wait(600 * time.Millisecond)
				switch scenario {
				case "read":
					// Read both before the five-second gap expires. Only
					// subsequent unread mail should cause another cue.
					if page := readCodexPreview(t); len(page.Messages) != 2 || len(page.Messages[1].Filenames) != 1 {
						t.Fatal("second preview delayed by host pacing", page)
					}
					if cues := wait(32 * time.Second); len(cues) != 1 {
						t.Fatal("queued an empty cue after a combined read", cues)
					}
					storeCodexArrival(t, p, sender, false)
					if cues := wait(time.Second); len(cues) != 2 || len(readCodexPreview(t).Messages) != 1 {
						t.Fatal("new mail suppressed after combined read", cues)
					}
					storeCodexArrival(t, p, sender, false)
					if cues := wait(4 * time.Second); len(cues) != 2 {
						t.Fatal("queued again within five seconds of the last cue", cues)
					}
					if cues := wait(2 * time.Second); len(cues) != 3 || len(readCodexPreview(t).Messages) != 1 {
						t.Fatal("new arrival not delivered after the five-second gap", cues)
					}
					return
				case "blocked":
					must(t, p.policy("sender", Blocked))
					if cues := wait(35 * time.Second); len(cues) != 1 || len(readCodexPreview(t).Messages) != 0 {
						t.Fatal("notified or previewed a revoked contact", cues)
					}
					return
				}
				// New arrivals must not push back the original 30s deadline.
				wait(15 * time.Second)
				storeCodexArrival(t, p, sender, false)
				if cues := wait(14 * time.Second); len(cues) != 1 {
					t.Fatal("queued another cue while the first was still unread", cues)
				}
				if cues := wait(600 * time.Millisecond); len(cues) != 2 || !strings.Contains(cues[1], "file") {
					t.Fatal("new receipts did not trigger one bounded reminder", cues)
				}
				if cues := wait(time.Minute); len(cues) != 2 {
					t.Fatal("repeated a reminder without new arrivals", cues)
				}
				if page := readCodexPreview(t); len(page.Messages) != 3 || len(readCodexPreview(t).Messages) != 0 {
					t.Fatal("lost or repeated a preview", page)
				}
			})
		})
	}
}

// Two commits to the same inbox directory can have identical timestamps.
// Even without an mtime signal the periodic scan must deliver the second one.
func TestCodexAlertSameInboxStamp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		sender, p := newOwned(t, "sender"), newOwned(t, "receiver")
		wait := watchCodexPreviews(t, p)
		stamp := time.Now()
		for i := 1; i <= 2; i++ {
			storedAlert(t, p, sender, i == 2)
			must(t, os.Chtimes(filepath.Join(p.path, "inbox"), stamp, stamp))
			if cues := wait(7 * time.Second); len(cues) != i {
				t.Fatalf("arrival %d: %d cues", i, len(cues))
			}
			if page := readCodexPreview(t); len(page.Messages) != 1 || len(page.Messages[0].Filenames) != i-1 {
				t.Fatalf("lost or duplicated arrival %d", i)
			}
		}
		if cues := wait(35 * time.Second); len(cues) != 2 {
			t.Fatal("unexpected repeat for a read preview")
		}
	})
}
