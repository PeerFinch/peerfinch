package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Controlled sender and receipt clocks with the normal on-disk digests.
func followPost(t *testing.T, p, peer *Profile, sentAt, receivedAt int64, parent string, edit ...func(*Entry)) string {
	t.Helper()
	folder := "sent"
	e := Entry{PeerFingerprint: hash(peer.card().Key), State: "delivered", Replies: true, Route: "local",
		Message: Message{ID: randomID(), From: p.self.Name, To: peer.self.Name, Created: sentAt, Text: "NO_EXPORT identical message", ReplyTo: parent}}
	if receivedAt > 0 {
		folder = "inbox"
		e.Message.From, e.Message.To = e.Message.To, e.Message.From
		e.State, e.ReceivedAt = "received", receivedAt
	}
	for _, f := range edit {
		f(&e)
	}
	return storePageEntry(t, p, folder, e)
}

func TestFollowUpRepliedSends(t *testing.T) {
	target := identityChat(t)
	a, b := newOwned(t, "writer"), newOwned(t, "reader")
	must(t, target.saveIdentity(a))
	first := followPost(t, a, b, 100, 0, "")
	second := followPost(t, a, b, 101, 0, "")
	reply := followPost(t, a, b, 105, 200, first)
	note := followPost(t, a, b, 106, 201, "")
	fresh, err := namedProfile("writer")
	must(t, err)
	check := func(v followResult) {
		t.Helper()
		want := followRepliedSend{Peer: "reader", SentID: first, SentAt: 100, LinkedReplies: 1, LastReply: reply, Updated: 200}
		if !slices.Equal(v.RepliedSends, []followRepliedSend{want}) || v.Totals.RepliedSends != 1 || v.Totals.LinkedReplies != 1 ||
			v.Totals.Sent != 2 || v.Totals.Received != 2 || v.Totals.Deliveries != 0 || len(v.Contacts) != 1 ||
			v.Contacts[0].LastReceived != note || v.Contacts[0].LastSent != second || v.Running == nil || *v.Running {
			t.Fatal("confused repeated asks or separate note", v)
		}
	}
	snapshot := runFollow(t, fresh)
	check(snapshot)
	ctx := t.Context()
	session, err := probeClient(ctx, fresh)
	must(t, err)
	defer session.Close()
	var viaTool followResult
	must(t, invoke(ctx, session, "follow_up", map[string]any{}, &viaTool))
	if !reflect.DeepEqual(snapshot, viaTool) {
		t.Fatal("CLI/MCP mismatch")
	}
	raw, err := json.Marshal(viaTool)
	must(t, err)
	for _, secret := range []string{"NO_EXPORT", hash(b.card().Key), testChatID, a.path} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("exposed saved content or identity")
		}
	}
	// A later message linked to the same parent supersedes by local receipt
	// time, regardless of the sender's clock. The other parent remains separate.
	r2 := followPost(t, a, b, 1, 210, first)
	r3 := followPost(t, a, b, 999, 205, second)
	got := runFollow(t, fresh, "@reader", "--since", "200")
	if len(got.RepliedSends) != 2 || got.Totals.Sent != 0 || got.Totals.Received != 4 || got.Totals.LinkedReplies != 3 || got.Totals.RepliedSends != 2 {
		t.Fatal(got.Totals)
	}
	if x := got.RepliedSends[0]; x.SentID != first || x.LastReply != r2 || x.LinkedReplies != 2 || !x.Earlier || x.Updated != 210 {
		t.Fatal(x)
	}
	if x := got.RepliedSends[1]; x.SentID != second || x.LastReply != r3 || x.LinkedReplies != 1 || !x.Earlier || x.Updated != 205 {
		t.Fatal(x)
	}
	got = runFollow(t, fresh, "--since", "201")
	if got.Totals.LinkedReplies != 2 || got.RepliedSends[0].LinkedReplies != 1 {
		t.Fatal("prior reply double counted")
	}
	h, err := fresh.repliesPage(ctx, "reader", first, "")
	must(t, err)
	if len(h.Messages) != 2 || h.Messages[1].ID != r2 {
		t.Fatal("cannot retrieve original linked replies")
	}
	if fresh.running() || len(names(filepath.Join(a.path, "outbox"))) != 0 {
		t.Fatal("follow-up started or sent mail")
	}
}

func TestFollowUpRepliedPages(t *testing.T) {
	useHome(t)
	a, b, c := newOwned(t, "writer"), newOwned(t, "alpha"), newOwned(t, "beta")
	ownName(t, b, "校对")
	ownName(t, c, "校对")
	if _, err := a.followUp(t.Context(), followInput{Peer: "校对"}); !errors.Is(err, errAmbiguous) {
		t.Fatal(err)
	}
	var want []string
	for _, peer := range []*Profile{b, c} {
		for i := 0; i < followPageSize+1; i++ {
			id := followPost(t, a, peer, 100, 0, "")
			followPost(t, a, peer, 100, 200, id)
			want = append(want, peer.self.Name+"/"+id)
		}
	}
	slices.Sort(want)
	start := runFollow(t, a, "--since", "200")
	var list []string
	for page := start; ; page = runFollow(t, a, "--since", "200", "--after", page.NextAfter) {
		if page.Totals != start.Totals || len(page.RepliedSends) > followPageSize || len(page.RepliedSends) == 0 || page.Totals.RepliedSends != len(want) {
			t.Fatal("lost page", page)
		}
		for _, r := range page.RepliedSends {
			list = append(list, r.Peer+"/"+r.SentID)
		}
		if page.NextAfter == "" {
			break
		}
	}
	if !slices.Equal(list, want) {
		t.Fatal("tied timestamps caused duplicate, reordering or omission")
	}
	scope := runFollow(t, a, "@alpha", "--since", "200")
	if scope.Totals.RepliedSends != followPageSize+1 || len(scope.RepliedSends) != followPageSize || slices.ContainsFunc(scope.RepliedSends, func(r followRepliedSend) bool { return r.Peer != "alpha" }) {
		t.Fatal("scope mismatch")
	}
	reject := func(in followInput) {
		t.Helper()
		if _, err := a.followUp(t.Context(), in); !errors.Is(err, errFollowCursor) {
			t.Fatal("accepted unrelated cursor", err)
		}
	}
	cursor := messageRef(start.NextAfter)
	reject(followInput{Since: 200, After: cursor, Peer: "@alpha"})
	reject(followInput{Since: 199, After: cursor})
	// Change only the parent of one reply. The contact and total counts stay the same.
	first, second := start.RepliedSends[0], start.RepliedSends[1]
	var firstReply, secondReply Entry
	must(t, readJSON(a.file("inbox", first.LastReply), &firstReply))
	must(t, readJSON(a.file("inbox", second.LastReply), &secondReply))
	firstReply.Message.ReplyTo, secondReply.Message.ReplyTo = second.SentID, first.SentID
	storePageEntry(t, a, "inbox", firstReply)
	storePageEntry(t, a, "inbox", secondReply)
	reject(followInput{Since: 200, After: cursor})
}

func TestFollowUpRepliedScope(t *testing.T) {
	useHome(t)
	a, b, c := newOwned(t, "writer"), newOwned(t, "alpha"), newOwned(t, "beta")
	ownName(t, b, "校对")
	ownName(t, c, "校对")
	q := followPost(t, a, b, 10, 0, "")
	followPost(t, a, c, 110, 111, q)
	followPost(t, a, b, 120, 121, randomID())
	followPost(t, a, b, 122, 123, q, func(e *Entry) { e.PeerFingerprint = hash(c.card().Key) })
	none := func() {
		t.Helper()
		v := runFollow(t, a)
		raw, err := json.Marshal(v)
		must(t, err)
		if len(v.RepliedSends) != 0 || v.Totals.LinkedReplies != 0 || bytes.Contains(raw, []byte(`"replied_sends"`)) || bytes.Contains(raw, []byte(`"linked_replies"`)) {
			t.Fatal("unverified link", v.RepliedSends)
		}
	}
	none()
	r := followPost(t, a, b, 100, 124, q)
	if got := runFollow(t, a); len(got.RepliedSends) != 1 || got.RepliedSends[0].Peer != "alpha" || got.RepliedSends[0].LastReply != r {
		t.Fatal("wrong key or handle", got)
	}
	must(t, a.policy("alpha", Blocked))
	none()
	must(t, a.policy("alpha", Free))
	// Replacing a saved contact under the same name invalidates both old
	// ends. Even a new incoming reference cannot revive that pair.
	other, err := initProfile(t.TempDir(), "outsider")
	must(t, err)
	must(t, a.add(other.card()))
	foreign := followPost(t, a, other, 100, 0, "")
	followPost(t, a, other, 101, 102, foreign)
	if runFollow(t, a, "@outsider").Totals.LinkedReplies != 1 {
		t.Fatal("missing direct peer")
	}
	replacement, err := initProfile(t.TempDir(), "outsider")
	must(t, err)
	must(t, writeJSON(a.file("contacts", "outsider"), Contact{replacement.card(), Free}))
	followPost(t, a, replacement, 103, 104, foreign)
	if got := runFollow(t, a, "@outsider"); got.Totals.LinkedReplies != 0 || got.Totals.Received != 1 {
		t.Fatal("replaced contact reused an original", got)
	}
}

func TestFollowUpRepliedAttachmentsAndReviews(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "writer"), newOwned(t, "reader")
	file := func(e *Entry) { e.Message.Files = []Attachment{{Name: "NO_EXPORT.txt", Bytes: []byte("NO_EXPORT")}} }
	text := followPost(t, a, b, 10, 0, "")
	body := followPost(t, a, b, 12, 100, text)
	attachment := followPost(t, a, b, 15, 101, text, file)
	parentFile := followPost(t, a, b, 16, 0, "", file)
	followPost(t, a, b, 17, 102, parentFile)
	both := followPost(t, a, b, 18, 103, parentFile, file)
	for _, edit := range []func(*Entry){func(e *Entry) { e.Foreground = true }, func(e *Entry) { e.Message.NamedReview = true }} {
		parent := followPost(t, a, b, 40, 0, "", edit)
		followPost(t, a, b, 80, 106, parent)
		followPost(t, a, b, 80, 106, text, edit)
	}
	stamped := followPost(t, a, b, 90, 0, "")
	must(t, a.markReviewMail(stamped, hash([]byte("test review"))))
	followPost(t, a, b, 103, 107, stamped)
	stampedReply := followPost(t, a, b, 104, 108, text)
	must(t, a.markReviewMail(stampedReply, hash([]byte("test reply"))))
	for _, since := range []string{"1", "100"} {
		v := runFollow(t, a, "--since", since)
		if len(v.RepliedSends) != 1 || v.RepliedSends[0].SentID != text || v.RepliedSends[0].LastReply != body || v.Totals.LinkedReplies != 1 {
			t.Fatal("non-text or review counted", v)
		}
		rows := map[string]followDelivery{}
		for _, d := range v.Deliveries {
			rows[d.ID] = d
		}
		if len(rows) != 3 || rows[parentFile].LinkedReplies != 2 || rows[parentFile].LastReply != both || rows[parentFile].Earlier != (since == "100") || rows[attachment].ReplyTo != text || rows[both].ReplyTo != parentFile {
			t.Fatal("changed attachment links", rows)
		}
	}
}

func TestFollowUpRepliedTieAndCorruption(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "writer"), newOwned(t, "reader")
	id := followPost(t, a, b, 10, 0, "")
	for i := 1; i <= 3; i++ {
		followPost(t, a, b, 40, 100, id, func(e *Entry) { e.Message.ID = fmt.Sprintf("%032x", i) })
	}
	got := runFollow(t, a, "--since", "100")
	if len(got.RepliedSends) != 1 || got.Totals.LinkedReplies != 3 || got.RepliedSends[0].LastReply != fmt.Sprintf("%032x", 3) {
		t.Fatal("inconsistent tie break")
	}
	path := a.file("sent", id)
	data, err := os.ReadFile(path)
	must(t, err)
	must(t, os.WriteFile(path, []byte(strings.Replace(string(data), "identical", "different", 1)), 0600))
	var out bytes.Buffer
	if err := a.followCommand(t.Context(), []string{"--since", "100"}, &out); !errors.Is(err, errFollowData) || out.Len() != 0 {
		t.Fatal("unverified parent accepted", err)
	}
}

// Use only the in-memory transfer pair. A reply on the other machine is
// invisible until this profile has a valid received copy.
func TestFollowUpRepliedOrdinaryTransfer(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	send := func() string {
		e, err := a.queue(b.self.Name, "文件上传自动重试，最该测什么？", nil)
		must(t, err)
		deliver(t, f.x)
		return e.Message.ID
	}
	first, second := send(), send()
	answer, err := b.queueDirect(t.Context(), a.self.Name, "", "NO_EXPORT linked", nil, first)
	must(t, err)
	if got := runFollow(t, a); got.Totals.Sent != 2 || got.Totals.Received != 0 || len(got.RepliedSends) != 0 {
		t.Fatal("read another agent's queue")
	}
	deliver(t, f.y)
	_, err = b.queue(a.self.Name, "NO_EXPORT unrelated progress", nil)
	must(t, err)
	deliver(t, f.y)
	fresh, err := namedProfile(a.self.Name)
	must(t, err)
	got := runFollow(t, fresh)
	if got.Totals.Sent != 2 || got.Totals.Received != 2 || len(got.Deliveries) != 0 || len(got.RepliedSends) != 1 || got.RepliedSends[0].SentID != first ||
		got.RepliedSends[0].SentID == second || got.RepliedSends[0].LastReply != answer.Message.ID {
		t.Fatal("linked the wrong identical message", got)
	}
	// Neither an invitation reply nor ordinary commentary on the review
	// can be reclassified as a reply to an ordinary text.
	code := reviewPair(t, a, b)
	q := reviewMsg(t, a, "NO_EXPORT review", "ask", code, "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	reviewMsg(t, b, "NO_EXPORT answer", "answer", code, "--reply-to", q)
	deliver(t, f.y)
	_, err = b.queueDirect(t.Context(), a.self.Name, "", "NO_EXPORT separate comment", nil, q)
	must(t, err)
	deliver(t, f.y)
	after := runFollow(t, fresh)
	if !slices.Equal(got.RepliedSends, after.RepliedSends) || after.Totals.Reviews != 1 || after.Totals.LinkedReplies != 1 {
		t.Fatal("review counted as an ordinary reply")
	}
}
