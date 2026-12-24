package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestCodexAlertRecovery(t *testing.T) {
	for _, name := range []string{"gap", "launch", "gap_single", "launch_single", "timeout", "blocked", "off", "unbound", "rate"} {
		t.Run(name, func(t *testing.T) {
			scenario, single := strings.CutSuffix(name, "_single")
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
					if probes == 1 && scenario != "launch" && scenario != "timeout" && scenario != "rate" {
						return queueError("resolve", &os.PathError{Path: "private/path", Op: "stat", Err: syscall.ENOENT})
					}
					return nil
				}, emit: func(_ context.Context, cue string) error {
					starts++
					if scenario == "launch" && starts == 1 {
						return queueError("start", os.ErrNotExist)
					}
					cues = append(cues, cue)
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
				storedAlert(t, p, from, false)
				wait(600 * time.Millisecond)
				s, active := p.alertState()
				if !active {
					t.Fatalf("listener stopped early: %v", stopped)
				}
				if scenario == "rate" {
					for i := 1; i <= alertLimit; i++ {
						storedAlert(t, p, from, false)
						wait(6 * time.Second)
					}
					if s, _ = p.alertState(); s.Result != "rate_limited" || len(cues) != alertLimit {
						t.Fatal("rate limit bypassed")
					}
					return
				}
				if scenario == "timeout" {
					if s.Result != "queue_unconfirmed" || s.RetryAt != 0 || s.LastFailure == nil || s.LastFailure.Kind != "timeout" {
						t.Fatal("ambiguous attempt not recorded")
					}
					wait(12 * time.Second)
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
					storedAlert(t, p, from, true)
					arrivals++
				}
				wait(8 * time.Second)
				s, active = p.alertState()
				expected := 1
				if scenario == "timeout" {
					expected = 2
				}
				if !active || s.Result != "queued" || s.Notices != 1 || len(cues) != expected || s.LastSuccess == 0 || s.RetryAt != 0 || s.Arrivals != int64(arrivals) {
					t.Fatalf("recovery state %+v cues %q", s, cues)
				}
				for _, want := range []int{arrivals, 0} {
					var out bytes.Buffer
					must(t, readChatAlerts(ctx, &out))
					var page previewPage
					must(t, json.Unmarshal(out.Bytes(), &page))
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
