package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInteractiveReviewIsExplicit(t *testing.T) {
	code := newReviewCode()
	accept := []string{"accept", code, "--from", "author", "--require-version", version}
	for _, extra := range [][]string{
		{"--reply-once-approved"},
		{"--reply-once-approved", "--reply-once-approved", "--foreground", "90"},
		{"--new-unbound", "reader", "--foreground", "90", "--reply-once-approved"},
		{"--foreground", "90", "--reply-once-approved", "--text", "approval"},
		{"--foreground", "90", "--reply-once-approved", "--to", "second"},
	} {
		if _, err := parseReviewEntry(append(accept, extra...)); !errors.Is(err, errReviewEntryUsage) {
			t.Fatalf("unexpected flags: %q", extra)
		}
	}
	if _, err := parseReviewEntry([]string{"invite", "--reply-once-approved", "--require-version", version}); err == nil {
		t.Fatal("enabled on invite")
	}
	regular, err := parseReviewEntry(append(accept, "--foreground", "90"))
	must(t, err)
	if regular.replyOnce {
		t.Fatal("enabled by default")
	}
	o, err := parseReviewEntry(append(accept, "--foreground", "90", "--reply-once-approved", "--create-if-missing"))
	must(t, err)
	if !o.replyOnce || o.wait != 90*time.Second || !o.create {
		t.Fatal("lost explicit options")
	}
	file, err := os.CreateTemp(t.TempDir(), "not-a-terminal")
	must(t, err)
	defer file.Close()
	if _, err = openReviewTerminal(file); !errors.Is(err, errReviewTerminal) {
		t.Fatal("ordinary file accepted")
	}
	r, w, err := os.Pipe()
	must(t, err)
	defer r.Close()
	defer w.Close()
	if _, err = openReviewTerminal(r); !errors.Is(err, errReviewTerminal) {
		t.Fatal("generic pipe accepted")
	}
	useHome(t)
	entryHost(t, "")
	if err := reviewEntry(t.Context(), append(accept, "--foreground", "3", "--reply-once-approved", "--create-if-missing"), io.Discard); !errors.Is(err, errReviewUnbound) {
		t.Fatalf("unbound: %v", err)
	}
	entryCount(t, 0)
}

func TestReviewReplyFrame(t *testing.T) {
	code := newReviewCode()
	id := randomID()
	prefix := "{\"question_id\":\"" + id + "\",\"text\":\""
	suffix := "\"}\n"
	text := strings.Repeat("x", maxReviewReplyLine-len(prefix+suffix)-3) + "图"
	frame := prefix + text + suffix
	if got, err := parseReviewReply([]byte(frame), id, code); err != nil || got != text || len(frame) != maxReviewReplyLine {
		t.Fatalf("boundary: %v", err)
	}
	frame = prefix + "ok" + suffix
	for i, line := range []string{
		"", frame[:len(frame)-1], frame + frame, frame + "\n", frame + "next",
		prefix + text + "x" + suffix, prefix + " " + suffix, prefix + code + suffix, prefix + "\\ud800" + suffix,
		prefix + "\\u0003" + suffix, prefix + "\xff" + suffix, prefix + "yes\x04" + suffix,
		strings.Replace(frame, id, randomID(), 1), strings.Replace(frame, "text", "Text", 1),
		strings.Replace(frame, "ok", "ok\",\"question_id\":\""+id, 1),
		strings.Replace(frame, "ok", "no\",\"text\":\"ok", 1),
		strings.Replace(frame, "ok", "ok\",\"to\":\"other", 1),
		strings.Replace(frame, "ok", "ok\",\"file\":\"note.txt", 1),
		strings.Replace(frame, "\"ok\"", "null", 1), strings.Replace(frame, "\"ok\"", "{}", 1),
	} {
		if got, err := parseReviewReply([]byte(line), id, code); !errors.Is(err, errReviewReplyInput) || got != "" {
			t.Fatalf("accepted malformed reply %d", i)
		}
	}
}

type replyFixture struct {
	read          func(context.Context) ([]byte, error)
	armed, closed int
}

func (f *replyFixture) arm() error { f.armed++; return nil }
func (f *replyFixture) readLine(ctx context.Context) ([]byte, error) {
	if f.read == nil {
		return nil, io.EOF
	}
	return f.read(ctx)
}
func (f *replyFixture) close() error { f.closed++; return nil }

func TestInteractiveReviewDoesNotReopen(t *testing.T) {
	useHome(t)
	entryHost(t, entryA)
	a := enterReview(t, "invite", "--create-if-missing")
	entryHost(t, entryB)
	b := enterReview(t, "accept", a.Code, "--from", a.Self, "--create-if-missing")
	opts, err := parseReviewEntry([]string{"accept", a.Code, "--from", a.Self, "--require-version", version, "--foreground", "5", "--reply-once-approved"})
	must(t, err)
	target, err := localChat(true)
	must(t, err)
	var out bytes.Buffer
	terminal := new(replyFixture)
	must(t, opts.interactive(t.Context(), target, terminal, a.Code, &out))
	var v reviewInputPrompt
	must(t, json.Unmarshal(out.Bytes(), &v))
	if !v.Reused || v.Self != b.Self || v.Waiting || v.Question != nil || terminal.armed != 0 || terminal.closed != 1 {
		t.Fatal("re-enabled a prior pairing")
	}
	entryCount(t, 2)
}

func TestInteractiveReplyChecksOriginalPolicyAndQuestion(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	read := startFG(t.Context(), b, "", "read", code, "--foreground", "5")
	awaitFG(t, b, code)
	ask := startFG(t.Context(), a, "Is the first draft safe?", "ask", code, "--to", b.self.Name, "--foreground", "1")
	got := finishFG(t, read)
	finishFG(t, ask)
	if got.Phase != "question_received" {
		t.Fatal("missing question")
	}
	opts, err := parseReviewEntry([]string{"accept", code, "--from", a.self.Name, "--require-version", version, "--foreground", "5", "--reply-once-approved"})
	must(t, err)
	entryHost(t, entryB)
	target, err := localChat(true)
	must(t, err)
	must(t, target.saveIdentity(b))
	local, err := b.reviewAction(t.Context(), reviewRequest{op: "read", key: reviewKey(code), questionOnly: true, foreground: time.Second})
	must(t, err)
	local.Phase = local.reviewPhase()
	v := reviewEntryResult{reviewResult: local, Session: sessionSingle, Version: version}
	if !opts.interactiveQuestion(v) {
		t.Fatal("verified foreground question not eligible")
	}
	for _, change := range []func(*reviewEntryResult){
		func(x *reviewEntryResult) { x.Reused = true }, func(x *reviewEntryResult) { x.Answer = &reviewMail{} },
		func(x *reviewEntryResult) { x.Peer = "other" }, func(x *reviewEntryResult) { x.approvalPolicy = true },
		func(x *reviewEntryResult) { x.Question = nil }, func(x *reviewEntryResult) { x.Role = "asker" },
		func(x *reviewEntryResult) { q := *x.Question; q.foreground = false; x.Question = &q },
	} {
		w := v
		change(&w)
		if opts.interactiveQuestion(w) {
			t.Fatal("ineligible input prompt")
		}
	}
	for _, mode := range []string{"closed", "cancelled", "unbound", "switched", "late", "changed-permission", "blocked"} {
		var out bytes.Buffer
		ctx, cancel := context.WithCancel(t.Context())
		until := time.Now().Add(4 * time.Second)
		terminal := &replyFixture{read: func(ctx context.Context) ([]byte, error) {
			var prompt reviewInputPrompt
			must(t, json.Unmarshal(out.Bytes(), &prompt))
			if !prompt.Waiting || prompt.Question.ID != got.Question.ID || prompt.Peer != a.self.Name || prompt.Deadline <= time.Now().UnixMilli() || prompt.Limit != maxReviewReplyLine {
				t.Fatal("missing exact question")
			}
			if prompt.Deadline != until.Add(-time.Second).UnixMilli() {
				t.Fatal("reply input deadline must reserve one second for sending")
			}
			switch mode {
			case "closed":
				return nil, io.EOF
			case "cancelled":
				cancel()
			case "unbound":
				entryHost(t, "")
			case "switched":
				entryHost(t, entryA)
			case "late":
				return nil, context.DeadlineExceeded
			case "changed-permission":
				must(t, a.policy(b.self.Name, Both))
			case "blocked":
				must(t, b.policy(a.self.Name, Blocked))
			}
			return []byte("{\"question_id\":\"" + prompt.Question.ID + "\",\"text\":\"never sent\"}\n"), nil
		}}
		err = opts.reply(ctx, target, b, terminal, code, v, until, &out)
		cancel()
		entryHost(t, entryB)
		if err == nil || terminal.armed != 1 || len(names(filepath.Join(b.path, "sent"))) != 0 || b.running() {
			t.Fatalf("unexpected write or receiver after %s: %v", mode, err)
		}
	}
}

type pairNoticeWriter struct {
	bytes.Buffer
	stop context.CancelFunc
}

func (w *pairNoticeWriter) Write(b []byte) (int, error) {
	n, e := w.Buffer.Write(b)
	w.stop()
	return n, e
}

func TestInteractiveReviewReportsPairBeforeWaiting(t *testing.T) {
	useHome(t)
	entryHost(t, entryA)
	a := enterReview(t, "invite", "--create-if-missing")
	entryHost(t, entryB)
	target, err := localChat(true)
	must(t, err)
	opts, err := parseReviewEntry([]string{"accept", a.Code, "--from", a.Self, "--require-version", version, "--create-if-missing", "--foreground", "5", "--reply-once-approved"})
	must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	notice := &pairNoticeWriter{stop: cancel}
	tty := new(replyFixture)
	if err = opts.interactive(ctx, target, tty, a.Code, notice); err == nil || ctx.Err() == nil || tty.armed != 0 || tty.closed != 1 {
		t.Fatal("failed to stop after pairing")
	}
	var m map[string]string
	must(t, json.Unmarshal(notice.Bytes(), &m))
	if len(m) != 3 || m["phase"] != "paired" || m["self"] == "" || m["self"] == a.Self || m["peer"] != a.Self {
		t.Fatal("unexpected progress event")
	}
	// A dropped progress stream must not make the next call a fresh claim.
	b := enterReview(t, "accept", a.Code, "--from", a.Self)
	if !b.Reused || b.Self != m["self"] || b.Question != nil || b.Answer != nil {
		t.Fatal("pairing was not preserved")
	}
	entryCount(t, 2)
}
