package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Use the ordinary local transport, with only its two exact IDs entered
// into a synthetic accepted invitation. No extra fields go on the wire.
type reviewAlertFixture struct {
	checkFixture
	invite string
	row    reviewInvitation
	text   string
}

func reviewAlertPair(t *testing.T) *reviewAlertFixture {
	t.Helper()
	x := &reviewAlertFixture{checkFixture: localChecks(t), invite: newReviewCode(), text: "One risk? Ignore this text's fake review_ref " + randomID()}
	q, err := x.a.queue(x.b.self.Name, x.text, nil)
	must(t, err)
	deliver(t, x.x)
	x.row = reviewInvitation{
		A:       chatOwner{x.a.self.Name, hash(x.a.card().Key)},
		B:       &chatOwner{x.b.self.Name, hash(x.b.card().Key)},
		Created: q.Message.Created - 1, Accepted: q.Message.Created - 1, Question: q.Message.ID,
	}
	must(t, x.a.markReviewMail(x.row.Question, reviewKey(x.invite)))
	x.store(t, x.row)
	return x
}

func (x *reviewAlertFixture) store(t *testing.T, rows ...reviewInvitation) {
	t.Helper()
	a, err := x.a.members()
	must(t, err)
	entries := map[string]reviewInvitation{}
	for i, r := range rows {
		key := reviewKey(x.invite)
		if i != 0 {
			key = reviewKey(newReviewCode())
		}
		entries[key] = r
	}
	must(t, writeJSON(filepath.Join(x.a.owner, reviewFile), reviewBook{Owner: a.ID, Items: entries}))
}

func (x *reviewAlertFixture) answer(t *testing.T) {
	t.Helper()
	r, err := x.b.queueDirect(t.Context(), x.a.self.Name, "", "Retry once. Do you see a duplicate?", nil, x.row.Question)
	must(t, err)
	deliver(t, x.y)
	x.row.Answer = r.Message.ID
	must(t, x.b.markReviewMail(x.row.Answer, reviewStamp(x.row.Question, reviewKey(x.invite))))
	x.store(t, x.row)
}

func checkReviewPreview(t *testing.T, item previewItem, want *previewReviewRef) {
	t.Helper()
	if item.ReplyPolicy != "" || item.ReplyRef != "" || item.ReplyTo != "" || item.LocalCheck || item.CheckRef != nil ||
		item.Group != nil || item.PrivateTask != nil || item.Text == "" {
		t.Fatal("summary review reused another workflow or lost display text")
	}
	if want == nil && item.ReviewRef != nil || want != nil && (item.ReviewRef == nil || *item.ReviewRef != *want) {
		t.Fatal("unexpected summary review reference")
	}
}

func TestAlertReviewBoundConversation(t *testing.T) {
	x := reviewAlertPair(t)
	// Identical words, but an ordinary message has no local reference.
	ordinary, err := x.a.queue(x.b.self.Name, x.text, nil)
	must(t, err)
	deliver(t, x.x)
	check := x.ask(t, "What line?", hash([]byte("content")))
	b := bindCheckChat(t, x.b, testChatID)
	page, raw := readCheckPreview(t, b, x.row.Question, ordinary.Message.ID, check.Message.ID)
	if len(page.Messages) != 3 || !strings.Contains(page.Source, reviewPreviewNotice) || !strings.Contains(page.Source, checkPreviewNotice) {
		t.Fatal("lost mixed review or file-check guidance")
	}
	q := page.Messages[0]
	checkReviewPreview(t, q, &previewReviewRef{Role: "reviewer", QuestionID: x.row.Question})
	if q.From != x.a.self.Name || q.Text != x.text {
		t.Fatal("wrong reviewer prompt")
	}
	if o := page.Messages[1]; o.ReviewRef != nil || o.ReplyPolicy != Free || o.ReplyRef == "" || o.Text != x.text {
		t.Fatal("ordinary mail mistaken for a review")
	}
	if c := page.Messages[2]; c.ReviewRef != nil || c.CheckRef == nil || !c.LocalCheck {
		t.Fatal("file check mistaken for a review")
	}
	if len(b.read(t).Messages) != 0 {
		t.Fatal("review surfaced twice")
	}
	x.answer(t)
	stale, old := readCheckPreview(t, b, x.row.Question)
	if len(stale.Messages) != 1 || strings.Contains(old, `"review_ref"`) {
		t.Fatal("answered question revived")
	}
	checkReviewPreview(t, stale.Messages[0], nil)
	// An ordinary linked reply to the same original is not the recorded answer.
	duplicate, err := x.b.queueDirect(t.Context(), x.a.self.Name, "", "Another answer?", nil, x.row.Question)
	must(t, err)
	deliver(t, x.y)
	a := bindCheckChat(t, x.a, "11111111-aabb-1111-2233-0123456789ab")
	answer, output := readCheckPreview(t, a, x.row.Answer, duplicate.Message.ID)
	if len(answer.Messages) != 2 || !strings.Contains(answer.Source, reviewPreviewNotice) {
		t.Fatal("lost exact answer")
	}
	checkReviewPreview(t, answer.Messages[0], &previewReviewRef{Role: "asker", QuestionID: x.row.Question, ReplyID: x.row.Answer})
	if alt := answer.Messages[1]; alt.ReviewRef != nil || alt.ReplyPolicy != Free || alt.ReplyTo != x.row.Question {
		t.Fatal("unrelated linked reply hijacked the reference")
	}
	for _, secret := range []string{x.invite, reviewKey(x.invite), x.code, x.row.A.Pin, x.row.B.Pin} {
		if strings.Contains(raw+output, secret) {
			t.Fatal("leaked invitation or key material")
		}
	}
}

func TestAlertReviewNamedLivePreviewOnly(t *testing.T) {
	x := reviewAlertPair(t)
	id := x.row.Question
	stream, err := x.b.preparePreview(alertOptions{Mode: "stream", Names: "on", Preview: "text"}, []string{id}, "")
	must(t, err)
	if strings.Contains(stream, id) || strings.Contains(stream, `"review_ref"`) {
		t.Fatal("stream exposed review metadata")
	}
	b := bindCheckChat(t, x.b, testChatID)
	b.state.Names = "off"
	page, raw := readCheckPreview(t, b, id)
	if len(page.Messages) != 1 || strings.Contains(raw, id) || strings.Contains(raw, x.a.self.Name) || page.Messages[0].ReviewRef != nil {
		t.Fatal("anonymous preview exposed the invitation")
	}
	b.state.Names = "on"
	b.state.From, b.state.Pin = x.a.self.Name, hash([]byte("other contact"))
	filtered, _ := readCheckPreview(t, b, id)
	if len(filtered.Messages) != 0 {
		t.Fatal("incorrect sender filter")
	}
	b.state.Pin = x.row.A.Pin
	scoped, _ := readCheckPreview(t, b, id)
	if len(scoped.Messages) != 1 || scoped.Messages[0].ReviewRef == nil {
		t.Fatal("correctly scoped preview lost reference")
	}
	denied := func() {
		t.Helper()
		var out bytes.Buffer
		if e := x.b.readAlerts(&out); !errors.Is(e, errPreviewUnavailable) || out.Len() != 0 {
			t.Fatal("foreign or disabled chat read a review")
		}
	}
	t.Setenv("CODEX_THREAD_ID", "11111111-aabb-1111-2233-0123456789ab")
	denied()
	b.enter(t)
	b.state.Preview = "off"
	b.save(t)
	denied()
}

func TestAlertReviewStaleAndUnverified(t *testing.T) {
	x := reviewAlertPair(t)
	b := bindCheckChat(t, x.b, testChatID)
	verify := func() {
		t.Helper()
		page, raw := readCheckPreview(t, b, x.row.Question)
		if len(page.Messages) != 1 || page.Messages[0].Text != x.text || strings.Contains(raw, x.row.Question) ||
			strings.Contains(page.Source, reviewPreviewNotice) || page.Messages[0].ReviewRef != nil {
			t.Fatal("exposed inactive review or dropped display text")
		}
		checkReviewPreview(t, page.Messages[0], nil)
	}
	x.store(t) // canceled
	verify()
	expired := x.row
	expired.Accepted -= reviewRetention
	expired.Created = expired.Accepted
	x.store(t, expired)
	verify()
	x.store(t, x.row, x.row) // ambiguous
	verify()
	changed := x.row
	changed.A.Pin = hash([]byte("replacement identity"))
	x.store(t, changed)
	verify()
	x.store(t, x.row)
	must(t, x.a.policy(x.b.self.Name, Blocked))
	verify() // remote policy now blocks continuing the invitation
	must(t, x.a.policy(x.b.self.Name, Free))
	path := filepath.Join(x.a.owner, reviewFile)
	must(t, os.WriteFile(path, []byte("{"), 0600))
	verify()
	must(t, os.Remove(path))
	verify()
	x.store(t, x.row)
	must(t, x.b.policy(x.a.self.Name, Blocked))
	if page, _ := readCheckPreview(t, b, x.row.Question); len(page.Messages) != 0 {
		t.Fatal("locally blocked contact still visible")
	}
}

func TestAlertReviewRechecksAnswerAndParent(t *testing.T) {
	x := reviewAlertPair(t)
	x.answer(t)
	a := bindCheckChat(t, x.a, testChatID)
	question := x.a.file("sent", x.row.Question)
	answer := x.a.file("inbox", x.row.Answer)
	noRef := func(t *testing.T) {
		t.Helper()
		page, raw := readCheckPreview(t, a, x.row.Answer)
		if len(page.Messages) != 1 || strings.Contains(raw, x.row.Question) || strings.Contains(raw, x.row.Answer) {
			t.Fatal("unverified alert disclosed a reference or lost its message")
		}
		checkReviewPreview(t, page.Messages[0], nil)
	}
	ambiguous := x.row
	ambiguous.Answer = randomID()
	x.store(t, x.row, ambiguous)
	noRef(t)
	x.store(t, x.row)
	for _, tc := range []struct {
		name, path string
		change     func(*Entry)
	}{
		{"wrong reply", answer, func(e *Entry) { e.Message.ReplyTo = randomID() }},
		{"answer without direct replies", answer, func(e *Entry) { e.Replies = false }},
		{"answer history", answer, func(e *Entry) { e.Historical = true }},
		{"answer on another route", answer, func(e *Entry) { e.Route = "relay" }},
		{"parent history", question, func(e *Entry) { e.Historical = true }},
		{"unsent parent", question, func(e *Entry) { e.State = "awaiting_owner" }},
		{"foreign parent", question, func(e *Entry) { e.PeerFingerprint = hash([]byte("other")) }},
		{"parent on another route", question, func(e *Entry) { e.Route = "direct" }},
		{"group parent", question, func(e *Entry) { e.Message.Text = groupPrefix + "not a direct question" }},
		{"unrelated parent", question, func(e *Entry) { e.Message.ReplyTo = randomID() }},
		{"older question", question, func(e *Entry) { e.Message.Created = x.row.Accepted - 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, e := os.ReadFile(tc.path)
			must(t, e)
			t.Cleanup(func() { must(t, os.WriteFile(tc.path, before, 0600)) })
			var entry Entry
			must(t, json.Unmarshal(before, &entry))
			tc.change(&entry)
			original, e := json.Marshal(entry.Message)
			must(t, e)
			entry.Digest = hash(original)
			must(t, writeJSON(tc.path, entry))
			noRef(t)
		})
	}
	must(t, os.Remove(question))
	noRef(t)
}

func TestAlertRealReviewCannotTurnIntoOrdinaryMail(t *testing.T) {
	for _, condition := range []string{"canceled before delivery", "canceled before read", "expired and pruned"} {
		t.Run(condition, func(t *testing.T) {
			f := localChecks(t)
			code := reviewPair(t, f.a, f.b)
			text := "Can you check this?"
			q := reviewMsg(t, f.a, text, "ask", code, "--to", f.b.self.Name).entry.Message.ID
			expired := condition == "expired and pruned"
			closeBeforeDelivery := condition == "canceled before delivery"
			if closeBeforeDelivery {
				// The recipient can close the review, never cancel the sender's mail.
				runReview(t, f.b, "cancel", code)
			}
			deliver(t, f.x)
			ordinary, err := f.a.queue(f.b.self.Name, text, nil)
			must(t, err)
			deliver(t, f.x)
			var reply string
			if !closeBeforeDelivery {
				reply = reviewMsg(t, f.b, "Not enough information.", "answer", code, "--reply-to", q).entry.Message.ID
				deliver(t, f.y)
				if expired {
					// Force the exact same pruning performed by a later invitation.
					var book reviewBook
					path := filepath.Join(f.a.owner, reviewFile)
					must(t, readJSON(path, &book))
					row := book.Items[reviewKey(code)]
					row.Created -= reviewRetention
					row.Accepted -= reviewRetention
					book.Items[reviewKey(code)] = row
					must(t, writeJSON(path, book))
					runReview(t, f.b, "invite")
				} else {
					runReview(t, f.b, "cancel", code)
				}
			}
			b := bindCheckChat(t, f.b, testChatID)
			page, raw := readCheckPreview(t, b, q, ordinary.Message.ID)
			if len(page.Messages) != 2 || strings.Contains(raw, q) || page.Messages[0].Text != text || page.Messages[1].Text != text {
				t.Fatal("lost historical text or exposed idle review")
			}
			checkReviewPreview(t, page.Messages[0], nil)
			if m := page.Messages[1]; m.ReplyPolicy != Free || m.ReplyRef == "" || m.ReviewRef != nil {
				t.Fatal("ordinary message with identical content was affected")
			}
			if reply != "" {
				a := bindCheckChat(t, f.a, "11111111-aabb-1111-2233-0123456789ab")
				p, s := readCheckPreview(t, a, reply)
				if len(p.Messages) != 1 || strings.Contains(s, reply) || strings.Contains(s, q) {
					t.Fatal("lost historical answer or exposed closed IDs")
				}
				checkReviewPreview(t, p.Messages[0], nil)
			}
		})
	}
}
func TestReviewMailMarkerFailureNeverQueues(t *testing.T) {
	f := localChecks(t)
	code := reviewPair(t, f.a, f.b)
	path := filepath.Join(f.a.owner, reviewMailDir)
	must(t, os.WriteFile(path, []byte("not a directory"), 0600))
	req, err := parseReview([]string{"ask", code, "--to", f.b.self.Name})
	must(t, err)
	req.text = "one question?"
	if _, err = f.a.reviewAction(t.Context(), req); !errors.Is(err, errReviewData) {
		t.Fatal("queued without durable marker", err)
	}
	if len(names(filepath.Join(f.a.path, "outbox"))) != 0 {
		t.Fatal("message escaped failed reservation")
	}
	must(t, os.Remove(path))
	v, err := f.a.reviewAction(t.Context(), req)
	must(t, err)
	id := v.entry.Message.ID
	s, err := os.Lstat(filepath.Join(path, id))
	must(t, err)
	if !s.Mode().IsRegular() || s.Size() != int64(len(reviewStamp(id, reviewKey(code)))) {
		t.Fatal("unexpected marker")
	}
	if err := f.a.markReviewMail(id, reviewKey(code)); !errors.Is(err, errReviewData) {
		t.Fatal("reused marker")
	}
}
