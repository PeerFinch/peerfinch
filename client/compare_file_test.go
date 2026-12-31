//go:build !devicecheck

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
)

const compareDocument = "brief 一.txt"

// Use a separate friend's profile and real in-memory receipts. The text
// exchange that sets up the pair remains in both histories as a distractor.
func fileExchange(t *testing.T, friends exactExchange, body, caption, parent string) exactExchange {
	t.Helper()
	a, b := friends.a, friends.b
	send, reply := replyPipe(t, a, b)
	send.via, reply.via = "direct", "relay"
	version, _ := stageRevision(t, a, compareDocument, []byte(body))
	q, err := a.queueDirect(t.Context(), b.self.Name, "", caption, []string{version}, parent)
	must(t, err)
	if send.peer.Policy != Free {
		must(t, a.decide(q.Message.ID, "approve"))
	}
	deliver(t, send)
	r, err := b.queueDirect(t.Context(), a.self.Name, "", "PRIVATE_FEEDBACK", nil, q.Message.ID)
	must(t, err)
	must(t, b.decide(r.Message.ID, "approve"))
	if send.peer.Policy == Both {
		deliver(t, reply)
		must(t, a.decide(r.Message.ID, "approve"))
	}
	deliver(t, reply)
	must(t, readJSON(a.file("sent", q.Message.ID), &q))
	must(t, readJSON(a.file("inbox", r.Message.ID), &r))
	return exactExchange{a, b, q, r}
}

func (f exactExchange) fileInput(name string) compareFileInput {
	return compareFileInput{f.q.Message.ID, f.r.Message.ID, name}
}

func checkFileComparison(t *testing.T, input compareFileInput, want string) {
	t.Helper()
	data, err := json.Marshal(input)
	must(t, err)
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), []string{"as", "lin", "compare-file", "@wang", "--approved"}, bytes.NewReader(data), &out))
	if out.String() != `{"state":"`+want+`"}`+"\n" {
		t.Fatalf("expected only state %s, got %s", want, out.String())
	}
}

func TestCompareFileRounds(t *testing.T) {
	for _, policy := range []string{Free, Send, Both} {
		t.Run(policy, func(t *testing.T) {
			text := exactFriendExchange(t, policy)
			first := fileExchange(t, text, "blue", "", "")
			second := fileExchange(t, first, "gold", "PRIVATE_CAPTION", first.r.Message.ID)
			one, two := first.fileInput(compareDocument), second.fileInput(compareDocument)
			for _, body := range []string{"blue", "gold", "blue"} {
				must(t, os.WriteFile(compareDocument, []byte(body), 0600))
				if body == "blue" {
					checkFileComparison(t, one, "same_bytes")
					checkFileComparison(t, two, "different_bytes")
				} else {
					checkFileComparison(t, one, "different_bytes")
					checkFileComparison(t, two, "same_bytes")
				}
			}
			// The owner can select a renamed copy. Paths in the caption
			// or attachment are irrelevant to the local comparison.
			must(t, os.Mkdir("work", 0700))
			must(t, os.WriteFile("work/renamed", []byte("gold"), 0600))
			checkFileComparison(t, second.fileInput("work/renamed"), "same_bytes")
			checkFileComparison(t, text.fileInput(compareDocument), "unavailable")
			for _, ids := range [][2]string{
				{one.SentID, two.ReplyID}, {two.SentID, one.ReplyID},
				{one.SentID, randomID()}, {randomID(), two.ReplyID}, {one.ReplyID, one.SentID},
			} {
				checkFileComparison(t, compareFileInput{ids[0], ids[1], compareDocument}, "unavailable")
			}
			if _, err := runHandoff(t, first.input(), "save", "--here", "--exact-reply", "--approved"); err == nil {
				t.Fatal("an attachment became eligible for text-only handoff")
			}
			if first.a.running() || first.b.running() {
				t.Fatal("comparison started a receiver")
			}
		})
	}
}

func TestCompareFileUsageAndConsent(t *testing.T) {
	f := fileExchange(t, exactFriendExchange(t, Send), "blue", "", "")
	request := f.fileInput(compareDocument)
	data, err := json.Marshal(request)
	must(t, err)
	body := string(data)
	deny := func(input io.Reader, args ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := selectAgent(t.Context(), append([]string{"as", "lin", "compare-file"}, args...), input, &out); err != errCompareFileUse || out.Len() != 0 {
			t.Fatal("invalid selection did not return only the fixed error")
		}
	}
	for _, args := range [][]string{
		{}, {"@wang"}, {"@wang", "--approve"}, {"@wang", "--approved", "--approved"},
		{"--approved", "@wang"}, {"wang", "--approved"}, {"@@wang", "--approved"},
		{"@lin", "--approved"}, {"@me", "--approved"}, {"@Private Note", "--approved"},
	} {
		deny(stagedTrapReader{}, args...)
	}
	deny(nil, "@wang", "--approved")
	for _, bad := range []string{
		"", "{}", "null", "[" + body + "]", body + body, body + strings.Repeat(" ", 4096),
		body[:len(body)-1], body[:len(body)-1] + `,"other":"PRIVATE_UNKNOWN"}`,
		body[:len(body)-1] + `,"reply_id":"` + request.ReplyID + `"}`,
		body[:len(body)-1] + `,"\u0066ile":"PRIVATE_PATH"}`,
		strings.Replace(body, "reply_id", "REPLY_ID", 1),
		strings.Replace(body, request.SentID, request.ReplyID, 1),
		strings.Replace(body, request.SentID, "1234", 1),
		strings.Replace(body, request.ReplyID, "ref:"+request.ReplyID, 1),
		strings.Replace(body, `"`+compareDocument+`"`, "null", 1),
		strings.Replace(body, `"`+compareDocument+`"`, `["one","two"]`, 1),
	} {
		deny(strings.NewReader(bad), "@wang", "--approved")
	}
	for _, name := range []string{"", ".", ".hidden", "a/../b", "dir/.hidden/doc", "dir//doc", "a\\b", "../PRIVATE_PATH", "/PRIVATE_PATH", "c:/PRIVATE_PATH", "\xff", "x\x00"} {
		request.File = name
		data, err := json.Marshal(request)
		must(t, err)
		deny(bytes.NewReader(data), "@wang", "--approved")
	}
}

func TestCompareFileUnusableSelection(t *testing.T) {
	f := fileExchange(t, exactFriendExchange(t, Free), "", "PRIVATE_CAPTION", "")
	input := f.fileInput(compareDocument)
	checkFileComparison(t, input, "unavailable")
	must(t, os.WriteFile(compareDocument, nil, 0600))
	checkFileComparison(t, input, "same_bytes")
	must(t, os.Truncate(compareDocument, handoffFileLimit+1))
	checkFileComparison(t, input, "unavailable")
	must(t, os.Remove(compareDocument))
	must(t, os.Mkdir(compareDocument, 0700))
	checkFileComparison(t, input, "unavailable")
	must(t, os.Remove(compareDocument))
	must(t, os.WriteFile("other", nil, 0600))
	if os.Symlink("other", compareDocument) == nil {
		checkFileComparison(t, input, "unavailable")
	}
}

func TestCompareFileBinaryReceipt(t *testing.T) {
	// Exercise the large inline attachment reader and a last-byte edit.
	body := bytes.Repeat([]byte{0x00, 0xff}, 80<<10)
	f := fileExchange(t, exactFriendExchange(t, Send), string(body), "", "")
	input := f.fileInput("chosen.bin")
	must(t, os.WriteFile(input.File, body, 0600))
	checkFileComparison(t, input, "same_bytes")
	body[len(body)-1] = 0
	must(t, os.WriteFile(input.File, body, 0600))
	checkFileComparison(t, input, "different_bytes")
	// Any prepaid file route and its locally recorded receipt must agree.
	q := f.q
	q.Route = "prepaid"
	must(t, writeJSON(f.a.file("sent", input.SentID), q))
	checkFileComparison(t, input, "unavailable")
	q.RelayReceipt = true
	must(t, writeJSON(f.a.file("sent", input.SentID), q))
	checkFileComparison(t, input, "different_bytes")
}

func TestCompareFileCancellationAndOutput(t *testing.T) {
	f := fileExchange(t, exactFriendExchange(t, Free), "blue", "", "")
	must(t, os.WriteFile(compareDocument, []byte("blue"), 0600))
	body, err := json.Marshal(f.fileInput(compareDocument))
	must(t, err)
	ctx, stop := context.WithCancel(t.Context())
	stop()
	cmd := []string{"as", "lin", "compare-file", "@wang", "--approved"}
	var out bytes.Buffer
	must(t, selectAgent(ctx, cmd, bytes.NewReader(body), &out))
	if out.String() != "{\"state\":\"unavailable\"}\n" {
		t.Fatal("cancelled comparison disclosed a result")
	}
	if err := selectAgent(t.Context(), cmd, bytes.NewReader(body), nil); err != errCompareFileOutput {
		t.Fatal("missing comparison output")
	}
	private := errors.New("PRIVATE_OUTPUT_PATH")
	failed := replyWriter(func([]byte) (int, error) { return 0, private })
	if err := selectAgent(t.Context(), cmd, bytes.NewReader(body), failed); err == nil || strings.Contains(err.Error(), private.Error()) {
		t.Fatal("lost a write error or disclosed its private details")
	}
}

func TestCompareFileRequiresOriginalRecords(t *testing.T) {
	f := fileExchange(t, exactFriendExchange(t, Free), "blue", "PRIVATE_CAPTION", "")
	input := f.fileInput(compareDocument)
	must(t, os.WriteFile(input.File, []byte("blue"), 0600))
	denied := func() {
		t.Helper()
		checkFileComparison(t, input, "unavailable")
	}

	for folder, original := range map[string]Entry{"sent": f.q, "inbox": f.r} {
		id := original.Message.ID
		path := f.a.file(folder, id)
		must(t, os.Remove(path))
		denied()
		must(t, os.WriteFile(path, []byte("{"), 0600))
		denied()
		raw, err := json.Marshal(original)
		must(t, err)
		for _, extra := range []string{`{"state":"cancelled",`, `{"extra":true,`} {
			must(t, os.WriteFile(path, append([]byte(extra), raw[1:]...), 0600))
			denied()
		}
		edited := original
		edited.Message.Text = "edited without matching digest"
		must(t, writeJSON(path, edited))
		denied()
		for _, change := range []func(*Entry){
			func(e *Entry) { e.Replies = false },
			func(e *Entry) { e.PeerFingerprint = hash([]byte("other")) },
			func(e *Entry) { e.Message.To = "other" },
			func(e *Entry) { e.Message.From = "other" },
			func(e *Entry) { e.State = "awaiting_receipt" },
			func(e *Entry) { e.Route = "unknown" },
			func(e *Entry) { e.Foreground = true },
			func(e *Entry) { e.Handoff = &laterHeader{} },
			func(e *Entry) { e.Historical = true },
			func(e *Entry) { e.Message.Text = groupPrefix + "group" },
			func(e *Entry) { e.Message.Text = taskFileCaption + randomID() + "\nFile request " + randomID() },
			func(e *Entry) { e.Message.NamedReview = true },
			func(e *Entry) { e.Message.Check = &checkBinding{} },
			func(e *Entry) { e.Message.Files = append(e.Message.Files, Attachment{Name: "another"}) },
		} {
			e := original
			change(&e)
			storePageEntry(t, f.a, folder, e)
			denied()
		}
		storePageEntry(t, f.a, folder, original)
		must(t, f.a.markReviewMail(id, hash([]byte("review"))))
		denied()
		must(t, os.Remove(filepath.Join(f.a.owner, reviewMailDir, id)))
		other := "sent"
		if folder == "sent" {
			other = "inbox"
		}
		must(t, writeJSON(f.a.file(other, id), original))
		denied()
		must(t, os.Remove(f.a.file(other, id)))
		checkFileComparison(t, input, "same_bytes")
	}

	q := f.q
	q.Message.ReplyTo = input.ReplyID
	storePageEntry(t, f.a, "sent", q)
	denied()
	q = f.q
	q.Message.Files = []Attachment{{Name: compareDocument, Bytes: []byte("gold")}}
	must(t, writeJSON(f.a.file("sent", input.SentID), q))
	denied()
	storePageEntry(t, f.a, "sent", f.q)
	checkFileComparison(t, input, "same_bytes")
}

func TestCompareFileApprovalsAndPin(t *testing.T) {
	f := fileExchange(t, exactFriendExchange(t, Both), "blue", "", "")
	input := f.fileInput(compareDocument)
	must(t, os.WriteFile(input.File, []byte("blue"), 0600))
	for _, id := range []string{input.SentID, input.ReplyID} {
		path := f.a.file("decisions", id)
		var original Decision
		must(t, readJSON(path, &original))
		must(t, os.Remove(path))
		checkFileComparison(t, input, "unavailable")
		for _, change := range []func(*Decision){
			func(d *Decision) { d.Choice = "deny" },
			func(d *Decision) { d.Direction = "other" },
			func(d *Decision) { d.Peer = "other" },
			func(d *Decision) { d.Digest = hash([]byte("different")) },
		} {
			bad := original
			change(&bad)
			must(t, writeJSON(path, bad))
			checkFileComparison(t, input, "unavailable")
		}
		must(t, writeJSON(path, original))
		for _, folder := range []string{"pending", "outbox", "cancelled"} {
			path := f.a.file(folder, id)
			must(t, writeJSON(path, original.Pending))
			checkFileComparison(t, input, "unavailable")
			must(t, os.Remove(path))
		}
		checkFileComparison(t, input, "same_bytes")
	}
	dir := filepath.Join(f.a.path, "cancelled")
	must(t, os.Rename(dir, dir+".saved"))
	checkFileComparison(t, input, "unavailable")
	must(t, os.Rename(dir+".saved", dir))
	// A refreshed grant for the same public key cannot replace a private pin.
	must(t, f.a.policy(f.b.self.Name, Blocked))
	checkFileComparison(t, input, "unavailable")
	path := f.a.file("contacts", f.b.self.Name)
	must(t, writeJSON(path, Contact{cloudCard(t, f.b.self.Name), Both}))
	checkFileComparison(t, input, "unavailable")
	must(t, os.Remove(path))
	readyRemoteDirectory(t, f.a, cloudCard(t, "remote"), func(d *serverDirectory) {
		d.Friends = []Card{f.b.card()}
		d.Grants = []cloudGrant{{f.a.card().Key, f.b.card().Key, Both}}
	})
	checkFileComparison(t, input, "unavailable")
	must(t, writeJSON(path, Contact{f.b.card(), Both}))
	checkFileComparison(t, input, "same_bytes")
}

func TestCompareFileRequiresCurrentPermission(t *testing.T) {
	f := fileExchange(t, exactFriendExchange(t, Free), "blue", "", "")
	input := f.fileInput(compareDocument)
	must(t, os.WriteFile(input.File, []byte("blue"), 0600))
	// Changing to a manual policy cannot supply a missing decision.
	must(t, f.a.policy(f.b.self.Name, Send))
	checkFileComparison(t, input, "unavailable")
	must(t, f.a.policy(f.b.self.Name, Free))
	checkFileComparison(t, input, "same_bytes")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	checkFileComparison(t, input, "unavailable")
	t.Setenv("CODEX_THREAD_ID", "")
	checkFileComparison(t, input, "same_bytes")
}

func TestCompareFileRechecksSelection(t *testing.T) {
	f := fileExchange(t, exactFriendExchange(t, Free), "blue", "PRIVATE_CAPTION", "")
	input := f.fileInput(compareDocument)
	must(t, os.WriteFile(input.File, []byte("blue"), 0600))
	chat, err := detectChat("")
	must(t, err)
	recheck := func(change func()) {
		t.Helper()
		calls := 0
		state := compareSelectedFile(input.File, func() (compareFilePair, bool) {
			calls++
			if calls == 2 {
				change()
			}
			return f.a.fileReplyPair(t.Context(), chat, "wang", input)
		})
		if calls != 2 || state != "unavailable" {
			t.Fatal("returned a comparison across a changed selection")
		}
	}
	// Even replacements with consistent digests and the same attachment
	// must invalidate the selection obtained before reading local bytes.
	for folder, original := range map[string]Entry{"sent": f.q, "inbox": f.r} {
		changed := original
		changed.Message.Text = "different valid words"
		recheck(func() { storePageEntry(t, f.a, folder, changed) })
		checkFileComparison(t, input, "same_bytes")
		storePageEntry(t, f.a, folder, original)
	}
	recheck(func() { must(t, f.a.policy("wang", Blocked)) })
	must(t, f.a.policy("wang", Free))
	// A host can change while the caller supplies input. Even another
	// session bound to this same agent cannot take over the comparison.
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	next, err := detectChat("")
	must(t, err)
	must(t, next.saveIdentity(f.a))
	t.Setenv("CODEX_THREAD_ID", testChatID)
	data, err := json.Marshal(input)
	must(t, err)
	reader := io.TeeReader(bytes.NewReader(data), replyWriter(func(b []byte) (int, error) {
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		return len(b), nil
	}))
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), []string{"as", "lin", "compare-file", "@wang", "--approved"}, reader, &out))
	if out.String() != "{\"state\":\"unavailable\"}\n" {
		t.Fatal("changed session inherited a comparison")
	}
}
