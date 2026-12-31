package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// The first tick already published the direct reply. Break only the account
// read just before its cue, then check the next tick against current policy.
func TestAlertNoticeRetryMembership(t *testing.T) {
	for _, mode := range []string{"recover", "blocked", "removed", "read"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := localChecks(t)
				p := f.a
				t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
				t.Setenv("CLAUDE_CODE_MESSAGING_SOCKET", "")
				t.Setenv("CLAUDE_CODE_MESSAGING_TOKEN", "")
				target := chatTarget{Host: "claude", Session: testChatID}
				run := randomID()
				must(t, writeJSON(filepath.Join(p.path, alertRequestFile), run))
				opts := alertOptions{Mode: "on", Names: "on", Preview: "text"}
				var cues atomic.Int32
				adapter := chatAdapter{result: "queued", emit: func(context.Context, string) error { cues.Add(1); return nil }}
				ctx, cancel := context.WithCancel(t.Context())
				ready, done := make(chan struct{}), make(chan error, 1)
				go func() {
					done <- p.observe(ctx, run, opts, target, adapter, func() { close(ready) })
				}()
				defer func() {
					cancel()
					if err := <-done; !errors.Is(err, context.Canceled) {
						t.Error(err)
					}
				}()
				<-ready
				tick := func(d time.Duration) { time.Sleep(d); synctest.Wait() }
				synctest.Wait()
				_, got := waitAnswer(t, f)
				tick(alertPoll)
				if cues.Load() != 0 || p.previewStatus(p.alertState()) != "pending" {
					t.Fatal("missing grace interval")
				}
				path := filepath.Join(p.owner, "account.json")
				must(t, os.Rename(path, path+".offline"))
				tick(alertPoll)
				if cues.Load() != 0 {
					t.Fatal("notified while membership unavailable")
				}
				must(t, os.Rename(path+".offline", path))
				a, err := loadOwner(p.owner)
				must(t, err)
				switch mode {
				case "blocked":
					must(t, p.policy(f.b.self.Name, Blocked))
				case "removed":
					next := a
					next.Local = slices.DeleteFunc(slices.Clone(a.Local), func(c Card) bool { return c.Name == f.b.self.Name })
					next.Removed = append(next.Removed, f.b.card())
					must(t, next.save(p.owner))
				case "read":
					if len(readCodexPreview(t).Messages) != 1 {
						t.Fatal("published preview disappeared")
					}
				}
				tick(alertPoll)
				var expected int32
				switch mode {
				case "recover":
					expected = 1
					page := readCodexPreview(t)
					if len(page.Messages) != 1 || page.Messages[0].ReplyRef != got.ReplyWait.Reply.ReplyRef {
						t.Fatal("exact answer unavailable")
					}
				case "blocked":
					must(t, p.policy(f.b.self.Name, Free))
				case "removed":
					must(t, a.save(p.owner))
				}
				tick(alertGap + 2*alertPoll)
				if got := cues.Load(); got != expected {
					t.Fatalf("expected %d host cues, received %d", expected, got)
				}
			})
		})
	}
}
