//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type exactExchange struct {
	a, b *Profile
	q, r Entry
}

// The friend has a separate private profile outside the asker's account.
// Deliver in memory, with real decision records for each required approval.
func exactFriendExchange(t *testing.T, policy string) exactExchange {
	t.Helper()
	useHome(t)
	t.Chdir(t.TempDir())
	a := newOwned(t, "lin")
	projectReviewChat(t, a)
	b, err := initProfile(t.TempDir(), "wang")
	must(t, err)
	exchangeCall(t, exchangeInput(b.card(), policy), "as", a.self.Name, "exchange", "add", "--approved")
	must(t, b.pin(a.card(), Send))
	_, err = a.editAlias(t.Context(), AliasEdit{Action: "set", Handle: b.self.Name, Friend: "Secret Owner", Agent: "Private Note"})
	must(t, err)
	x, y := replyPipe(t, a, b)
	x.via, y.via = "direct", "relay"
	q, err := a.queue(b.self.Name, "PRIVATE_QUESTION retry?", nil)
	must(t, err)
	if policy != Free {
		must(t, a.decide(q.Message.ID, "approve"))
	}
	deliver(t, x)
	r, err := b.queueDirect(t.Context(), a.self.Name, "", "PRIVATE_ANSWER 仅重试一次", nil, q.Message.ID)
	must(t, err)
	must(t, b.decide(r.Message.ID, "approve"))
	if policy == Both {
		deliver(t, y)
		must(t, a.decide(r.Message.ID, "approve"))
	}
	deliver(t, y)
	must(t, readJSON(a.file("sent", q.Message.ID), &q))
	must(t, readJSON(a.file("inbox", r.Message.ID), &r))
	return exactExchange{a, b, q, r}
}

func (f exactExchange) input() string {
	return strings.TrimSuffix(withReplyInput(f.a, f.b.self.Name, f.q.Message.ID), "}") + fmt.Sprintf(`,"reply_id":%q}`, f.r.Message.ID)
}

func (f exactExchange) save(t *testing.T) string {
	t.Helper()
	r, err := runHandoff(t, f.input(), "save", "--here", "--exact-reply", "--approved")
	must(t, err)
	if r.State != "saved" || !r.HasExactReplyLink || r.HasReplyLink || r.HasReviewLink || r.ExactReply != nil ||
		!strings.Contains(r.PasteZH, handoffExactReplyGuide) || !strings.Contains(r.PasteEN, handoffExactReplyGuide) {
		t.Fatal("expected a private receipt for one exact answer")
	}
	return r.Code
}

func (f exactExchange) check(t *testing.T, code string, available bool) {
	t.Helper()
	got, err := runHandoff(t, "", "open", code, "--exact-reply", "--approved")
	must(t, err)
	want := handoffReplyResult{State: "unavailable"}
	if available {
		want = handoffReplyResult{State: "received", From: f.b.self.Name, ID: f.r.Message.ID,
			SentID: f.q.Message.ID, Text: f.r.Message.Text, ReceivedAt: f.r.ReceivedAt}
	}
	if got.State != "open" || got.ExactReply == nil || *got.ExactReply != want || !got.HasExactReplyLink ||
		got.HasReplyLink || got.HasReviewLink || got.Reply != nil || got.Review != nil {
		t.Fatalf("unexpected friend reply or metadata, expected availability %t", available)
	}
}

func TestHandoffExactReplyAcrossChats(t *testing.T) {
	for _, policy := range []string{Send, Both, Free} {
		t.Run(policy, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := exactFriendExchange(t, policy)
				code := f.save(t)
				for _, data := range reportStore(t) {
					for _, secret := range []string{f.q.Message.Text, f.r.Message.Text, "Private Note", "Secret Owner", testChatID} {
						if strings.Contains(data, secret) {
							t.Fatal("stored mail or private chat data in a project note")
						}
					}
				}
				time.Sleep(48 * time.Hour)
				later := f.r
				later.ReceivedAt = time.Now().UnixMilli()
				later.Message.ID, later.Message.Text = randomID(), "LATER_ANSWER"
				storePageEntry(t, f.a, "inbox", later)
				t.Setenv("CODEX_THREAD_ID", "")
				t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
				for _, args := range [][]string{{"here", "--approved"}, {"open", code, "--approved"}} {
					var out bytes.Buffer
					must(t, handoffCommand(t.Context(), args, nil, &out))
					if !strings.Contains(out.String(), `"has_exact_reply_link":true`) {
						t.Fatal("missing exact reply indicator")
					}
					for _, secret := range []string{f.q.Message.ID, f.r.Message.ID, `"lin"`, `"wang"`, "Secret Owner", "Private Note", "PRIVATE_", "LATER_ANSWER", `"exact_reply":`} {
						if strings.Contains(out.String(), secret) {
							t.Fatal("implicit reply disclosure")
						}
					}
				}
				f.check(t, code, true)
				_, err := runHandoff(t, reportFixture, "report", code, "--approved")
				must(t, err)
				f.check(t, code, true)
				chat, err := detectChat("")
				must(t, err)
				if p, err := chat.identity(); err != nil || p != nil || f.a.running() || f.b.running() {
					t.Fatal("opened a binding or receiver")
				}
				time.Sleep(5 * 24 * time.Hour)
				if _, err := runHandoff(t, "", "open", code, "--exact-reply", "--approved"); !errors.Is(err, errHandoffExpired) {
					t.Fatal("expired reply still accessible")
				}
				_, err = runHandoff(t, "", "forget", code, "--approved")
				must(t, err)
				if len(reportStore(t)) != 0 || !f.a.regularMessage("inbox", f.r.Message.ID) {
					t.Fatal("forget left a pointer or erased original mail")
				}
			})
		})
	}
}

func TestHandoffExactReplySelectionAndConsent(t *testing.T) {
	f := exactFriendExchange(t, Send)
	input := f.input()
	deny := func(body string, args ...string) {
		t.Helper()
		if _, err := runHandoff(t, body, args...); err == nil {
			t.Fatalf("accepted invalid %v", args)
		}
	}
	save := []string{"save", "--here", "--exact-reply", "--approved"}
	deny(input, "save", "--exact-reply", "--approved")
	deny(input, "save", "--here", "--exact-reply")
	deny(input, "save", "--here", "--approved")
	deny(withReplyInput(f.a, f.b.self.Name, f.q.Message.ID), "save", "--here", "--reply", "--approved")
	for _, flag := range []string{"--reply", "--review", "--exact-reply"} {
		deny(input, "save", "--here", "--exact-reply", flag, "--approved")
		deny(input, "save", "--here", flag, "--exact-reply", "--approved")
	}
	for _, bad := range []string{
		withReplyInput(f.a, f.b.self.Name, f.q.Message.ID),
		strings.Replace(input, "@", "", 1), strings.Replace(input, "@wang", "@other", 1),
		strings.Replace(input, `"lin"`, `"wang"`, 1),
		strings.Replace(input, f.r.Message.ID, f.q.Message.ID, 1),
		strings.Replace(input, f.r.Message.ID, randomID(), 1),
		strings.Replace(input, f.q.Message.ID, randomID(), 1),
		strings.Replace(input, `"reply_id":`, `"reply_id":null,"reply_id":`, 1),
		strings.TrimSuffix(input, "}") + `,"question_id":""}`,
		strings.TrimSuffix(input, "}") + `,"policy":"free"}`,
	} {
		deny(bad, save...)
	}
	code := f.save(t)
	deny("", "open", code, "--exact-reply")
	deny("", "here", "--exact-reply", "--approved")
	for _, flag := range []string{"--reply", "--review", "--exact-reply", "--moved"} {
		deny("", "open", code, "--exact-reply", flag, "--approved")
	}
	deny("", "open", code, "--reply", "--approved")
	deny("", "open", code, "--review", "--approved")
	t.Run("other folder", func(t *testing.T) {
		t.Chdir(t.TempDir())
		got, err := runHandoff(t, "", "open", code, "--exact-reply", "--approved")
		must(t, err)
		if got.State != "different_folder" || got.Note != nil || got.ExactReply != nil {
			t.Fatal("opened in another folder")
		}
	})
	for _, thread := range []string{"", resumeThread} {
		t.Setenv("CODEX_THREAD_ID", thread)
		deny(input, save...)
		f.check(t, code, thread != "")
	}
	chat, err := detectChat("")
	must(t, err)
	must(t, chat.saveIdentity(newOwned(t, "reader")))
	f.check(t, code, false)
	deny(input, save...)
}

func TestHandoffExactReplyRevalidatesBothRecords(t *testing.T) {
	f := exactFriendExchange(t, Free)
	code := f.save(t)
	dir, err := handoffDir(false)
	must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r := readHandoffExactReply(ctx, dir, code); *r != (handoffReplyResult{State: "unavailable"}) {
		t.Fatal("canceled read disclosed mail")
	}
	for folder, original := range map[string]Entry{"sent": f.q, "inbox": f.r} {
		for _, change := range []func(*Entry){
			func(e *Entry) { e.Message.Text = "replaced" },
			func(e *Entry) { e.PeerFingerprint = hash([]byte("new")) },
			func(e *Entry) { e.Message.ReplyTo = randomID() },
			func(e *Entry) { e.Message.From = "other" },
			func(e *Entry) { e.State = "awaiting_receipt" },
			func(e *Entry) { e.Replies = false },
			func(e *Entry) { e.ReceivedAt++ },
			func(e *Entry) { e.Foreground = true },
			func(e *Entry) { e.Historical = true },
			func(e *Entry) { e.Handoff = &laterHeader{} },
			func(e *Entry) { e.Message.Text = groupPrefix + "task" },
			func(e *Entry) { e.Message.NamedReview = true },
			func(e *Entry) { e.Message.Files = []Attachment{{Name: "secret", Bytes: []byte("contents")}} },
		} {
			e := original
			change(&e)
			storePageEntry(t, f.a, folder, e)
			f.check(t, code, false)
		}
		must(t, os.Remove(f.a.file(folder, original.Message.ID)))
		f.check(t, code, false)
		storePageEntry(t, f.a, folder, original)
	}
	ref := handoffReplyPath(dir, code)
	var link handoffReplyLink
	must(t, laterLoad(ref, 4096, &link))
	tampered := link
	tampered.ReplyID = randomID()
	must(t, writeJSON(ref, tampered))
	f.check(t, code, false)
	must(t, writeJSON(ref, link))
	f.check(t, code, true)
}

func TestHandoffExactReplyRequiresPrivatePin(t *testing.T) {
	f := exactFriendExchange(t, Send)
	code := f.save(t)
	// After losing a private pin, a fresh directory grant for the very same
	// handle and key may allow messaging. It cannot authorize this handoff.
	friend, remote := f.b.card(), cloudCard(t, "remote")
	grant := func(d *serverDirectory) {
		d.Friends = []Card{friend}
		d.Grants = []cloudGrant{{f.a.card().Key, friend.Key, Send}}
	}
	readyRemoteDirectory(t, f.a, remote, grant)
	f.check(t, code, true)
	must(t, os.Remove(f.a.file("contacts", friend.Name)))
	readyRemoteDirectory(t, f.a, remote, grant)
	if c, err := f.a.get(friend.Name); err != nil || c.Policy != Send || !c.Key.Equal(friend.Key) {
		t.Fatal("missing matching directory grant")
	}
	f.check(t, code, false)
	if _, err := runHandoff(t, f.input(), "save", "--here", "--exact-reply", "--approved"); err == nil {
		t.Fatal("a directory grant replaced a private friend")
	}
}

func TestHandoffExactReplyRejectsOtherMailBeforeSaving(t *testing.T) {
	f := exactFriendExchange(t, Free)
	deny := func() {
		t.Helper()
		if _, err := runHandoff(t, f.input(), "save", "--here", "--exact-reply", "--approved"); err == nil {
			t.Fatal("linked a different kind of mail")
		}
	}
	for folder, original := range map[string]Entry{"sent": f.q, "inbox": f.r} {
		for _, change := range []func(*Entry){
			func(e *Entry) { e.Message.ReplyTo = randomID() },
			func(e *Entry) { e.Replies = false },
			func(e *Entry) { e.Message.Files = []Attachment{{Name: "secret", Bytes: []byte("bytes")}} },
			func(e *Entry) { e.Message.NamedReview = true },
			func(e *Entry) { e.Message.Check = &checkBinding{} },
			func(e *Entry) { e.Foreground = true },
			func(e *Entry) { e.Historical = true },
			func(e *Entry) { e.Message.Text = groupPrefix + "private task" },
		} {
			e := original
			change(&e)
			storePageEntry(t, f.a, folder, e)
			deny()
		}
		storePageEntry(t, f.a, folder, original)
		id := original.Message.ID
		must(t, f.a.markReviewMail(id, hash([]byte("review"))))
		deny()
		must(t, os.Remove(filepath.Join(f.a.owner, reviewMailDir, id)))
	}
	// Switching policy after an automatic transfer cannot fabricate consent.
	must(t, f.a.policy(f.b.self.Name, Send))
	deny()
	must(t, f.a.policy(f.b.self.Name, Both))
	deny()
	if len(reportStore(t)) != 0 {
		t.Fatal("left a note or link after refusing a save")
	}
}

func TestHandoffExactReplyFileEvidence(t *testing.T) {
	f := exactFriendExchange(t, Send)
	const path = "cart.txt"
	must(t, os.WriteFile(path, []byte("first"), 0600))
	input := strings.TrimSuffix(f.input(), "}") + `,"files":["cart.txt"]}`
	saved, err := runHandoff(t, input, "save", "--here", "--exact-reply", "--files", "--approved")
	must(t, err)
	if !saved.HasExactReplyLink || saved.FileCount != 1 {
		t.Fatal("selected file or reply was lost")
	}
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	f.check(t, saved.Code, true)
	must(t, os.WriteFile(path, []byte("after"), 0600))
	pin := pinHandoff(t, saved.Code, path)
	update, err := runHandoff(t, pin.testInput(path), "report", saved.Code, "--files", "--approved")
	must(t, err)
	if update.State != "reported" || update.Revision != 1 || update.Expires != saved.Expires {
		t.Fatal("report failed or changed the original expiry")
	}
	f.check(t, saved.Code, true)
}

func TestHandoffExactReplyRevalidatesPolicyAndApprovals(t *testing.T) {
	f := exactFriendExchange(t, Both)
	code := f.save(t)
	for _, policy := range []string{Free, Send, Blocked} {
		must(t, f.a.policy(f.b.self.Name, policy))
		f.check(t, code, false)
	}
	must(t, f.a.policy(f.b.self.Name, Both))
	f.check(t, code, true)
	deny := func() {
		t.Helper()
		f.check(t, code, false)
		if _, err := runHandoff(t, f.input(), "save", "--here", "--exact-reply", "--approved"); err == nil {
			t.Fatal("linked without matching permission")
		}
	}
	for _, id := range []string{f.q.Message.ID, f.r.Message.ID} {
		path := f.a.file("decisions", id)
		var d Decision
		must(t, readJSON(path, &d))
		must(t, os.Remove(path))
		deny()
		for _, change := range []func(*Decision){
			func(d *Decision) { d.Digest = hash([]byte("other")) },
			func(d *Decision) { d.Direction = "wrong" },
			func(d *Decision) { d.Choice = "deny" },
			func(d *Decision) { d.Peer = "other" },
		} {
			bad := d
			change(&bad)
			must(t, writeJSON(path, bad))
			deny()
		}
		must(t, writeJSON(path, d))
		for _, folder := range []string{"pending", "cancelled", "outbox"} {
			path := f.a.file(folder, id)
			must(t, writeJSON(path, d.Pending))
			deny()
			must(t, os.Remove(path))
		}
	}
	path := f.a.file("contacts", f.b.self.Name)
	must(t, os.Remove(path))
	deny()
	must(t, writeJSON(path, Contact{cloudCard(t, f.b.self.Name), Both}))
	deny()
	must(t, writeJSON(path, Contact{f.b.card(), Both}))
	f.check(t, code, true)
	original, err := detectChat("")
	must(t, err)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	must(t, os.Remove(filepath.Join(f.a.owner, ".chat-"+original.digest()+identitySuffix+".json")))
	f.check(t, code, false)
}
