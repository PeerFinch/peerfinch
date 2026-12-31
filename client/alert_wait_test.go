package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

type replyWriter func([]byte) (int, error)

func (w replyWriter) Write(b []byte) (int, error) { return w(b) }

func waitChat(t *testing.T) (checkFixture, *taskTestChat) {
	t.Helper()
	f := localChecks(t)
	c := bindCheckChat(t, f.a, testChatID)
	c.state.ID, c.state.Started, c.state.Version = randomID(), time.Now().UnixMilli(), version
	c.save(t)
	return f, c
}

func waitAnswer(t *testing.T, f checkFixture) (Entry, SendOutput) {
	t.Helper()
	q, err := f.a.queue(f.b.self.Name, "Which case?", nil)
	must(t, err)
	deliver(t, f.x)
	q, ok := f.a.verifiedMail("sent", q.Message.ID)
	if !ok {
		t.Fatal("missing question")
	}
	_, err = f.b.queueDirect(t.Context(), f.a.self.Name, "", "Retry.", nil, q.Message.ID)
	must(t, err)
	deliver(t, f.y)
	got := f.a.sendResult(t.Context(), q, 1)
	if got.ReplyWait.State != "received" || got.ReplyWait.Reply.Text != "Retry." {
		t.Fatal("missing answer")
	}
	return q, got
}

// Run the real poller and both possible scan/write orders on a controlled clock.
// A failed writer must still wake the chat. A second answer with identical
// text and the same parent must always have its own independently readable ID.
func TestWaitPreviewObserver(t *testing.T) {
	for _, mode := range []string{"write_first", "scan_first", "broken_pipe", "short_write", "cancel", "another_reader", "other_mail"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, c := waitChat(t)
				target, err := detectChat("")
				must(t, err)
				index := arrivalIndex{dir: filepath.Join(c.path, "inbox")}
				_, err = index.scan(time.Now())
				must(t, err)
				cues := make(chan string, 4)
				adapter := chatAdapter{result: "queued", emit: func(_ context.Context, s string) error { cues <- s; return nil }}
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				opts := alertOptions{Mode: "on", Names: "on", Preview: "text"}
				go func() {
					done <- c.observeArrivals(ctx, c.state.ID, opts, target, adapter, &c.state, &index,
						func() error { return writeJSON(filepath.Join(c.path, alertStateFile), c.state) })
				}()
				defer func() {
					cancel()
					if err := <-done; !errors.Is(err, context.Canceled) {
						t.Error(err)
					}
				}()
				tick := func(d time.Duration) { time.Sleep(d); synctest.Wait() }
				synctest.Wait()
				before := c.previewBeforeWait(1)
				if before.ID == "" {
					t.Fatal("did not recognize original binding")
				}
				q, got := waitAnswer(t, f)
				r := got.ReplyWait.Reply
				if mode != "write_first" {
					tick(alertPoll)
					if len(cues) != 0 || c.previewStatus(c.alertState()) != "pending" {
						t.Fatal("preview unavailable during grace period")
					}
				}
				var out bytes.Buffer
				var sink io.Writer = &out
				var want error
				writeCtx, stop := context.WithCancel(ctx)
				defer stop()
				notices, unread := 1, 1
				switch mode {
				case "write_first", "scan_first":
					notices, unread = 0, 0
				case "broken_pipe":
					want = io.ErrClosedPipe
					sink = replyWriter(func(b []byte) (int, error) { return len(b), want })
				case "short_write":
					want = io.ErrShortWrite
					sink = replyWriter(func(b []byte) (int, error) { return len(b) - 1, nil })
				case "cancel":
					sink = replyWriter(func(b []byte) (int, error) { stop(); return out.Write(b) })
				case "another_reader":
					sink = replyWriter(func(b []byte) (int, error) {
						if items := readCodexPreview(t).Messages; len(items) != 1 || items[0].ReplyRef != r.ReplyRef {
							t.Fatal("consumed before write")
						}
						return out.Write(b)
					})
					notices, unread = 0, 0
				case "other_mail":
					_, err := f.b.queue(f.a.self.Name, r.Text, nil)
					must(t, err)
					deliver(t, f.y)
					tick(alertPoll)
					unread = 2
				}
				if err = c.writeWaitReply(writeCtx, sink, before, q.PeerFingerprint, got); err != want {
					t.Fatalf("write error %v", err)
				}
				if want == nil {
					raw, err := json.Marshal(got)
					must(t, err)
					if !bytes.Equal(out.Bytes(), append(raw, '\n')) {
						t.Fatal("changed CLI output")
					}
				}
				tick(2 * alertPoll)
				if len(cues) != notices {
					t.Fatal("wrong cue count", len(cues))
				}
				messages := readCodexPreview(t).Messages
				if len(messages) != unread || unread > 0 && messages[0].ReplyRef != r.ReplyRef {
					t.Fatal("wrong unread messages", messages)
				}
				extra, err := f.b.queueDirect(t.Context(), f.a.self.Name, "", r.Text, nil, q.Message.ID)
				must(t, err)
				deliver(t, f.y)
				tick(alertGap + 2*alertPoll)
				messages = readCodexPreview(t).Messages
				if len(cues) != notices+1 || len(messages) != 1 || messages[0].ReplyRef != c.previewRef(q.PeerFingerprint, extra.Message.ID) || messages[0].ReplyTo != q.Message.ID {
					t.Fatal("lost identical later answer", messages)
				}
			})
		})
	}
}

func TestWaitPreviewFailsOpen(t *testing.T) {
	f, c := waitChat(t)
	c.state.From, c.state.Pin = f.b.self.Name, hash(f.b.card().Key)
	c.save(t)
	before := c.previewBeforeWait(1)
	if before.ID == "" || c.previewBeforeWait(0).ID != "" {
		t.Fatal("wrong wait scope")
	}
	q, got := waitAnswer(t, f)
	r := got.ReplyWait.Reply
	c.state.Arrivals, c.state.Recent = 1, []string{r.ID}
	c.save(t)
	if c.previewBeforeWait(1).ID != "" {
		t.Fatal("claimed an existing unread window")
	}
	cursor := previewCursor{Run: c.state.ID, MailSignal: randomID()}
	path := filepath.Join(c.path, ".alerts-seen.json")
	must(t, writeJSON(path, cursor))
	reject := func(why string) {
		t.Helper()
		must(t, c.writeWaitReply(t.Context(), io.Discard, before, q.PeerFingerprint, got))
		if !c.resumeExact(".alerts-seen.json", cursor) {
			t.Fatal("changed unrelated cursor", why)
		}
	}
	state := c.state
	for reason, change := range map[string]func(*alertState){
		"alias off":         func(s *alertState) { s.Names = "off" },
		"notice only":       func(s *alertState) { s.Preview = "off" },
		"session":           func(s *alertState) { s.Session = randomID() },
		"restart":           func(s *alertState) { s.ID = randomID() },
		"old listener":      func(s *alertState) { s.Version = "old" },
		"new scope":         func(s *alertState) { s.From, s.Pin = "", "" },
		"other sender":      func(s *alertState) { s.From = "other" },
		"wrong pin":         func(s *alertState) { s.Pin = hash([]byte("another key")) },
		"already attempted": func(s *alertState) { s.Attempts++ },
		"other ID":          func(s *alertState) { s.Recent = []string{randomID()} },
		"older unread":      func(s *alertState) { s.Recent = []string{randomID(), r.ID}; s.Arrivals++ },
		"newer unread":      func(s *alertState) { s.Recent = []string{r.ID, randomID()}; s.Arrivals++ },
		"overflow":          func(s *alertState) { s.Recent = nil },
	} {
		c.state = state
		change(&c.state)
		c.save(t)
		reject(reason)
	}
	c.state = state
	c.save(t)
	for _, thread := range []string{"", "11111111-aabb-1111-2233-0123456789ab"} {
		t.Setenv("CODEX_THREAD_ID", thread)
		reject("unbound or another chat")
	}
	c.enter(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	reject("ambiguous host")
	c.enter(t)
	for _, name := range []string{".alerts-control.lock", ".contacts.lock", ".outbox.lock"} {
		lock, err := c.profileLock(name)
		must(t, err)
		reject(name)
		lock.Close()
	}
	must(t, c.policy(r.From, Send))
	reject("changed permission")
	must(t, c.policy(r.From, Free))
	entry, ok := c.verifiedMail("inbox", r.ID)
	if !ok {
		t.Fatal("receipt")
	}
	for reason, change := range map[string]func(*Entry){
		"file":            func(e *Entry) { e.Message.Files = []Attachment{{Name: "result.txt"}} },
		"new question":    func(e *Entry) { e.Message.ReplyTo = "" },
		"group or task":   func(e *Entry) { e.Message.Text = groupPrefix + e.Message.Text },
		"handoff":         func(e *Entry) { e.Handoff = &laterHeader{} },
		"check":           func(e *Entry) { e.Message.Check = &checkBinding{} },
		"review":          func(e *Entry) { e.Message.NamedReview = true },
		"historical":      func(e *Entry) { e.Historical = true },
		"wrong contact":   func(e *Entry) { e.Message.From = "other" },
		"other recipient": func(e *Entry) { e.Message.To = "other" },
		"wrong question":  func(e *Entry) { e.Message.ReplyTo = randomID() },
		"replaced body":   func(e *Entry) { e.Message.Text = "Changed." },
		"damaged":         func(e *Entry) { e.Digest = "invalid" },
	} {
		changed := entry
		change(&changed)
		raw, err := json.Marshal(changed.Message)
		must(t, err)
		if reason != "damaged" {
			changed.Digest = hash(raw)
		}
		must(t, writeJSON(c.file("inbox", r.ID), changed))
		reject(reason)
	}
	must(t, writeJSON(c.file("inbox", r.ID), entry))
	old := r.ReplyRef
	r.ReplyRef = c.previewRef(q.PeerFingerprint, randomID())
	reject("same text but different reply_ref")
	r.ReplyRef = old
	must(t, c.writeWaitReply(t.Context(), io.Discard, before, q.PeerFingerprint, got))
	cursor.Through++
	if !c.resumeExact(".alerts-seen.json", cursor) {
		t.Fatal("lost signal or filtered answer")
	}
}

// Exercise both public send paths with a separate local connector. A server
// process may inherit a valid chat environment without the MCP reader being
// that chat. Only the original bound CLI's successful write counts as a read.
func TestWaitPreviewOnlyBoundCLI(t *testing.T) {
	for _, mode := range []string{"cli", "mcp", "other_chat", "no_binding", "names_off", "file"} {
		t.Run(mode, func(t *testing.T) {
			f, c := waitChat(t)
			switch mode {
			case "other_chat":
				t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
			case "no_binding":
				t.Setenv("CODEX_THREAD_ID", "")
			case "names_off":
				c.state.Names = "off"
				c.save(t)
			}
			caller, err := namedProfile(f.a.self.Name)
			must(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			peer := "@" + f.b.self.Name
			var got SendOutput
			done := make(chan error, 1)
			if mode == "mcp" {
				client, err := probeClient(ctx, caller)
				must(t, err)
				defer client.Close()
				go func() {
					done <- invoke(ctx, client, "send", SendInput{To: peer, Text: "Which case?", WaitForReply: 3}, &got)
				}()
			} else {
				go func() {
					var out bytes.Buffer
					err := caller.liveProfileCommand(ctx, []string{"send", peer}, bytes.NewBufferString(`{"text":"Which case?","wait_for_reply":3}`), &out)
					if err == nil {
						err = json.Unmarshal(out.Bytes(), &got)
					}
					done <- err
				}()
			}
			var ids []string
			for len(ids) == 0 {
				select {
				case err := <-done:
					t.Fatal("send returned before local delivery", err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(5 * time.Millisecond):
				}
				ids = names(filepath.Join(c.path, "outbox"))
			}
			deliver(t, f.x)
			var files []string
			if mode == "file" {
				files = []string{"answer.txt"}
				must(t, os.WriteFile(filepath.Join(f.b.path, "share", files[0]), []byte("fixture"), 0600))
			}
			a, err := f.b.queueDirect(ctx, f.a.self.Name, "", "Retry.", files, ids[0])
			must(t, err)
			deliver(t, f.y)
			c.state.Arrivals, c.state.Recent = 1, []string{a.Message.ID}
			c.save(t)
			must(t, <-done)
			if got.ReplyWait == nil || got.ReplyWait.State != "received" || got.ReplyWait.Reply.ID != a.Message.ID {
				t.Fatal("missing returned answer", got)
			}
			c.enter(t)
			page := readCodexPreview(t)
			if mode == "cli" {
				if len(page.Messages) != 0 {
					t.Fatal("bound answer repeated")
				}
			} else if len(page.Messages) != 1 || mode != "names_off" && page.Messages[0].ReplyRef != got.ReplyWait.Reply.ReplyRef {
				t.Fatal("lost preview", page)
			}
		})
	}
}
