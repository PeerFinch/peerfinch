//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const resumeThread = "11111111-1111-4111-8111-111111111199"

func withReplyInput(a *Profile, peer, id string) string {
	return strings.TrimSuffix(handoffFixture, "}") + fmt.Sprintf(",\"self\":%q,\"peer\":%q,\"sent_id\":%q}", a.self.Name, "@"+peer, id)
}

func replySetup(t *testing.T) (checkFixture, string) {
	t.Helper()
	f := localChecks(t)
	t.Chdir(t.TempDir())
	t.Setenv("CODEX_THREAD_ID", testChatID)
	target, err := detectChat("")
	must(t, err)
	must(t, target.saveIdentity(f.a))
	e, err := f.a.queue(f.b.self.Name, "Is a retry safe?", nil)
	must(t, err)
	deliver(t, f.x)
	return f, e.Message.ID
}

func linkReply(t *testing.T, q string) string {
	t.Helper()
	r, err := runHandoff(t, q, "save", "--here", "--reply", "--approved")
	must(t, err)
	if r.State != "saved" || !r.HasReplyLink || r.Reply != nil || r.Note != nil || !strings.Contains(r.PasteZH, handoffReplyGuide) || !strings.Contains(r.PasteEN, handoffReplyGuide) {
		t.Fatal("no private linked receipt")
	}
	return r.Code
}

func readLinkedReply(t *testing.T, code, state string) handoffResult {
	t.Helper()
	r, err := runHandoff(t, "", "open", code, "--reply", "--approved")
	must(t, err)
	if r.State != "open" || !r.HasReplyLink || r.Reply == nil || r.Reply.State != state || r.Note == nil {
		t.Fatalf("expected %s, got %+v", state, r.Reply)
	}
	if state == "unavailable" && *r.Reply != (handoffReplyResult{State: state}) {
		t.Error("a failed lookup revealed metadata")
	}
	return r
}

func TestHandoffReplyExactThreadInFreshSession(t *testing.T) {
	f, id := replySetup(t)
	other, err := f.a.queue(f.b.self.Name, "Is a retry safe?", nil)
	must(t, err)
	deliver(t, f.x)
	code := linkReply(t, withReplyInput(f.a, f.b.self.Name, id))
	if r := readLinkedReply(t, code, "no_saved_reply"); r.Reply.SentID != id || r.Reply.Text != "" {
		t.Fatal("empty inbox not distinguished")
	}
	send := func(parent, text string) string {
		t.Helper()
		e, err := f.b.queueDirect(t.Context(), f.a.self.Name, "", text, nil, parent)
		must(t, err)
		deliver(t, f.y)
		return e.Message.ID
	}
	_, err = f.b.editSelfAlias(t.Context(), AliasEdit{Action: "set-self", Agent: "项目验收"})
	must(t, err)
	wanted := send(id, "Only after the key is saved.")
	send(other.Message.ID, "NEVER_INCLUDE_OTHER_ANSWER")
	send("", "NEVER_INCLUDE_DIRECT")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	target, err := detectChat("")
	must(t, err)
	unbound := func() {
		t.Helper()
		p, err := target.identity()
		must(t, err)
		if p != nil {
			t.Fatal("silently rebound reader")
		}
	}
	unbound()
	dir, err := handoffDir(false)
	must(t, err)
	meta, err := os.ReadFile(handoffReplyPath(dir, code))
	must(t, err)
	for _, secret := range []string{testChatID, "Only after", "Is a retry", "NO_EXPORT", wanted} {
		if bytes.Contains(meta, []byte(secret)) {
			t.Error("local pointer duplicated content")
		}
	}
	for _, args := range [][]string{{"here", "--approved"}, {"open", code, "--approved"}} {
		r, err := runHandoff(t, "", args...)
		must(t, err)
		data, err := json.Marshal(r)
		must(t, err)
		if !bytes.Contains(data, []byte("has_reply_link")) || r.Reply != nil {
			t.Error("implicit lookup")
		}
		for _, s := range []string{id, wanted, "Only after", "项目验收", f.a.self.Name, f.b.self.Name} {
			if bytes.Contains(data, []byte(s)) {
				t.Error("ordinary discovery disclosed mailbox metadata")
			}
		}
	}
	_, err = runHandoff(t, reportFixture, "report", code, "--approved")
	must(t, err)
	for range 2 {
		r := readLinkedReply(t, code, "received")
		data, err := json.Marshal(r)
		must(t, err)
		if r.Reply.From != f.b.self.Name || r.Reply.DisplayName != "项目验收" || r.Reply.ID != wanted || r.Reply.SentID != id || r.Reply.Text != "Only after the key is saved." || r.Reply.ReceivedAt <= 0 || len(r.Reports) != 1 || bytes.Contains(data, []byte("NEVER_INCLUDE")) {
			t.Fatal("picked wrong message or lost appended report")
		}
	}
	unbound()
}

func TestHandoffReplyConsentAndContinuity(t *testing.T) {
	f, id := replySetup(t)
	input := withReplyInput(f.a, f.b.self.Name, id)
	for _, args := range [][]string{{"save", "--reply", "--approved"}, {"save", "--here", "--approved"}, {"save", "--here", "--reply"}, {"save", "--reply", "--reply", "--here", "--approved"}} {
		if _, err := runHandoff(t, input, args...); err == nil {
			t.Error("permissive flags")
		}
	}
	queued, err := f.a.queue(f.b.self.Name, "Still pending?", nil)
	must(t, err)
	for _, q := range []string{handoffFixture, strings.Replace(input, "@", "", 1), strings.Replace(input, id, randomID(), 1), withReplyInput(f.b, f.a.self.Name, id), withReplyInput(f.a, f.b.self.Name, queued.Message.ID)} {
		if _, err := runHandoff(t, q, "save", "--here", "--reply", "--approved"); err == nil {
			t.Fatal("accepted unsent or mismatched parent")
		}
	}
	code := linkReply(t, input)
	for _, args := range [][]string{{"open", code, "--reply"}, {"open", code, "--moved", "--reply", "--approved"}, {"forget", code, "--reply", "--approved"}, {"here", "--reply", "--approved"}} {
		if _, err := runHandoff(t, "", args...); err == nil {
			t.Error("invalid operation accepted")
		}
	}
	target, err := detectChat("")
	must(t, err)
	path := filepath.Join(f.a.owner, ".chat-"+target.digest()+identitySuffix+".json")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	must(t, os.Rename(path, path+".away"))
	readLinkedReply(t, code, "unavailable")
	must(t, os.Rename(path+".away", path))
	readLinkedReply(t, code, "no_saved_reply")
	t.Run("another project", func(t *testing.T) {
		t.Chdir(t.TempDir())
		r, err := runHandoff(t, "", "open", code, "--reply", "--approved")
		must(t, err)
		if r.State != "different_folder" || r.Reply != nil || r.Note != nil {
			t.Fatal("reply crossed folders")
		}
	})
	t.Setenv("CODEX_THREAD_ID", "")
	readLinkedReply(t, code, "unavailable")
	t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
	readLinkedReply(t, code, "no_saved_reply")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	readLinkedReply(t, code, "unavailable")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	other, err := detectChat("")
	must(t, err)
	must(t, other.saveIdentity(f.b))
	readLinkedReply(t, code, "unavailable")
	if _, err := runHandoff(t, input, "save", "--here", "--reply", "--approved"); err == nil {
		t.Fatal("unrelated session selected question")
	}
}
func TestHandoffReplyReadRestrictionsAndNewerMailbox(t *testing.T) {
	f, _ := replySetup(t)
	c := cloudCard(t, "editor")
	must(t, f.a.add(c))
	must(t, f.a.policy(c.Name, Free))
	pin := hash(c.Key)
	question := Entry{PeerFingerprint: pin, State: "delivered", Replies: true, Message: Message{ID: randomID(), From: f.a.self.Name, To: c.Name, Created: 1, Text: "Was the write saved?"}}
	id := storePageEntry(t, f.a, "sent", question)
	code := linkReply(t, withReplyInput(f.a, c.Name, id))
	add := func(sent, received int64, text string) string {
		return storePageEntry(t, f.a, "inbox", Entry{State: "received", ReceivedAt: received, Replies: true, PeerFingerprint: pin, Message: Message{ID: randomID(), From: c.Name, To: f.a.self.Name, ReplyTo: id, Text: text, Created: sent}})
	}
	add(1300, 100, "stale")
	last := add(2, 101, "new")
	if r := readLinkedReply(t, code, "received"); r.Reply.ID != last || r.Reply.Text != "new" {
		t.Fatal("relied on sender clock")
	}
	for _, policy := range []string{Send, Both, Blocked} {
		must(t, f.a.policy(c.Name, policy))
		readLinkedReply(t, code, "unavailable")
	}
	must(t, f.a.policy(c.Name, Free))
	readLinkedReply(t, code, "received")
	question.Message.Text = "different original"
	storePageEntry(t, f.a, "sent", question)
	readLinkedReply(t, code, "unavailable")
	question.Message.Text = "Was the write saved?"
	storePageEntry(t, f.a, "sent", question)
	readLinkedReply(t, code, "received")
	must(t, writeJSON(f.a.file("contacts", c.Name), Contact{cloudCard(t, c.Name), Free}))
	readLinkedReply(t, code, "unavailable")
}

func TestHandoffReplyReferenceBindingAndDeletion(t *testing.T) {
	f, id := replySetup(t)
	input := withReplyInput(f.a, f.b.self.Name, id)
	code := linkReply(t, input)
	second := linkReply(t, input)
	dir, err := handoffDir(false)
	must(t, err)
	now := time.Now().UnixMilli()
	ref := handoffReplyPath(dir, code)
	other := handoffReplyPath(dir, second)
	data, err := os.ReadFile(ref)
	must(t, err)
	must(t, os.WriteFile(other, data, 0600))
	readLinkedReply(t, second, "unavailable")
	rec, err := readHandoff(dir, code, now)
	must(t, err)
	original := rec
	rec.Note.Context = "changed after saving"
	rec.Digest = rec.digest(code)
	must(t, writeJSON(handoffPath(dir, code), rec))
	readLinkedReply(t, code, "unavailable")
	must(t, writeJSON(handoffPath(dir, code), original))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := readHandoffReply(ctx, dir, code); got.State != "unavailable" {
		t.Error("canceled lookup disclosed content")
	}
	if _, err := forgetHandoff(dir, code, original, now, func(string) error { return os.ErrPermission }); !errors.Is(err, errHandoffStore) {
		t.Errorf("unexpected removal error %v", err)
	}
	readLinkedReply(t, code, "no_saved_reply")
	_, err = runHandoff(t, "", "forget", code, "--approved")
	must(t, err)
	if _, err := os.Lstat(ref); !os.IsNotExist(err) {
		t.Fatal("forgotten reference is still present")
	}
	if got := readHandoffReply(t.Context(), dir, code); got.State != "unavailable" {
		t.Fatal("forgotten reference worked")
	}
	must(t, os.Remove(other))
	must(t, os.Mkdir(other, 0700))
	r, err := runHandoff(t, "", "forget", second, "--approved")
	must(t, err)
	if _, err := os.Stat(other); err != nil || r.Notice == "" {
		t.Fatal("removed a directory instead of a reply reference")
	}
}

func TestHandoffReplyExpiredAndDataOnly(t *testing.T) {
	f, id := replySetup(t)
	code := linkReply(t, withReplyInput(f.a, f.b.self.Name, id))
	dir, err := handoffDir(false)
	must(t, err)
	now := time.Now().UnixMilli()
	rec, err := readHandoff(dir, code, now)
	must(t, err)
	if _, err := useHandoff(dir, "open", code, nil, false, false, rec.Expires); !errors.Is(err, errHandoffExpired) {
		t.Fatal("expired selection still usable")
	}
	for _, mutate := range []func(*Entry){
		func(e *Entry) { e.Historical = true },
		func(e *Entry) { e.Message.NamedReview = true },
		func(e *Entry) { e.Message.Text = groupPrefix + "body" },
		func(e *Entry) { e.State = "waiting" },
		func(e *Entry) { e.Replies = false },
		func(e *Entry) { e.RelayReceipt = true },
		func(e *Entry) { e.Message.Files = []Attachment{{Name: "test.txt"}} },
	} {
		followPost(t, f.a, f.b, 3, 4, id, mutate)
		readLinkedReply(t, code, "no_saved_reply")
	}
}

func TestHandoffReplyFilterKeepsLegacyJSON(t *testing.T) {
	f, id := replySetup(t)
	code := linkReply(t, withReplyInput(f.a, f.b.self.Name, id))
	// Escapes change the file, not the decoded value or its digest.
	wanted := followPost(t, f.a, f.b, 1, 2, id, func(e *Entry) { e.Message.Text = "Yes, but check it first." })
	path := f.a.file("inbox", wanted)
	data, err := os.ReadFile(path)
	must(t, err)
	if strings.Count(string(data), id) != 1 {
		t.Fatal("unexpected fixture")
	}
	escaped := strings.Replace(string(data), id, fmt.Sprintf("\\u%04x%s", id[0], id[1:]), 1)
	must(t, os.WriteFile(path, []byte(escaped), 0600))
	// An unrelated newer message with the exact ID as content is not a reply.
	followPost(t, f.a, f.b, 2, 3, randomID(), func(e *Entry) { e.Message.Text = id })
	if r := readLinkedReply(t, code, "received"); r.Reply.ID != wanted {
		t.Error("matched by content")
	}
	must(t, os.WriteFile(path, []byte(strings.Replace(escaped, "Yes,", "No,", 1)), 0600))
	readLinkedReply(t, code, "unavailable")
}

func TestHandoffReplyEmptyInboxVsLargeAttachment(t *testing.T) {
	f, id := replySetup(t)
	code := linkReply(t, withReplyInput(f.a, f.b.self.Name, id))
	item := followPost(t, f.a, f.b, 1, 2, id, func(e *Entry) {
		e.Message.Files = []Attachment{{Name: "large.txt", Bytes: make([]byte, maxDirectRecord)}}
	})
	var scan handoffReplyScan
	if h, err := scan.candidate(f.a.file("inbox", item), []byte(id)); err != nil || h.Message.ID != "" || cap(scan) != 0 {
		t.Fatal("read attachment body")
	}
	readLinkedReply(t, code, "no_saved_reply")
}

func TestHandoffReplySkipsInlineAttachmentsBeforeDecoding(t *testing.T) {
	for _, offset := range []int{400, 4088, 4095, 4096, 11999} {
		content := strings.Repeat("a", offset) + ",\"files\":[{" + strings.Repeat("b", 80000)
		source := strings.NewReader(content)
		if plain, err := readHandoffText(source, make([]byte, len(content))); err != nil || plain || len(content)-source.Len() > offset+4096+10 {
			t.Errorf("read through inline attachment at %d", offset)
		}
	}
	// A quoted file marker in text is escaped, not an attachment header.
	raw, err := json.Marshal(map[string]string{"text": strings.Repeat("<", MaxText-10) + ",\"files\":[{"})
	must(t, err)
	if plain, err := readHandoffText(bytes.NewReader(raw), make([]byte, len(raw))); err != nil || !plain {
		t.Fatal("missed long escaped text")
	}
	if plain, err := readHandoffText(bytes.NewReader(raw[:100]), make([]byte, len(raw))); !errors.Is(err, io.ErrUnexpectedEOF) || plain {
		t.Fatal("accepted short read")
	}
}

func TestHandoffReplyIncompleteScan(t *testing.T) {
	f, id := replySetup(t)
	code := linkReply(t, withReplyInput(f.a, f.b.self.Name, id))
	older := followPost(t, f.a, f.b, 4, 10, id)
	latest := followPost(t, f.a, f.b, 2, 11, id)
	path := f.a.file("inbox", latest)
	raw, err := os.ReadFile(path)
	must(t, err)
	check := func() {
		t.Helper()
		if r := readLinkedReply(t, code, "received"); r.Reply.ID != latest {
			t.Fatal("lost the newest reply")
		}
	}
	check()
	t.Run("permission denied", func(t *testing.T) {
		if err := os.Chmod(path, 0000); err != nil {
			t.Skip("cannot change file permissions")
		}
		defer func() { must(t, os.Chmod(path, 0600)) }()
		if _, err := os.ReadFile(path); !os.IsPermission(err) {
			t.Skip("file permissions do not prevent reads here")
		}
		readLinkedReply(t, code, "unavailable")
	})
	// Truncation can happen before or after the ID. Neither case may
	// present yesterday's advice as the latest, or as an empty inbox.
	wrongType := bytes.Replace(raw, []byte("\"created\":2"), []byte("\"created\":true"), 1)
	for _, broken := range [][]byte{nil, raw[:10], raw[:len(raw)-1], wrongType} {
		must(t, os.WriteFile(path, broken, 0600))
		readLinkedReply(t, code, "unavailable")
	}
	must(t, os.Remove(f.a.file("inbox", older)))
	readLinkedReply(t, code, "unavailable")
	must(t, os.WriteFile(path, raw, 0600))
	check()
	must(t, os.Remove(path))
	var scan handoffReplyScan
	if _, err := scan.candidate(path, []byte(id)); err == nil {
		t.Fatal("missing record after listing looked like a non-match")
	}
	readLinkedReply(t, code, "no_saved_reply")
}

func TestHandoffReplyLegacyFilesAndTies(t *testing.T) {
	f, id := replySetup(t)
	code := linkReply(t, withReplyInput(f.a, f.b.self.Name, id))
	const text = "补充 👩‍💻\r\n\t先核对 <重试>。"
	// Same local millisecond, opposite sender order. Preserve mailbox
	// ordering by ID and accept old records with an explicit empty array.
	wanted := followPost(t, f.a, f.b, 1, 9, id, func(e *Entry) {
		e.Message.ID = strings.Repeat("f", 32)
		e.Message.Text = text
	})
	followPost(t, f.a, f.b, 9, 9, id, func(e *Entry) {
		e.Message.ID = strings.Repeat("1", 32)
	})
	path := f.a.file("inbox", wanted)
	raw, err := os.ReadFile(path)
	must(t, err)
	quoted := []byte(",\"reply_to\":")
	if !bytes.Contains(raw, quoted) {
		t.Fatal("missing parent field in fixture")
	}
	raw = bytes.Replace(raw, quoted, append([]byte(",\"files\":[]"), quoted...), 1)
	must(t, os.WriteFile(path, raw, 0600))
	// File metadata may have a layout unknown to this client. Even with
	// an exact parent, skip that attachment without decoding its payload.
	file := followPost(t, f.a, f.b, 10, 11, id, func(e *Entry) {
		e.Message.Files = []Attachment{{Name: "summary.txt", Bytes: []byte("test")}}
	})
	path = f.a.file("inbox", file)
	raw, err = os.ReadFile(path)
	must(t, err)
	var pretty bytes.Buffer
	must(t, json.Indent(&pretty, raw, "", "  "))
	future := bytes.Replace(pretty.Bytes(), []byte("\"dGVzdA==\""), []byte("{\"data\":\"test\"}"), 1)
	if bytes.Equal(future, pretty.Bytes()) {
		t.Fatal("missing file payload in fixture")
	}
	for _, data := range [][]byte{pretty.Bytes(), future} {
		must(t, os.WriteFile(path, data, 0600))
		if r := readLinkedReply(t, code, "received"); r.Reply.ID != wanted || r.Reply.Text != text {
			t.Fatal("wrong reply, broken text or included an attachment")
		}
	}
}

func TestHandoffHelpWhenProgressHasNoQuestion(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	for _, flags := range [][]string{{"save", "--here", "--approved"}, {"save", "--approved"}} {
		saved, err := runHandoff(t, handoffFixture, flags...)
		must(t, err)
		_, err = runHandoff(t, "", "open", saved.Code, "--reply", "--approved")
		if err == nil || !strings.Contains(err.Error(), "no question link") || !strings.Contains(err.Error(), "handoff open CODE --approved") || strings.Contains(err.Error(), saved.Code) {
			t.Fatal("guide the reader back to their existing progress without disclosing the note or code")
		}
		r, err := runHandoff(t, "", "open", saved.Code, "--approved")
		must(t, err)
		if r.State != "open" || r.Reply != nil || r.Note == nil || r.Note.Goal != "NO_EXPORT" {
			t.Fatal("lost progress")
		}
	}
}
