//go:build !devicecheck

package main

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

// Publish the listener's scan during stdout. A real staged selection must
// still match and an exact reply must be the only new item in the window.
func TestStagedPreviewAfterWait(t *testing.T) {
	for _, mode := range []string{"pass", "block", "unverified", "restaged", "no_wait", "already_pending",
		"names_off", "other_chat", "new_listener", "cue_sent", "cancel", "write_error", "short_write",
		"ordinary", "same_text", "mixed", "policy_change", "damaged", "other_reader"} {
		t.Run(mode, func(t *testing.T) {
			f, sha := stagedWaitFixture(t)
			before := time.Now().Add(-time.Second).UnixMilli()
			q := f.ask(t, "Duplicate write?", sha).Message.ID
			text := "Look at the second line."
			reply := func(id, verdict string) string {
				in := checkInput{SHA256: sha, Verdict: verdict, Text: text}
				if verdict == "unverified" {
					in.SHA256 = ""
				}
				answer, err := f.b.writeCheck(t.Context(), f.code, "reply", id, in)
				must(t, err)
				deliver(t, f.y)
				return answer.Message.ID
			}
			verdict := "block"
			if mode == "pass" || mode == "unverified" {
				verdict = mode
			}
			id := reply(q, verdict)
			if f.a.plainWaitAnswer(id) || !f.a.waitAnswerCandidate(id, true) {
				t.Fatal("check replies must defer a lone cue without becoming ordinary replies")
			}
			want := []string{id}
			ids := []string{id}
			switch mode {
			case "pass", "block", "unverified", "other_reader":
				want = nil
			case "ordinary":
				other, err := f.b.queue(f.a.self.Name, text, nil)
				must(t, err)
				deliver(t, f.y)
				ids = []string{other.Message.ID}
				want = ids
			case "same_text", "mixed":
				other := f.ask(t, "A different question?", sha).Message.ID
				same := reply(other, verdict)
				ids = []string{same}
				if mode == "mixed" {
					ids = append(ids, id)
				}
				want = ids
			case "restaged":
				stagedWrite(t, "sample.txt", "other contents\n")
				stagedGit(t, "add", "--", "sample.txt")
			}
			c := bindCheckChat(t, f.a, testChatID)
			c.state.ID, c.state.Started, c.state.Version = randomID(), before, version
			if mode == "names_off" {
				c.state.Names = "off"
			}
			publish := func() {
				c.state.Recent, c.state.Arrivals = ids, int64(len(ids))
				c.save(t)
			}
			if mode == "already_pending" {
				publish()
			} else {
				c.save(t)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			wait := "1"
			if mode == "no_wait" {
				wait = ""
			}
			writes := 0
			var wantErr error
			w := replyWriter(func(data []byte) (int, error) {
				writes++
				var got stagedResult
				must(t, json.Unmarshal(data, &got))
				if mode == "restaged" {
					if got.State != "changed" || got.Reply != id || got.Text != "" || got.ID != q || got.Source != "" {
						t.Fatal("stale answer was not withheld")
					}
				} else if got.State != verdict || got.ID != id || got.Text != text || got.ReplyTo != q {
					t.Fatal("wrong answer")
				} else {
					for _, part := range []string{Notice, "Always report the current state", "If an asker preview came first", "text already shown in this chat",
						"peer (without @) to from", "reply_to to check_ref.question_id", "id to check_ref.reply_id",
						"A cue alone does not count", "Keep other replies"} {
						if !strings.Contains(got.Source, part) {
							t.Errorf("missing staged result guidance %q", part)
						}
					}
				}
				switch mode {
				case "cancel":
					cancel()
				case "other_chat":
					t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
				case "new_listener":
					c.state.ID = randomID()
				case "cue_sent":
					c.state.Attempts++
				case "policy_change":
					must(t, c.policy(f.b.self.Name, Send))
				case "damaged":
					must(t, writeJSON(c.file("inbox", id), map[string]string{"state": "received"}))
				case "write_error":
					wantErr = io.ErrClosedPipe
				case "short_write":
					wantErr = io.ErrShortWrite
				}
				publish()
				if mode == "other_reader" {
					messages := readCodexPreview(t).Messages
					if len(messages) != 1 || messages[0].CheckRef == nil || messages[0].CheckRef.ReplyID != id {
						t.Fatal("wait skipped the item before stdout succeeded")
					}
				}
				if mode == "short_write" {
					return len(data) - 1, nil
				}
				return len(data), wantErr
			})
			err := c.checkCommand(ctx, stagedWaitArgs(f.b.self.Name, q, wait), strings.NewReader(stagedWaitFiles), w)
			if err != wantErr || writes != 1 {
				t.Fatalf("result write %v, want %v, writes %d", err, wantErr, writes)
			}
			c.enter(t)
			window, err := c.previewWindow(c.state)
			must(t, err)
			if !slices.Equal(window.ids, want) {
				t.Fatalf("remaining IDs %v, expected %v", window.ids, want)
			}
		})
	}
}

// Two simultaneous answers may have identical wording. Preserve the raw
// preview of both, flag only the verified foreground result for this run.
func TestStagedPreviewBusyReader(t *testing.T) {
	for _, mode := range []string{"first", "second", "later_page", "moved", "new_listener", "already_read", "write_failed", "reader_short", "stale_marker", "unclassified", "bound_filter", "same_word_mail", "alert_retry", "both_waits"} {
		t.Run(mode, func(t *testing.T) {
			f, sha := stagedWaitFixture(t)
			since := time.Now().Add(-time.Second).UnixMilli()
			const text = "Check the second line too."
			exchange := func(question string) (string, string) {
				q, err := f.a.writeCheck(t.Context(), f.code, "ask", "", checkInput{Text: question, SHA256: sha, stagedAsk: mode != "unclassified"})
				must(t, err)
				deliver(t, f.x)
				answer, err := f.b.writeCheck(t.Context(), f.code, "reply", q.Message.ID, checkInput{Text: text, SHA256: sha, Verdict: "block"})
				must(t, err)
				deliver(t, f.y)
				return q.Message.ID, answer.Message.ID
			}
			q1, r1 := exchange("What is missing?")
			q2, r2 := exchange("Any other risks?")
			ids := []string{r1, r2}
			switch mode {
			case "second", "moved":
				slices.Reverse(ids)
			case "same_word_mail":
				m, err := f.b.queue(f.a.self.Name, text, nil)
				must(t, err)
				deliver(t, f.y)
				ids = append([]string{m.Message.ID}, ids...)
			case "later_page":
				ids = ids[1:]
				for n := 0; n < 12; n++ {
					m, err := f.b.queue(f.a.self.Name, text, nil)
					must(t, err)
					deliver(t, f.y)
					ids = append(ids, m.Message.ID)
				}
				ids = append(ids, r1)
			}
			c := bindCheckChat(t, f.a, testChatID)
			c.state.ID, c.state.Started, c.state.Version = randomID(), since, version
			if mode == "bound_filter" {
				c.state.From, c.state.Pin = f.b.self.Name, hash(f.b.card().Key)
			}
			c.save(t)
			start := c.state
			ctx := t.Context()
			output := func(q, r string) error {
				return c.checkCommand(ctx, stagedWaitArgs(f.b.self.Name, q, "1"), strings.NewReader(stagedWaitFiles), replyWriter(func(data []byte) (int, error) {
					var got stagedResult
					must(t, json.Unmarshal(data, &got))
					if got.State != "block" || got.ID != r || got.ReplyTo != q || got.Text != text {
						t.Fatal("wrong staged result")
					}
					c.state.Recent, c.state.Arrivals = slices.Clone(ids), int64(len(ids))
					c.state.Attempts++
					c.save(t)
					if mode == "both_waits" && q == q1 {
						// Recreate two clean snapshots of the same initial run.
						live := c.state
						c.state = start
						c.save(t)
						must(t, outputOtherForTest(c, f.b.self.Name, q2, r2, live, t))
						c.state = live
					}
					if mode == "already_read" {
						if got := c.read(t).Messages; len(got) != 2 || got[0].CheckRef.AlreadyReturned || got[1].CheckRef.AlreadyReturned {
							t.Fatal("marked before output completed")
						}
					}
					if mode == "write_failed" {
						return len(data) - 1, nil
					}
					return len(data), nil
				}))
			}
			err := output(q1, r1)
			if mode == "write_failed" {
				if err != io.ErrShortWrite {
					t.Fatal("short write", err)
				}
			} else {
				must(t, err)
			}
			window, err := c.previewWindow(c.state)
			must(t, err)
			if mode == "already_read" {
				if len(window.ids) != 0 || window.cursor.Returned != [4]stagedReturn{} {
					t.Fatal("altered a completed read")
				}
				return
			}
			if !slices.Equal(window.ids, ids) || window.cursor.Through != 0 {
				t.Fatal("moved past pending mail")
			}
			cursor, err := json.Marshal(window.cursor)
			must(t, err)
			for _, s := range []string{q1, q2, r1, r2, text, f.b.self.Name, "sample.txt", sha} {
				if strings.Contains(string(cursor), s) {
					t.Fatal("sensitive cursor")
				}
			}
			switch mode {
			case "new_listener":
				c.state.ID = randomID()
				c.save(t)
			case "moved":
				slices.Reverse(c.state.Recent)
				c.save(t)
			case "stale_marker":
				c.state.Started--
				c.save(t)
			case "alert_retry":
				c.state.Attempts++
				c.save(t)
			case "reader_short":
				err = readChatAlerts(ctx, replyWriter(func(b []byte) (int, error) { return len(b) - 1, nil }))
				if err != io.ErrShortWrite || !c.resumeExact(".alerts-seen.json", window.cursor) {
					t.Fatal("partial read advanced cursor")
				}
			}
			seen := map[string]int{}
			marked := map[string]int{}
			size := 0
			for count := 0; count < 3; count++ {
				got := c.read(t)
				for _, m := range got.Messages {
					if m.Text != text {
						t.Fatal("changed preview text")
					}
					size++
					if ref := m.CheckRef; ref != nil {
						if ref.Role != "asker" || ref.ReplyID == r1 && ref.QuestionID != q1 || ref.ReplyID == r2 && ref.QuestionID != q2 {
							t.Fatal("crossed question")
						}
						seen[ref.ReplyID]++
						if ref.AlreadyReturned {
							marked[ref.ReplyID]++
						}
					}
				}
				if !got.More {
					break
				}
			}
			want := 1
			switch mode {
			case "stale_marker", "new_listener", "moved", "write_failed", "unclassified":
				want = 0
			}
			want2 := 0
			if mode == "both_waits" {
				want2 = 1
			}
			if size != len(ids) || seen[r1] != 1 || seen[r2] != 1 || marked[r1] != want || marked[r2] != want2 {
				t.Fatalf("size %d seen %d/%d returned %d/%d expected %d/%d", size, seen[r1], seen[r2], marked[r1], marked[r2], want, want2)
			}
			window, err = c.previewWindow(c.state)
			must(t, err)
			if window.cursor.Returned != [4]stagedReturn{} || window.cursor.Through != int64(len(ids)) {
				t.Fatal("marks outlived the read")
			}
		})
	}
}

func outputOtherForTest(c *taskTestChat, peer, q, r string, live alertState, t *testing.T) error {
	t.Helper()
	return c.checkCommand(t.Context(), stagedWaitArgs(peer, q, "1"), strings.NewReader(stagedWaitFiles), replyWriter(func(b []byte) (int, error) {
		var result stagedResult
		must(t, json.Unmarshal(b, &result))
		if result.ID != r || result.ReplyTo != q {
			t.Fatal("wrong concurrent result")
		}
		c.state = live
		c.save(t)
		return len(b), nil
	}))
}

// Both waits started on a clean window. The other command consumes its
// lone answer before the listener publishes this command's answer.
func TestStagedPreviewSplitWaits(t *testing.T) {
	for _, mode := range []string{"later", "same_text", "short_write", "changed_binding", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			f, sha := stagedWaitFixture(t)
			since := time.Now().Add(-time.Second).UnixMilli()
			const text = "Check line two."
			exchange := func(subject string) (string, string) {
				q, err := f.a.writeCheck(t.Context(), f.code, "ask", "", checkInput{Text: subject, SHA256: sha, stagedAsk: true})
				must(t, err)
				deliver(t, f.x)
				r, err := f.b.writeCheck(t.Context(), f.code, "reply", q.Message.ID, checkInput{Text: text, SHA256: sha, Verdict: "block"})
				must(t, err)
				deliver(t, f.y)
				return q.Message.ID, r.Message.ID
			}
			peer := f.b.self.Name
			q1, r1 := exchange("First question?")
			q2, r2 := exchange("Second question?")
			ids := []string{r1}
			want := map[string]string{r1: q1}
			if mode == "same_text" {
				q3, r3 := exchange("Third question?")
				ids = []string{r3, r1}
				want[r3] = q3
			}
			c := bindCheckChat(t, f.a, testChatID)
			c.state.ID, c.state.Started, c.state.Version = randomID(), since, version
			c.save(t)
			outer := replyWriter(func(b []byte) (int, error) {
				var got stagedResult
				must(t, json.Unmarshal(b, &got))
				if got.ID != r1 || got.ReplyTo != q1 || got.Text != text || got.State != "block" {
					t.Fatal("wrong outer result")
				}
				first := c.state
				must(t, c.queuePreviews(&first, []string{r2}))
				must(t, outputOtherForTest(c, peer, q2, r2, first, t))
				if !c.resumeExact(".alerts-seen.json", previewCursor{Run: first.ID, Through: 1}) {
					t.Fatal("other wait did not finish the first scan")
				}
				must(t, c.queuePreviews(&c.state, ids))
				c.save(t)
				switch mode {
				case "short_write":
					return len(b) - 1, nil
				case "changed_binding":
					t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
				case "revoked":
					must(t, c.policy(peer, Send))
				}
				return len(b), nil
			})
			err := c.checkCommand(t.Context(), stagedWaitArgs(peer, q1, "1"), strings.NewReader(stagedWaitFiles), outer)
			var wantErr error
			if mode == "short_write" {
				wantErr = io.ErrShortWrite
			}
			if err != wantErr {
				t.Fatalf("write error %v, want %v", err, wantErr)
			}
			w, err := c.previewWindow(c.state)
			must(t, err)
			if w.cursor.Through != 1 || !slices.Equal(w.ids, ids) || !c.resumeExact(alertStateFile, c.state) {
				t.Fatal("changed the listener or consumed another arrival")
			}
			if mode == "revoked" || mode == "changed_binding" {
				if w.cursor.Returned != [4]stagedReturn{} {
					t.Fatal("annotated after losing permission")
				}
				return
			}
			c.state.Attempts++
			for _, m := range c.read(t).Messages {
				ref := m.CheckRef
				if ref == nil || m.From != peer || m.Text != text || ref.QuestionID != want[ref.ReplyID] ||
					ref.AlreadyReturned != (ref.ReplyID == r1 && mode != "short_write") {
					t.Fatal("wrong preview or marker", ref)
				}
				delete(want, ref.ReplyID)
			}
			if len(want) > 0 || !c.resumeExact(".alerts-seen.json", previewCursor{Run: c.state.ID, Through: c.state.Arrivals}) {
				t.Fatal("lost an answer or left a marker after reading")
			}
		})
	}
}

// A staged wait with older pending mail may annotate a fresh exact
// receipt. It may never consume the older mail or the fresh answer.
func TestStagedPreviewPendingAtStart(t *testing.T) {
	for _, mode := range []string{"older", "older_read", "short_write", "changed_tail"} {
		t.Run(mode, func(t *testing.T) {
			f, sha := stagedWaitFixture(t)
			since := time.Now().Add(-time.Second).UnixMilli()
			const text = "Check the first line."
			exchange := func(subject string) (string, string) {
				q, err := f.a.writeCheck(t.Context(), f.code, "ask", "", checkInput{Text: subject, SHA256: sha, stagedAsk: true})
				must(t, err)
				deliver(t, f.x)
				r, err := f.b.writeCheck(t.Context(), f.code, "reply", q.Message.ID, checkInput{Text: text, SHA256: sha, Verdict: "block"})
				must(t, err)
				deliver(t, f.y)
				return q.Message.ID, r.Message.ID
			}
			q1, r1 := exchange("First?")
			q2, r2 := exchange("Second?")
			q3, r3 := exchange("Third?")
			c := bindCheckChat(t, f.a, testChatID)
			c.state.ID, c.state.Started, c.state.Version = randomID(), since, version
			must(t, c.queuePreviews(&c.state, []string{r2}))
			c.save(t)
			want := map[string]string{r1: q1, r2: q2}
			var through int64
			got := c.checkCommand(t.Context(), stagedWaitArgs(f.b.self.Name, q1, "1"), strings.NewReader(stagedWaitFiles), replyWriter(func(b []byte) (int, error) {
				if mode == "older_read" {
					older := c.read(t).Messages
					if len(older) != 1 || older[0].CheckRef == nil || older[0].CheckRef.ReplyID != r2 || older[0].CheckRef.AlreadyReturned {
						t.Fatal("lost older item")
					}
					delete(want, r2)
					through++
				}
				if mode == "changed_tail" {
					c.state.Recent = []string{r3}
					delete(want, r2)
					want[r3] = q3
				}
				must(t, c.queuePreviews(&c.state, []string{r1}))
				c.save(t)
				if mode == "short_write" {
					return len(b) - 1, nil
				}
				return len(b), nil
			}))
			var wantErr error
			if mode == "short_write" {
				wantErr = io.ErrShortWrite
			}
			if got != wantErr {
				t.Fatal("unexpected foreground error", got)
			}
			w, err := c.previewWindow(c.state)
			must(t, err)
			if w.cursor.Through != through || len(w.ids) != len(want) {
				t.Fatal("wait consumed a pending answer")
			}
			for _, m := range c.read(t).Messages {
				ref := m.CheckRef
				if ref == nil || m.Text != text || want[ref.ReplyID] != ref.QuestionID ||
					ref.AlreadyReturned != (ref.ReplyID == r1 && (mode == "older" || mode == "older_read")) {
					t.Fatal("wrong preview or marker", ref)
				}
				delete(want, ref.ReplyID)
			}
			if len(want) != 0 {
				t.Fatal("lost preview")
			}
		})
	}
}
