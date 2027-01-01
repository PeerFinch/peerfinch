//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Change the listener's checkpoint inside the existing receipt verification
// callback. No sleeps or racing goroutines are needed to hit the commit gap.
func TestStagedPreviewNoticeRetry(t *testing.T) {
	for _, mode := range []string{"first", "second", "split", "split_cursor", "twice", "grants", "cancel", "single", "single_notified",
		"ordinary", "reordered", "extra", "new_run", "deferred", "failure", "cursor", "seen", "stopped"} {
		t.Run(mode, func(t *testing.T) {
			f, sha := stagedWaitFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			since := time.Now().Add(-time.Second).UnixMilli()
			const text = "This answer also belongs to another question."
			exchange := func(subject string) (string, string) {
				q, err := f.a.writeCheck(ctx, f.code, "ask", "", checkInput{SHA256: sha, Text: subject, stagedAsk: true})
				must(t, err)
				deliver(t, f.x)
				r, err := f.b.writeCheck(ctx, f.code, "reply", q.Message.ID, checkInput{SHA256: sha, Text: text, Verdict: "block"})
				must(t, err)
				deliver(t, f.y)
				return q.Message.ID, r.Message.ID
			}
			q1, r1 := exchange("Check the first branch?")
			q2, r2 := exchange("Check the other branch?")
			c := bindCheckChat(t, f.a, testChatID)
			c.state.ID, c.state.Started, c.state.Version, c.state.Result = randomID(), since, version, "ready"
			c.save(t)
			before := c.previewBeforeWait(1)
			if before.ID != c.state.ID {
				t.Fatal("missing clean preview window")
			}
			req := checkToolInput{Op: "result", Peer: f.b.self.Name, QuestionID: q1, SHA256: sha}
			pair, err := c.checkPair("@" + req.Peer)
			must(t, err)
			scope := stagedScope{pair: pair, grants: c.checkGrants(pair)}
			must(t, c.stagedAccess(ctx, req, &scope))
			got, err := c.runCheckTool(ctx, req)
			must(t, err)
			if got.State != "block" || got.ID != r1 || got.ReplyTo != q1 || got.Text != text {
				t.Fatal("wrong foreground answer")
			}
			var output bytes.Buffer
			must(t, writeWaitOutput(&output, stagedResult{checkToolOutput: got}))
			c.state.Recent = []string{r2, r1}
			question := q1
			switch mode {
			case "first":
				c.state.Recent = []string{r1, r2}
			case "single", "single_notified":
				c.state.Recent = []string{r1}
			case "ordinary":
				question = ""
			}
			c.state.Arrivals = int64(len(c.state.Recent))
			completeNotice := func() {
				c.state.Attempts++
				c.state.Notices++
				c.state.LastAttempt = since + int64(c.state.Attempts)
				c.state.LastSuccess = c.state.LastAttempt
				c.state.Result = "queued"
			}
			if mode == "single_notified" {
				completeNotice()
			}
			c.save(t)
			cursorPath := filepath.Join(c.path, ".alerts-seen.json")
			wantCursor := previewCursor{Run: c.state.ID}
			if mode == "split" || mode == "split_cursor" {
				wantCursor.Through = 1
				must(t, writeJSON(cursorPath, wantCursor))
			}
			calls := 0
			c.commitWaitPreview(ctx, before, pair.peer, pair.pin, r1, question, false, func(s alertState) bool {
				calls++
				ok := c.matchesStagedPreview(ctx, s, scope, req, got)
				if calls > 1 && mode != "twice" {
					return ok
				}
				if !ok {
					t.Fatal("valid receipt did not match")
				}
				if mode == "split_cursor" {
					wantCursor.MailSignal = randomID()
					must(t, writeJSON(cursorPath, wantCursor))
					return ok
				}
				completeNotice()
				switch mode {
				case "grants":
					scope.grants[0] = ""
				case "cancel":
					cancel()
				case "reordered":
					slices.Reverse(c.state.Recent)
				case "extra":
					c.state.Recent = append(c.state.Recent, randomID())
					c.state.Arrivals++
				case "new_run":
					c.state.ID = randomID()
				case "deferred":
					c.state.Deferred = []string{randomID()}
				case "failure":
					c.state.Result = "queue_unconfirmed"
				case "cursor", "seen":
					if mode == "seen" {
						wantCursor.Through = 1
					} else {
						wantCursor.MailSignal = randomID()
					}
					must(t, writeJSON(cursorPath, wantCursor))
				}
				c.save(t)
				if mode == "stopped" {
					must(t, os.Remove(filepath.Join(c.path, alertRequestFile)))
				}
				return ok
			})
			wantCalls := 1
			switch mode {
			case "first", "second", "split", "twice", "grants":
				wantCalls = 2
			case "ordinary":
				wantCalls = 0
			}
			if calls != wantCalls {
				t.Errorf("receipt checks %d, want %d", calls, wantCalls)
			}
			if mode == "cursor" || mode == "seen" || mode == "split_cursor" {
				if !c.resumeExact(".alerts-seen.json", wantCursor) {
					t.Fatal("overwrote another reader's cursor")
				}
				return
			}
			if mode != "first" && mode != "second" && mode != "split" {
				if _, err := os.Lstat(cursorPath); !os.IsNotExist(err) {
					t.Fatal("published a cursor without a stable receipt")
				}
				return
			}
			w, err := c.previewWindow(c.state)
			must(t, err)
			if w.cursor.Through != wantCursor.Through || len(w.ids) != 2-int(wantCursor.Through) {
				t.Fatal("annotation moved the unread window")
			}
			messages := c.read(t).Messages
			if len(messages) != len(w.ids) {
				t.Fatal("missing simultaneous reply")
			}
			want := map[string]previewCheckRef{
				r1: {Role: "asker", QuestionID: q1, ReplyID: r1, Staged: true, AlreadyReturned: true},
				r2: {Role: "asker", QuestionID: q2, ReplyID: r2, Staged: true},
			}
			if mode == "split" {
				delete(want, r2)
			}
			for _, m := range messages {
				ref := m.CheckRef
				if ref == nil || m.Text != text || m.From != pair.peer || want[ref.ReplyID] != *ref {
					t.Fatal("crossed or unmarked answer", ref)
				}
				delete(want, ref.ReplyID)
			}
			if !c.resumeExact(".alerts-seen.json", previewCursor{Run: c.state.ID, Through: 2}) {
				t.Fatal("did not retire the annotation")
			}
		})
	}
}

func TestStagedNoticeCompleted(t *testing.T) {
	for host, result := range map[string]string{"codex": "queued", "claude": "posted"} {
		t.Run(host, func(t *testing.T) {
			old := alertState{Host: host, Started: 10, Result: "ready"}
			next := old
			next.Result, next.Attempts, next.Notices = result, 1, 1
			next.LastAttempt, next.LastSuccess = 11, 12
			if !stagedNoticeCompleted(old, next) {
				t.Fatal("missed the first notification")
			}
			old = next
			next.Attempts, next.Notices = 2, 2
			next.LastAttempt, next.LastSuccess = 13, 14
			if !stagedNoticeCompleted(old, next) {
				t.Fatal("missed a later notification")
			}
			for name, change := range map[string]func(*alertState){
				"extra attempt": func(s *alertState) { s.Attempts++ },
				"no success":    func(s *alertState) { s.Notices-- },
				"stale time":    func(s *alertState) { s.LastSuccess = 11 },
				"rebound":       func(s *alertState) { s.Session = "other" },
				"new scan":      func(s *alertState) { s.Scanned = "other" },
				"backoff":       func(s *alertState) { s.RetryAt = 15 },
				"unconfirmed":   func(s *alertState) { s.Result = "queue_unconfirmed" },
			} {
				invalid := next
				change(&invalid)
				if stagedNoticeCompleted(old, invalid) {
					t.Errorf("allowed %s", name)
				}
			}
		})
	}
}
