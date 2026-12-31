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

// A slow first save leaves only a quarter tick until the listener polls
// again. A lone answer should still get a full interval after publication.
func TestWaitPreviewSlowPublication(t *testing.T) {
	for _, mode := range []string{"wait", "unread", "other_mail"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, c := waitChat(t)
				target, err := detectChat("")
				must(t, err)
				index := arrivalIndex{dir: filepath.Join(c.path, "inbox")}
				_, err = index.scan(time.Now())
				must(t, err)
				before := c.previewBeforeWait(1)
				if before.ID == "" {
					t.Fatal("missing original preview binding")
				}
				const delay = 3 * alertPoll / 4
				first := true
				save := func() error {
					if first && c.state.Arrivals == 1 {
						first = false
						time.Sleep(delay)
					}
					return writeJSON(filepath.Join(c.path, alertStateFile), c.state)
				}
				cues := make(chan string, 4)
				adapter := chatAdapter{result: "queued", emit: func(_ context.Context, s string) error { cues <- s; return nil }}
				opts := alertOptions{Mode: "on", Names: "on", Preview: "text"}
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() {
					done <- c.observeArrivals(ctx, before.ID, opts, target, adapter, &c.state, &index, save)
				}()
				defer func() {
					cancel()
					if err := <-done; !errors.Is(err, context.Canceled) {
						t.Error(err)
					}
				}()
				tick := func(d time.Duration) { time.Sleep(d); synctest.Wait() }
				synctest.Wait()
				q, got := waitAnswer(t, f)
				// Make each scan independent of filesystem timestamp resolution.
				stamp := time.Now()
				must(t, os.Chtimes(index.dir, stamp, stamp))
				tick(alertPoll + delay)
				if len(cues) != 0 || c.previewStatus(c.alertState()) != "pending" {
					t.Fatal("expected a published, unannounced reply")
				}
				if mode == "other_mail" {
					_, err := f.b.queue(f.a.self.Name, "Separate update.", nil)
					must(t, err)
					deliver(t, f.y)
					next := stamp.Add(10 * time.Second)
					must(t, os.Chtimes(index.dir, next, next))
					tick(alertPoll - delay)
					if len(cues) != 1 || len(readCodexPreview(t).Messages) != 2 {
						t.Fatal("reply grace delayed an unrelated arrival")
					}
					return
				}
				tick(alertPoll - time.Millisecond)
				if len(cues) != 0 {
					t.Fatal("a ticker event cut short the grace after publication")
				}
				if mode == "wait" {
					must(t, c.writeWaitReply(ctx, io.Discard, before, q.PeerFingerprint, got))
					tick(2 * alertPoll)
					if len(cues) != 0 || c.previewStatus(c.alertState()) != "read" {
						t.Fatal("waited reply was repeated or left pending")
					}
					return
				}
				tick(alertPoll)
				if len(cues) != 1 || c.previewStatus(c.alertState()) != "pending" {
					t.Fatal("unconsumed answer did not receive exactly one cue")
				}
			})
		})
	}
}
