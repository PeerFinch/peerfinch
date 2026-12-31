package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Publish the listener snapshot during the ordinary wait's stdout write.
// Check exact unread IDs even when a different answer has the same text.
func TestWaitPreviewResumeCLI(t *testing.T) {
	for _, mode := range []string{"success", "broken_pipe", "short_write", "cancel", "unbound", "other_chat", "names_off", "plain_wait", "changed_run", "changed_policy", "damaged_parent", "different_answer", "older_mail", "newer_mail", "prior_unread", "reader_race"} {
		t.Run(mode, func(t *testing.T) {
			f, c := waitChat(t)
			q, got := waitAnswer(t, f)
			answer := got.ReplyWait.Reply
			wanted := []string{answer.ID}
			publish := func(ids ...string) {
				t.Helper()
				c.state.Arrivals, c.state.Recent = int64(len(ids)), ids
				c.save(t)
			}
			extra := func(parent string) string {
				t.Helper()
				other, err := f.b.queueDirect(t.Context(), c.self.Name, "", answer.Text, nil, parent)
				must(t, err)
				deliver(t, f.y)
				return other.Message.ID
			}
			args := []string{"@" + f.b.self.Name, "90", "--reply-to", q.Message.ID}
			var prior string
			switch mode {
			case "unbound":
				t.Setenv("CODEX_THREAD_ID", "")
			case "other_chat":
				t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
			case "names_off":
				c.state.Names = "off"
				c.save(t)
			case "plain_wait":
				args = args[:2]
			case "prior_unread":
				prior = extra("")
				publish(prior)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var wantErr error
			wrote := false
			writer := replyWriter(func(data []byte) (int, error) {
				var h History
				must(t, json.Unmarshal(data, &h))
				if wrote || len(h.Messages) != 1 || h.Messages[0].ID != answer.ID || h.Messages[0].ReplyTo != q.Message.ID {
					t.Fatal("unexpected wait result", h)
				}
				wrote = true
				ids := []string{answer.ID}
				switch mode {
				case "success":
					wanted = nil
				case "broken_pipe":
					wantErr = io.ErrClosedPipe
				case "short_write":
					wantErr = io.ErrShortWrite
				case "cancel":
					cancel()
				case "changed_run":
					c.state.ID = randomID()
				case "changed_policy":
					must(t, c.policy(f.b.self.Name, Send))
				case "damaged_parent":
					q.Digest = "invalid"
					must(t, writeJSON(c.file("sent", q.Message.ID), q))
				case "different_answer":
					wanted = []string{extra(q.Message.ID)}
					ids = wanted
				case "older_mail":
					wanted = []string{extra(""), answer.ID}
					ids = wanted
				case "newer_mail":
					wanted = []string{answer.ID, extra("")}
					ids = wanted
				case "prior_unread":
					wanted = []string{prior, answer.ID}
					ids = wanted
				case "reader_race":
					publish(answer.ID)
					if m := readCodexPreview(t).Messages; len(m) != 1 || m[0].ReplyRef != answer.ReplyRef {
						t.Fatal("read before the CLI wrote")
					}
					wanted = []string{extra(q.Message.ID)}
					ids = []string{answer.ID, wanted[0]}
				}
				publish(ids...)
				if mode == "short_write" {
					return len(data) - 1, nil
				}
				return len(data), wantErr
			})
			if err := c.waitCommand(ctx, args, writer); err != wantErr || !wrote {
				t.Fatalf("CLI write %v", err)
			}
			c.enter(t)
			w, err := c.previewWindow(c.state)
			must(t, err)
			if !slices.Equal(w.ids, wanted) {
				t.Fatal("wrong remaining preview IDs", w.ids, wanted)
			}
			if len(names(filepath.Join(c.path, "sent"))) != 1 {
				t.Fatal("waiting sent another question")
			}
		})
	}
}

func TestWaitPreviewResumeKeepsFiles(t *testing.T) {
	for _, side := range []string{"question", "answer"} {
		t.Run(side, func(t *testing.T) {
			f, c := waitChat(t)
			var questionFiles, answerFiles []string
			p := f.a
			if side == "question" {
				questionFiles = []string{"test.txt"}
			} else {
				answerFiles = []string{"test.txt"}
				p = f.b
			}
			must(t, os.WriteFile(filepath.Join(p.path, "share", "test.txt"), []byte("local fixture"), 0600))
			q, err := f.a.queue(f.b.self.Name, "Which case?", questionFiles)
			must(t, err)
			deliver(t, f.x)
			a, err := f.b.queueDirect(t.Context(), c.self.Name, "", "Retry.", answerFiles, q.Message.ID)
			must(t, err)
			deliver(t, f.y)
			sink := replyWriter(func(data []byte) (int, error) {
				var h History
				must(t, json.Unmarshal(data, &h))
				if len(h.Messages) != 1 || h.Messages[0].ID != a.Message.ID {
					t.Fatal("wrong answer")
				}
				c.state.Arrivals, c.state.Recent = 1, []string{a.Message.ID}
				c.save(t)
				return len(data), nil
			})
			must(t, c.waitCommand(t.Context(), []string{f.b.self.Name, "1", "--reply-to", q.Message.ID}, sink))
			if m := readCodexPreview(t).Messages; len(m) != 1 || m[0].ReplyTo != q.Message.ID {
				t.Fatal("file preview consumed")
			}
		})
	}
}
