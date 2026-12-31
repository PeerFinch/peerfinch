package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func foregroundArgs(a, b *Profile, seconds, id string) []string {
	return []string{"as", a.self.Name, "wait", "@" + b.self.Name, seconds, "--reply-to", id, "--foreground"}
}

func foregroundResult(t *testing.T, a, b *Profile, seconds, id string) foregroundWaitResult {
	t.Helper()
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), foregroundArgs(a, b, seconds, id), nil, &out))
	if strings.Contains(out.String(), "NO_EXPORT") || strings.Contains(out.String(), a.path) {
		t.Fatal("disclosed other mail, the original question or a local path")
	}
	var v foregroundWaitResult
	must(t, json.Unmarshal(out.Bytes(), &v))
	if v.ParentDelivery == nil || v.ParentDelivery.ID != id || v.ParentDelivery.To != b.self.Name ||
		v.ParentDelivery.State != "delivered" || v.Running == nil || v.Messages == nil || v.ReceiverNotice == "" {
		t.Fatal("missing receipt or receiver state", v)
	}
	if len(v.Messages) > 1 || len(v.Messages) == 1 && (v.Messages[0].ReplyTo != id || v.Messages[0].From != b.self.Name) {
		t.Fatal("wrong reply", v)
	}
	return v
}

func TestForegroundWaitSavedFilesAndPreview(t *testing.T) {
	a, b := localReviewers(t)
	q := savedAsked(t, a, b, 500)
	legacy, ok := a.verifiedMail("sent", q)
	if !ok {
		t.Fatal("missing saved question")
	}
	legacy.Route = ""
	must(t, writeJSON(a.file("sent", q), legacy))
	followPost(t, a, b, 501, 900, "")
	followPost(t, a, b, 500, 901, randomID())
	followPost(t, a, b, 1, 1, q)
	r := followPost(t, a, b, 1, 2, q, func(e *Entry) {
		e.Message.Text = ""
		e.Message.Files = []Attachment{{Name: "reply.txt", Bytes: []byte("NO_EXPORT bytes")}}
	})
	// An invalid route would fail if even the setup for a new dial ran.
	t.Setenv("PEERFINCH_ROUTE", "invalid")
	before := taskHistoryDisk(t, a)
	got := foregroundResult(t, a, b, "60", q)
	if got.ForegroundStatus != "saved" || *got.Running || len(got.Messages) != 1 || got.Messages[0].ID != r ||
		len(got.Messages[0].Files) != 1 || got.Messages[0].Files[0].Name != "reply.txt" ||
		!reflect.DeepEqual(before, taskHistoryDisk(t, a)) {
		t.Fatal("did not return latest saved file without writes", got)
	}

	f, chat := waitChat(t)
	root := askWithWait(t, f.a, f.b, "")
	deliver(t, f.x)
	note, err := f.b.queue(f.a.self.Name, "NO_EXPORT prior", nil)
	must(t, err)
	deliver(t, f.y)
	reply, err := f.b.queueDirect(t.Context(), f.a.self.Name, "", "Use case 2.", nil, root.Message.ID)
	must(t, err)
	deliver(t, f.y)
	chat.state.Arrivals, chat.state.Recent = 2, []string{note.Message.ID, reply.Message.ID}
	chat.save(t)
	before = taskHistoryDisk(t, f.a)
	got = foregroundResult(t, f.a, f.b, "20", root.Message.ID)
	if got.ForegroundStatus != "saved" || !*got.Running || len(got.Messages) != 1 ||
		got.Messages[0].ReplyRef != f.a.previewRef(root.PeerFingerprint, reply.Message.ID) || !reflect.DeepEqual(before, taskHistoryDisk(t, f.a)) {
		t.Fatal("changed the receiver or preview", got)
	}
	w, err := chat.previewWindow(chat.state)
	must(t, err)
	if !slices.Equal(w.ids, chat.state.Recent) {
		t.Fatal("consumed preview", w.ids)
	}
}

func TestForegroundWaitLoopback(t *testing.T) {
	a, b := localReviewers(t)
	t.Setenv("PEERFINCH_CONNECT", "http://127.0.0.1:1")
	t.Setenv("PEERFINCH_ROUTE", "auto")
	q := askWithWait(t, a, b, "")
	send := historyLink(t, a, b, false)
	send.via, send.replies = "local", true
	deliver(t, send)
	original := reviewBytes(t, a.file("sent", q.Message.ID))
	note, err := b.queue(a.self.Name, "NO_EXPORT prior", nil)
	must(t, err)
	// Force queue order even if both messages share one clock tick.
	var prior Pending
	must(t, readJSON(b.file("outbox", note.Message.ID), &prior))
	prior.FirstSeen--
	must(t, writeJSON(b.file("outbox", note.Message.ID), prior))
	answer, err := b.queueDirect(t.Context(), a.self.Name, "", "Try a timeout.", nil, q.Message.ID)
	must(t, err)
	r, err := currentRoute()
	must(t, err)
	lk, err := b.endpointLock()
	must(t, err)
	defer lk.Close()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); b.serve(ctx, r) }()
	defer func() { stop(); <-done }()
	got := foregroundResult(t, a, b, "6", q.Message.ID)
	if got.ForegroundStatus != "temporary_stopped" || *got.Running || a.running() || !b.running() ||
		len(got.Messages) != 1 || got.Messages[0].ID != answer.Message.ID || got.Messages[0].Text != "Try a timeout." ||
		!a.regularMessage("inbox", note.Message.ID) || !strings.Contains(got.ReceiverNotice, "authorized mail") {
		t.Fatal("failed to receive the specific reply and release only our lock", got)
	}
	if !bytes.Equal(original, reviewBytes(t, a.file("sent", q.Message.ID))) ||
		len(names(filepath.Join(a.path, "sent"))) != 1 || len(names(filepath.Join(a.path, "outbox"))) != 0 {
		t.Fatal("modified or resent the question")
	}
	for _, f := range []string{startFile, readyFile, connectorFile, alertRequestFile, ".routes.json"} {
		if _, err := os.Lstat(filepath.Join(a.path, f)); !os.IsNotExist(err) {
			t.Fatal("left behind a receiver or an alert", f)
		}
	}
}

func TestForegroundWaitStrictArguments(t *testing.T) {
	a, b := localReviewers(t)
	id := savedAsked(t, a, b, 100)
	reject := func(args ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := a.waitCommand(t.Context(), args, &out); !errors.Is(err, errForegroundWaitUse) || out.Len() != 0 {
			t.Fatal("accepted malformed wait", args, err)
		}
	}
	before := taskHistoryDisk(t, a)
	for _, n := range []string{"", "0", "61", "-1", "+1", "01", "1.0", " 1", "1 ", "9999999999999999999999"} {
		reject("editor", n, "--reply-to", id, "--foreground")
	}
	for _, peer := range []string{"", "builder", "@builder", "Editor", "@@editor", "--mine", "friend/editor", " editor"} {
		reject(peer, "1", "--reply-to", id, "--foreground")
	}
	reject("--foreground")
	reject("editor", "--reply-to", id, "--foreground")
	reject("editor", "1", id, "--foreground")
	reject("editor", "1", "--reply-to", "ref:"+id, "--foreground")
	reject("editor", "1", "--foreground", "--reply-to", id)
	reject("editor", "1", "--reply-to", id, "--foreground", "--foreground")
	reject("editor", "1", "--reply-to", id, "--foreground", "1")
	if !reflect.DeepEqual(before, taskHistoryDisk(t, a)) {
		t.Fatal("malformed invocation touched profile")
	}
}

// The synthetic remote peer never leaves loopback. Holding the handshake
// open lets a test change the profile after the first authenticated scope
// check, and catches a second dial or a premature return before cancellation.
func waitProbe(t *testing.T) (*Profile, *Profile, string, <-chan struct{}, *atomic.Int32) {
	t.Helper()
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("PEERFINCH_ROUTE", "relay")
	t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", "http://127.0.0.1:1")
	a := newOwned(t, "lin")
	b, err := initProfile(t.TempDir(), "wang")
	must(t, err)
	must(t, a.add(b.card()))
	must(t, a.add(cloudCard(t, "third")))
	q := savedAsked(t, a, b, 100)
	var once sync.Once
	var requests atomic.Int32
	seen := make(chan struct{})
	room, _ := pairID(a.card(), b.card())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		if req.URL.Path != "/v1/link" || req.Header.Get("X-Peerfinch-Pair") != room {
			t.Error("unexpected endpoint or contact")
		}
		once.Do(func() { close(seen) })
		select {
		case <-req.Context().Done():
		case <-time.After(5 * time.Second):
			t.Error("handshake outlived wait")
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("PEERFINCH_CONNECT", server.URL)
	return a, b, q, seen, &requests
}

func TestForegroundWaitOrdinaryAndExisting(t *testing.T) {
	a, b, q, _, requests := waitProbe(t)
	var out bytes.Buffer
	args := foregroundArgs(a, b, "1", q)
	before := taskHistoryDisk(t, a)
	must(t, selectAgent(t.Context(), args[:len(args)-1], nil, &out))
	var plain History
	must(t, json.Unmarshal(out.Bytes(), &plain))
	if plain.Running == nil || *plain.Running || len(plain.Messages) != 0 || requests.Load() != 0 ||
		!reflect.DeepEqual(before, taskHistoryDisk(t, a)) || strings.Contains(out.String(), "foreground_status") {
		t.Fatal("ordinary wait started receiving")
	}
	lk, err := a.endpointLock()
	must(t, err)
	t.Setenv("PEERFINCH_ROUTE", "invalid")
	got := foregroundResult(t, a, b, "1", q)
	if got.ForegroundStatus != "existing_receiver" || !*got.Running || !a.running() || requests.Load() != 0 {
		t.Fatal("took over existing receiver", got)
	}
	must(t, lk.Close())
	t.Setenv("PEERFINCH_ROUTE", "relay")
	got = foregroundResult(t, a, b, "1", q)
	if got.ForegroundStatus != "temporary_stopped" || *got.Running || len(got.Messages) != 0 ||
		a.running() || requests.Load() != 1 || !strings.Contains(got.ReceiverNotice, "Do not resend") {
		t.Fatal("wrong timeout result", got, requests.Load())
	}
}

func TestForegroundWaitAbort(t *testing.T) {
	for _, reason := range []string{"cancel", "policy", "key", "chat", "marker", "question", "identity", "simultaneous"} {
		t.Run(reason, func(t *testing.T) {
			a, b, id, seen, requests := waitProbe(t)
			ctx, stop := context.WithTimeout(t.Context(), 4*time.Second)
			defer stop()
			done := make(chan error, 1)
			var out bytes.Buffer
			go func() { done <- selectAgent(ctx, foregroundArgs(a, b, "3", id), nil, &out) }()
			select {
			case <-seen:
			case err := <-done:
				t.Fatal("wait never connected", err)
			case <-ctx.Done():
				t.Fatal("no connection attempt")
			}
			if !a.running() {
				t.Fatal("connected without endpoint lock")
			}
			switch reason {
			case "cancel":
				stop()
			case "policy":
				must(t, a.policy(b.self.Name, Both))
			case "key":
				must(t, writeJSON(a.file("contacts", b.self.Name), Contact{cloudCard(t, b.self.Name), Free}))
			case "chat":
				t.Setenv("CODEX_THREAD_ID", testChatID)
			case "marker":
				must(t, os.Remove(a.file(questionFolder, id)))
			case "question":
				e, ok := a.verifiedMail("sent", id)
				if !ok {
					t.Fatal("missing question")
				}
				e.Message.Text = "changed"
				storePageEntry(t, a, "sent", e)
				e, _ = a.verifiedMail("sent", id)
				must(t, writeJSON(a.file(questionFolder, id), a.questionStamp(e)))
			case "identity":
				must(t, os.Remove(filepath.Join(a.path, "identity.json")))
			case "simultaneous":
				short, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
				defer cancel()
				err := selectAgent(short, foregroundArgs(a, b, "2", id), nil, io.Discard)
				if !errors.Is(err, context.DeadlineExceeded) || !a.running() {
					t.Fatal("second wait stopped the first", err)
				}
				stop()
			}
			if err := <-done; err == nil || out.Len() != 0 || requests.Load() != 1 || a.running() {
				t.Fatal("wait continued on changed authorization or left receiver behind", err, requests.Load())
			}
		})
	}
}

func TestForegroundWaitRejectsUnverifiedQuestion(t *testing.T) {
	for _, kind := range []string{"missing stamp", "wrong stamp", "duplicate", "tampered", "review", "legacy review",
		"historical", "handoff", "foreground review", "group", "file", "reply", "wrong peer", "wrong key",
		"wrong route", "no reply support", "queued", "lost receipt", "pending", "outbox", "cancelled", "decisions",
		"blocked", "approval", "unbound", "other chat", "damaged inbox", "damaged reply", "unknown receiver"} {
		t.Run(kind, func(t *testing.T) {
			a, b := localReviewers(t)
			id := savedAsked(t, a, b, 100)
			q, ok := a.verifiedMail("sent", id)
			if !ok {
				t.Fatal("missing question")
			}
			switch kind {
			case "missing stamp":
				must(t, os.Remove(a.file(questionFolder, id)))
			case "wrong stamp":
				must(t, writeJSON(a.file(questionFolder, id), strings.Repeat("b", 64)))
			case "duplicate":
				must(t, writeJSON(a.file("inbox", id), q))
			case "tampered":
				q.Message.Text += "changed"
				must(t, writeJSON(a.file("sent", id), q))
			case "legacy review":
				dir := filepath.Join(a.owner, reviewMailDir)
				must(t, os.MkdirAll(dir, 0700))
				must(t, os.WriteFile(filepath.Join(dir, id), []byte("damaged"), 0600))
			case "pending", "outbox", "cancelled", "decisions":
				must(t, writeJSON(a.file(kind, id), true))
			case "blocked", "approval":
				policy := Blocked
				if kind == "approval" {
					policy = Send
				}
				must(t, a.policy(b.self.Name, policy))
			case "unbound", "other chat":
				t.Setenv("CODEX_THREAD_ID", testChatID)
				if kind == "other chat" {
					must(t, b.rememberHere(t.Context(), io.Discard))
				}
			case "damaged inbox":
				must(t, os.WriteFile(a.file("inbox", randomID()), []byte("{"), 0600))
			case "damaged reply":
				answer := followPost(t, a, b, 101, 102, id)
				e, _ := a.verifiedMail("inbox", answer)
				e.Message.Text += "changed"
				must(t, writeJSON(a.file("inbox", answer), e))
			case "unknown receiver":
				must(t, os.Mkdir(filepath.Join(a.path, endpointLockFile), 0700))
			default:
				switch kind {
				case "review":
					q.Message.NamedReview = true
				case "historical":
					q.Historical = true
				case "handoff":
					q.Handoff = &laterHeader{}
				case "foreground review":
					q.Foreground = true
				case "group":
					q.Message.Text = groupPrefix + "data"
				case "file":
					q.Message.Files = []Attachment{{Name: "file.txt", Bytes: []byte("data")}}
				case "reply":
					q.Message.ReplyTo = randomID()
				case "wrong peer":
					q.Message.To = "third"
				case "wrong key":
					q.PeerFingerprint = hash(a.card().Key)
				case "wrong route":
					q.Route = "other"
				case "no reply support":
					q.Replies = false
				case "queued":
					q.State = "queued"
				case "lost receipt":
					q.State = "awaiting_receipt"
				default:
					t.Fatal(kind)
				}
				// Even a matching stamp cannot turn an ineligible send into a question.
				raw, err := json.Marshal(q.Message)
				must(t, err)
				q.Digest = hash(raw)
				must(t, writeJSON(a.file("sent", id), q))
				must(t, writeJSON(a.file(questionFolder, id), a.questionStamp(q)))
			}
			before := taskHistoryDisk(t, a)
			var out bytes.Buffer
			err := selectAgent(t.Context(), foregroundArgs(a, b, "1", id), nil, &out)
			if err == nil || out.Len() != 0 || !reflect.DeepEqual(before, taskHistoryDisk(t, a)) {
				t.Fatal("unverified request touched profile or returned mail", err)
			}
		})
	}
}

func TestForegroundWaitDirectory(t *testing.T) {
	a, b, id, _, requests := waitProbe(t)
	must(t, os.Remove(a.file("contacts", b.self.Name)))
	d := readyRemoteDirectory(t, a, b.card(), nil)
	followPost(t, a, b, 101, 102, id, func(e *Entry) { e.Message.Text = "Reply" })
	if got := foregroundResult(t, a, b, "1", id); got.ForegroundStatus != "saved" || len(got.Messages) != 1 {
		t.Fatal("lost saved remote reply", got)
	}
	now, device := d.Synced, d.Device
	for _, kind := range []string{"expired", "wrong device", "signed out"} {
		d.Synced, d.Device = now, device
		switch kind {
		case "expired":
			d.Synced -= cloudLease.Milliseconds() + 1
		case "wrong device":
			d.Device = randomID()
		case "signed out":
			must(t, os.Remove(filepath.Join(a.owner, credentialPath)))
		}
		must(t, writeJSON(filepath.Join(a.owner, directoryPath), d))
		var out bytes.Buffer
		if err := selectAgent(t.Context(), foregroundArgs(a, b, "1", id), nil, &out); err == nil || out.Len() > 0 || requests.Load() != 0 {
			t.Fatal("stale directory used or refreshed", kind)
		}
	}
}

func TestForegroundWaitNeverTakesOver(t *testing.T) {
	a, b, id, _, requests := waitProbe(t)
	lock, err := a.endpointLock()
	must(t, err)
	// Exit between observing the existing receiver and scanning the inbox.
	// Invalid route settings prove that the command never tried to start.
	t.Setenv("PEERFINCH_ROUTE", "invalid")
	ctx := chatChoiceDuringRead{Context: t.Context(), choose: sync.OnceFunc(func() { must(t, lock.Close()) })}
	var out bytes.Buffer
	must(t, selectAgent(ctx, foregroundArgs(a, b, "1", id), nil, &out))
	var got foregroundWaitResult
	must(t, json.Unmarshal(out.Bytes(), &got))
	if got.ForegroundStatus != "existing_receiver" || got.Running == nil || *got.Running || requests.Load() != 0 {
		t.Fatal("took over a stopped receiver", got)
	}
}

func TestForegroundWaitPublicationDuringScan(t *testing.T) {
	a, b, id, _, requests := waitProbe(t)
	c, err := a.get(b.self.Name)
	must(t, err)
	binding, err := a.waitBinding(c)
	must(t, err)
	q, err := a.savedWaitQuestion(t.Context(), b.self.Name, hash(c.Key), id)
	must(t, err)
	followPost(t, a, b, 101, 102, "")
	// Publish immediately after the first directory snapshot. This is the
	// final receipt of a previous owner whose lock is now available.
	var reply string
	w := foregroundWait{p: a, peer: c, binding: binding, id: id, pin: q.PeerFingerprint, digest: q.Digest}
	w.index = waitIndex{strict: true, match: func(e Entry) bool {
		if reply == "" {
			reply = followPost(t, a, b, 103, 104, id)
		}
		return e.Message.ReplyTo == id
	}}
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	status, answer, err := w.run(ctx, reviewRunning(a), 1)
	must(t, err)
	if status != "saved" || answer.Message.ID != reply || requests.Load() != 0 || a.running() {
		t.Fatal("started despite a saved reply or reported a stale receiver", status)
	}
	// A deadline may also interrupt a scan just after a candidate header.
	// The final read after shutdown must still be able to verify that body.
	interrupted, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.index = waitIndex{strict: true, match: func(e Entry) bool {
		if e.Message.ReplyTo == id {
			cancel()
			return true
		}
		return false
	}}
	_, _ = w.answer(interrupted)
	again, err := w.answer(t.Context())
	must(t, err)
	if again.Message.ID != reply {
		t.Fatal("lost a reply at the deadline")
	}
}

func TestForegroundWaitInitialReadBudget(t *testing.T) {
	a, b, id, _, requests := waitProbe(t)
	c, err := a.get(b.self.Name)
	must(t, err)
	binding, err := a.waitBinding(c)
	must(t, err)
	q, err := a.savedWaitQuestion(t.Context(), b.self.Name, hash(c.Key), id)
	must(t, err)
	r := followPost(t, a, b, 101, 102, id)
	w := foregroundWait{p: a, peer: c, binding: binding, id: id, pin: q.PeerFingerprint, digest: q.Digest}
	// Simulate slow local storage without constructing a large test profile.
	var slow sync.Once
	w.index = waitIndex{strict: true, match: func(e Entry) bool {
		slow.Do(func() { time.Sleep(1100 * time.Millisecond) })
		return e.Message.ReplyTo == id
	}}
	status, answer, err := w.run(t.Context(), reviewRunning(a), 1)
	must(t, err)
	if status != "saved" || answer.Message.ID != r || requests.Load() != 0 {
		t.Fatal("lost a saved answer during a slow local read")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.index = waitIndex{strict: true, match: func(Entry) bool { cancel(); return false }}
	if _, _, err := w.run(ctx, reviewRunning(a), 1); !errors.Is(err, context.Canceled) || requests.Load() != 0 {
		t.Fatal("caller cancellation during initial scan was ignored", err)
	}
}

func TestForegroundWaitDisconnectAfterReply(t *testing.T) {
	a, b := localReviewers(t)
	id := savedAsked(t, a, b, 100)
	c, err := a.get(b.self.Name)
	must(t, err)
	binding, err := a.waitBinding(c)
	must(t, err)
	q, err := a.savedWaitQuestion(t.Context(), b.self.Name, hash(c.Key), id)
	must(t, err)
	w := foregroundWait{p: a, peer: c, binding: binding, id: id, pin: q.PeerFingerprint, digest: q.Digest}
	w.index = waitIndex{strict: true, match: func(e Entry) bool { return e.Message.ReplyTo == id }}
	lk, err := a.endpointLock()
	must(t, err)
	defer lk.Close()
	r := followPost(t, a, b, 101, 102, id)
	path := a.file("inbox", r)
	must(t, os.Rename(path, path+".draft"))
	ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	var calls atomic.Int32
	status, answer, err := w.observe(ctx, func(life context.Context) {
		if calls.Add(1) != 1 || os.Rename(path+".draft", path) != nil {
			t.Error("extra dial or failed arrival")
		}
		// Disconnect immediately after saving. A retry would be unnecessary.
	})
	must(t, err)
	if calls.Load() != 1 || status != "temporary_stopped" || answer.Message.ID != r {
		t.Fatal("retried after saving", calls.Load(), status)
	}
}

// Some directory timestamps can remain unchanged across multiple arrivals.
// Even with the link held open the fallback scan must find a saved reply.
func TestForegroundWaitCoarseDirectoryTime(t *testing.T) {
	a, b := localReviewers(t)
	id := savedAsked(t, a, b, 100)
	c, err := a.get(b.self.Name)
	must(t, err)
	binding, err := a.waitBinding(c)
	must(t, err)
	q, err := a.savedWaitQuestion(t.Context(), b.self.Name, hash(c.Key), id)
	must(t, err)
	w := foregroundWait{p: a, peer: c, binding: binding, id: id, pin: q.PeerFingerprint, digest: q.Digest}
	w.index = waitIndex{strict: true, match: func(e Entry) bool { return e.Message.ReplyTo == id }}
	lk, err := a.endpointLock()
	must(t, err)
	defer lk.Close()
	r := followPost(t, a, b, 101, 102, id)
	path := a.file("inbox", r)
	must(t, os.Rename(path, path+".draft"))
	inbox := filepath.Dir(path)
	stamp, err := os.Stat(inbox)
	must(t, err)
	ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	start := time.Now()
	status, answer, err := w.observe(ctx, func(life context.Context) {
		if os.Rename(path+".draft", path) != nil || os.Chtimes(inbox, stamp.ModTime(), stamp.ModTime()) != nil {
			t.Error("failed to simulate a coarse filesystem clock")
		}
		<-life.Done()
	})
	must(t, err)
	if status != "temporary_stopped" || answer.Message.ID != r {
		t.Fatal("lost reply with unchanged directory time")
	}
	t.Logf("found with unchanged timestamp in %v", time.Since(start))
}
