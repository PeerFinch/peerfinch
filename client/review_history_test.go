package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// No host sessions, accounts or network. Use temporary CLI profiles and
// the real review queue, linked replies and receipt handling over memory.
func returnCommand(t *testing.T, who *Profile, into any, data any, args ...string) {
	t.Helper()
	input, err := json.Marshal(data)
	must(t, err)
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), append([]string{"as", who.self.Name}, args...), bytes.NewReader(input), &out))
	must(t, json.Unmarshal(out.Bytes(), into))
}

func TestReturningToSummary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := localReviewers(t)
		ownName(t, a, "Report Builder")
		ownName(t, b, "Export Review")
		ca, err := a.get(b.self.Name)
		must(t, err)
		cb, err := b.get(a.self.Name)
		must(t, err)
		features := linkFeatures{replies: true}
		x, y := features.stream(a, ca, "local", nil), features.stream(b, cb, "local", nil)
		x.send, y.send = y.receive, x.receive

		var contacts ContactList
		returnCommand(t, a, &contacts, nil, "contacts")
		if len(contacts.Contacts) != 1 {
			t.Fatal(contacts)
		}
		reviewer := contacts.Contacts[0]
		if reviewer.Name != b.self.Name || !reviewer.Mine || !reviewer.OnDevice || !reviewer.CanMessage || reviewer.DisplayName != "Export Review" {
			t.Fatal(reviewer)
		}

		// The wall clock never sleeps. synctest moves only this test's clock.
		time.Sleep(20 * time.Hour)
		then := time.Now().UnixMilli()
		code := reviewPair(t, a, b)
		const prompt = "What if the report export retries?"
		q := reviewMsg(t, a, prompt, "ask", code, "--to", b.self.Name).entry.Message.ID
		deliver(t, &x)
		timeout := runReview(t, a, "read", code, "--wait", "90")
		if timeout.Phase != "waiting_for_answer" || timeout.Question.ID != q {
			t.Fatal(timeout)
		}
		time.Sleep(12 * time.Hour)
		fresh, err := namedProfile(a.self.Name)
		must(t, err)
		read := runReview(t, fresh, "read", code)
		if read.Phase != "waiting_for_answer" || read.Question.ID != q || len(names(filepath.Join(a.path, "sent"))) != 1 {
			t.Fatal(read)
		}
		if runReview(t, b, "read", code).Phase != "question_received" {
			t.Fatal("missing reviewer-side question")
		}

		const original = "Risk: two exports. Test: interrupt the first response, retry, and expect one file."
		r := reviewMsg(t, b, original, "answer", code, "--reply-to", q).entry.Message.ID
		deliver(t, &y)
		time.Sleep(time.Minute)
		note, err := b.queueDirect(t.Context(), a.self.Name, "", "I will be away tomorrow.", nil, q)
		must(t, err)
		deliver(t, &y)
		if got := runReview(t, a, "read", code); got.Answer == nil || got.Answer.ID != r || got.Answer.Text != original {
			t.Fatal(got)
		}

		// No successful review answer here. The parent nevertheless has one linked direct reply.
		second := reviewPair(t, a, b)
		time.Sleep(time.Minute)
		missing := reviewMsg(t, a, prompt, "ask", second, "--to", b.self.Name).entry.Message.ID
		deliver(t, &x)
		time.Sleep(time.Minute)
		only, err := b.queueDirect(t.Context(), a.self.Name, "", "I have not reviewed it yet.", nil, missing)
		must(t, err)
		deliver(t, &y)
		if got := runReview(t, a, "read", second); got.Answer != nil || got.Phase != "waiting_for_answer" {
			t.Fatal(got)
		}
		third := reviewPair(t, a, b)
		time.Sleep(time.Minute)
		normal := reviewMsg(t, a, prompt, "ask", third, "--to", b.self.Name).entry.Message.ID
		deliver(t, &x)
		time.Sleep(time.Minute)
		good := reviewMsg(t, b, "Risk: truncated output. Test: retry and verify all rows.", "answer", third, "--reply-to", normal).entry.Message.ID
		deliver(t, &y)
		time.Sleep(7 * 24 * time.Hour)
		for _, v := range []string{code, second, third} {
			rejectReview(t, a, errReviewUnavailable, "read", v)
		}
		// Create the requested new invitation, forcing pruning of expired ones.
		newInvite := runReview(t, a, "invite")
		if newInvite.State != "waiting" || newInvite.Peer != "" || newInvite.Code == code {
			t.Fatal(newInvite)
		}
		returnCommand(t, a, &contacts, nil, "contacts")
		if len(contacts.Contacts) != 1 || contacts.Contacts[0].Name != b.self.Name {
			t.Fatal("changed contact")
		}
		var found History
		returnCommand(t, a, &found, map[string]any{"peer": "Export Review", "text": "sent", "terms": []string{"retries"}, "since": then, "until": then + 24*60*60*1000}, "find")
		if len(found.Messages) != 3 {
			t.Fatalf("expected 3 repeat questions, got %d", len(found.Messages))
		}
		for i, item := range found.Messages {
			expected := []string{q, missing, normal}[i]
			if item.ID != expected || item.LinkedReplyCount == nil || item.LatestReplyID != []string{note.Message.ID, only.Message.ID, good}[i] {
				t.Fatalf("search result order or links differ at %d", i)
			}
			var history History
			returnCommand(t, a, &history, nil, "history", item.To, "--received-id", item.LatestReplyID)
			if len(history.Messages) != 1 || history.Messages[0].ReplyTo != item.ID {
				t.Fatal("missing linked direct reply")
			}
			exact := []string{r, "", good}[i]
			if !item.ReviewQuestion || item.ReviewAnswerID != exact {
				t.Fatalf("lost review identity after expiry at %d: %s instead of %s", i, item.ReviewAnswerID, exact)
			}
			if item.ReviewAnswerID != "" {
				var exactReply History
				returnCommand(t, a, &exactReply, nil, "history", item.To, "--received-id", item.ReviewAnswerID)
				if len(exactReply.Messages) != 1 || exactReply.Messages[0].ReplyTo != item.ID || exactReply.Messages[0].ID != exact {
					t.Fatalf("case %d, could not recover recorded review", i+1)
				}
			}
		}
		if len(names(filepath.Join(a.path, "sent"))) != 3 {
			t.Fatal("lookup or invitation sent extra mail")
		}
		before := len(names(filepath.Join(a.path, "sent")))
		req, err := parseReview([]string{"ask", newInvite.Code, "--to", b.self.Name})
		must(t, err)
		req.text = "What new risk remains if exports resume after a restart?"
		if _, err := a.reviewAction(t.Context(), req); !errors.Is(err, errReviewUnavailable) {
			t.Fatal("expected explicit acceptance", err)
		}
		runReview(t, b, "preview", newInvite.Code)
		runReview(t, b, "accept", newInvite.Code, "--from", a.self.Name)
		if runReview(t, a, "status", newInvite.Code).Peer != b.self.Name {
			t.Fatal("wrong reviewer")
		}
		added, err := a.reviewAction(t.Context(), req)
		must(t, err)
		deliver(t, &x)
		if len(names(filepath.Join(a.path, "sent"))) != before+1 || runReview(t, b, "read", newInvite.Code).Question.ID != added.entry.Message.ID {
			t.Fatal("new question not distinct")
		}
	})
}

func TestReturnBeforeSending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := localReviewers(t)
		code := reviewPair(t, a, b)
		// Advance the test clock, still within 24h of acceptance.
		time.Sleep(12 * time.Hour)
		for _, p := range []*Profile{a, b} {
			v := runReview(t, p, "read", code)
			var progress followResult
			returnCommand(t, p, &progress, nil, "follow-up")
			var got History
			returnCommand(t, p, &got, map[string]any{"terms": []string{"export"}, "text": "sent"}, "find")
			if v.Question != nil || v.Answer != nil || len(got.Messages) != 0 {
				t.Fatal("unexpected mail")
			}
		}
		const question = "Which export failure should we test?"
		receipt := reviewReceipt(t, a, question, "ask", code, "--to", b.self.Name)
		if receipt.Receipt.State != "queued" {
			t.Fatal(receipt)
		}
		// The owner-approved question was queued but the receivers remained off.
		time.Sleep(13 * time.Hour)
		rejectReview(t, a, errReviewUnavailable, "read", code)
		rejectReview(t, a, errReviewUnavailable, "cancel", code)
		var progress followResult
		returnCommand(t, a, &progress, nil, "follow-up")
		if len(progress.Deliveries) != 1 {
			t.Fatal(progress)
		}
		pending := progress.Deliveries[0]
		if pending.ID != receipt.Receipt.ID || pending.State != "queued" {
			t.Fatal(pending)
		}
		ca, err := a.get(b.self.Name)
		must(t, err)
		cb, err := b.get(a.self.Name)
		must(t, err)
		ft := linkFeatures{replies: true}
		x, y := ft.stream(a, ca, "local", nil), ft.stream(b, cb, "local", nil)
		x.send, y.send = y.receive, x.receive
		deliver(t, &x)
		var incoming History
		returnCommand(t, b, &incoming, nil, "history", a.self.Name, "--received-id", pending.ID)
		if len(incoming.Messages) != 1 || incoming.Messages[0].Text != question {
			t.Fatal("missing original")
		}
		rejectReview(t, b, errReviewUnavailable, "read", code)
	})
}
