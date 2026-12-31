package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// Another process can briefly own a reply lock after the CLI writes the
// answer. Retry only the cursor commit and recheck the reader and its queue.
func TestWaitPreviewConcurrentLock(t *testing.T) {
	for _, tc := range []struct{ name, lock string }{
		{"outbox", ".outbox.lock"},
		{"control", ".alerts-control.lock"},
		{"contacts", ".contacts.lock"},
		{"other_mail", ".alerts-control.lock"},
		{"replacement", ".alerts-control.lock"},
		{"cancel", ".alerts-control.lock"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, c := waitChat(t)
				before := c.previewBeforeWait(1)
				q, got := waitAnswer(t, f)
				r := got.ReplyWait.Reply
				must(t, c.queuePreviews(&c.state, []string{r.ID}))
				c.save(t)
				cursor := previewCursor{Run: before.ID, MailSignal: randomID()}
				must(t, writeJSON(filepath.Join(c.path, ".alerts-seen.json"), cursor))

				lock, err := c.profileLock(tc.lock)
				must(t, err)
				defer lock.Close()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var out bytes.Buffer
				done := make(chan error, 1)
				go func() { done <- c.writeWaitReply(ctx, &out, before, q.PeerFingerprint, got) }()
				synctest.Wait()
				time.Sleep(20 * time.Millisecond)
				synctest.Wait()
				raw, err := json.Marshal(got)
				must(t, err)
				want := append(raw, '\n')
				if !bytes.Equal(out.Bytes(), want) || !c.resumeExact(".alerts-seen.json", cursor) {
					t.Fatal("expected the receipt on stdout and the cursor untouched while locked")
				}

				status := "pending"
				refs := []string{r.ReplyRef}
				switch tc.name {
				case "other_mail":
					extra, err := f.b.queue(c.self.Name, r.Text, nil)
					must(t, err)
					deliver(t, f.y)
					must(t, c.queuePreviews(&c.state, []string{extra.Message.ID}))
					c.save(t)
					refs = append(refs, c.previewRef(q.PeerFingerprint, extra.Message.ID))
				case "replacement":
					c.state.ID = randomID()
					c.save(t)
				case "cancel":
					cancel()
				default:
					status, refs = "read", nil
					cursor.Through++
				}
				must(t, lock.Close())
				must(t, <-done)
				if !bytes.Equal(out.Bytes(), want) {
					t.Fatal("retried the CLI output")
				}
				if actual := c.previewStatus(c.alertState()); actual != status || !c.resumeExact(".alerts-seen.json", cursor) {
					t.Fatalf("preview_status = %q, want %q with cursor through %d", actual, status, cursor.Through)
				}
				page := readCodexPreview(t)
				if page.More || len(page.Messages) != len(refs) {
					t.Fatalf("unexpected unread page, want %d messages", len(refs))
				}
				for i, ref := range refs {
					if page.Messages[i].ReplyRef != ref {
						t.Fatal("wrong pending reply", i)
					}
				}
			})
		})
	}
}

// The first listener tick can take longer than the scheduling slack. Delay
// its status write and check that the next tick does not cue the same answer.
func TestWaitPreviewSlowScan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, c := waitChat(t)
		target, err := detectChat("")
		must(t, err)
		idx := arrivalIndex{dir: filepath.Join(c.path, "inbox")}
		_, err = idx.scan(time.Now())
		must(t, err)
		idx.stamp = time.Time{} // Force a scan even on a coarse filesystem clock.
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		cues := make(chan string, 2)
		go func() {
			opts := alertOptions{Mode: "on", Names: "on", Preview: "text"}
			adapter := chatAdapter{result: "queued", emit: func(_ context.Context, s string) error { cues <- s; return nil }}
			done <- c.observeArrivals(ctx, c.state.ID, opts, target, adapter, &c.state, &idx, func() error {
				// A slow flush and a temporarily busy destination can push the
				// first publication past the second poll.
				time.Sleep(alertPoll + 120*time.Millisecond)
				return writeJSON(filepath.Join(c.path, alertStateFile), c.state)
			})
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
		must(t, c.writeWaitReply(ctx, io.Discard, before, q.PeerFingerprint, got))
		atReturn := c.previewStatus(c.alertState())
		time.Sleep(2 * alertPoll)
		synctest.Wait()
		after := c.previewStatus(c.alertState())
		if atReturn != "read" || after != "read" || len(cues) != 0 || len(readCodexPreview(t).Messages) != 0 {
			t.Fatalf("preview_status at return = %q, after two ticks = %q, cues = %d", atReturn, after, len(cues))
		}
	})
}
