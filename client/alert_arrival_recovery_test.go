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

// A scan discovers files before the listener verifies the account. One
// failed membership read must not turn those files into a permanent baseline.
func TestAlertArrivalRetryMembership(t *testing.T) {
	for _, mode := range []string{"wait_interrupted", "unrelated_mail", "blocked_on_retry"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, c := waitChat(t)
				target, err := detectChat("")
				must(t, err)
				idx := arrivalIndex{dir: filepath.Join(c.path, "inbox")}
				_, err = idx.scan(time.Now())
				must(t, err)
				c.state.Scanned = idx.scanned
				c.save(t)
				cues := make(chan string, 4)
				listener := chatAdapter{result: "queued", emit: func(_ context.Context, text string) error { cues <- text; return nil }}
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() {
					opts := alertOptions{Mode: "on", Names: "on", Preview: "text"}
					done <- c.observeArrivals(ctx, c.state.ID, opts, target, listener, &c.state, &idx,
						func() error { return writeJSON(filepath.Join(c.path, alertStateFile), c.state) })
				}()
				defer func() {
					cancel()
					if err := <-done; !errors.Is(err, context.Canceled) {
						t.Error(err)
					}
				}()
				synctest.Wait()
				before := c.previewBeforeWait(1)
				q, got := waitAnswer(t, f)
				if mode == "unrelated_mail" {
					_, err = f.b.queue(c.self.Name, "Another delivery.", nil)
					must(t, err)
					deliver(t, f.y)
				}
				// Temporary local I/O failure after both deliveries have committed.
				owner := filepath.Join(c.owner, "account.json")
				must(t, os.Rename(owner, owner+".offline"))
				time.Sleep(alertPoll)
				synctest.Wait()
				if len(cues) != 0 {
					t.Fatal("notified an unverified chat")
				}
				if mode == "wait_interrupted" {
					closed := replyWriter(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
					if err = c.writeWaitReply(ctx, closed, before, q.PeerFingerprint, got); !errors.Is(err, io.ErrClosedPipe) {
						t.Fatal("missing failed write")
					}
				}
				must(t, os.Rename(owner+".offline", owner))
				if mode == "blocked_on_retry" {
					must(t, c.policy(f.b.self.Name, Blocked))
				}
				time.Sleep(10 * time.Second)
				synctest.Wait()
				page := readCodexPreview(t)
				n := 1
				if mode == "unrelated_mail" {
					n = 2
				}
				if mode == "blocked_on_retry" {
					if len(cues) != 0 || len(page.Messages) != 0 {
						t.Fatal("did not reverify permission")
					}
					return
				}
				if len(cues) != 1 || len(page.Messages) != n {
					t.Fatalf("saved deliveries disappeared after a transient membership error: cues=%d messages=%d", len(cues), len(page.Messages))
				}
				if page.Messages[0].ReplyRef != got.ReplyWait.Reply.ReplyRef &&
					page.Messages[len(page.Messages)-1].ReplyRef != got.ReplyWait.Reply.ReplyRef {
					t.Fatal("answer omitted")
				}
				time.Sleep(10 * time.Second)
				synctest.Wait()
				if len(cues) != 1 || len(readCodexPreview(t).Messages) != 0 {
					t.Fatal("duplicate delivery")
				}
			})
		})
	}
}
