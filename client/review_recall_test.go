package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func recallCLI(t *testing.T, query reviewReadInput, phase string) reviewResult {
	t.Helper()
	params := map[string]string{}
	for key, value := range map[string]string{"topic": query.Topic, "question_id": query.QuestionID, "before": query.Before} {
		if value != "" {
			params[key] = value
		}
	}
	raw, err := json.Marshal(params)
	must(t, err)
	var b bytes.Buffer
	must(t, reviewRecallCommand(t.Context(), bytes.NewReader(raw), &b))
	var v reviewResult
	must(t, json.Unmarshal(b.Bytes(), &v))
	if v.Phase != phase || v.State != "history" || v.Role != "asker" || v.Reviews == nil || v.Question != nil || v.Code != "" || v.Receipt != nil || v.SourceNotice == "" || (v.Answer != nil) != (phase == "answer_received") || bytes.Contains(b.Bytes(), []byte("NO_EXPORT")) {
		t.Fatal("incorrect history scope or disclosure", v.Phase)
	}
	return v
}

func TestReviewRecallAfterExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := namedReviewPair(t)
		a, b := f.a, f.b
		code := reviewPair(t, a, b)
		question := "NO_EXPORT 结算重试怎么测？ Café"
		q := reviewMsg(t, a, question, "ask", code, "--to", b.self.Name).entry.Message.ID
		deliver(t, f.x)
		answer := "重放同一笔结算，只应入账一次。"
		r := reviewMsg(t, b, answer, "answer", code, "--reply-to", q).entry.Message.ID
		deliver(t, f.y)
		ordinary, err := a.queue(b.self.Name, "NO_EXPORT 结算重试 仅私信", nil)
		must(t, err)
		deliver(t, f.x)
		_, err = b.queueDirect(t.Context(), a.self.Name, "", "NO_EXPORT later ordinary answer", nil, q)
		must(t, err)
		deliver(t, f.y)
		// The same profile can answer other people's reviews. That stamped
		// outgoing reply must neither match nor invalidate our own lookup.
		reverse := reviewMsg(t, b, "NO_EXPORT 结算重试", "request", "--to", a.self.Name).entry.Message.ID
		deliver(t, f.y)
		sentReply := reviewMsg(t, a, "NO_EXPORT 结算重试", reviewByID("answer", b.self.Name, reverse)...).entry.Message.ID
		deliver(t, f.x)
		_, err = a.editAlias(t.Context(), AliasEdit{Action: "set", Handle: b.self.Name, Agent: "NO_EXPORT"})
		must(t, err)
		time.Sleep(25 * time.Hour)
		ownName(t, b, "结算复核")
		t.Setenv("CODEX_THREAD_ID", testChatID)
		must(t, a.rememberHere(t.Context(), io.Discard))
		root := &Profile{path: a.owner}
		before := taskHistoryDisk(t, root)
		for _, query := range []reviewReadInput{{Topic: "结算重试"}, {Topic: " CAFE\u0301 "}, {QuestionID: q}} {
			got := recallCLI(t, query, "answer_received")
			if len(*got.Reviews) != 1 || got.Self != a.self.Name || (*got.Reviews)[0].Peer != b.self.Name || (*got.Reviews)[0].QuestionID != q || got.Answer.ID != r || got.Answer.ReplyTo != q || got.Answer.Text != answer {
				t.Fatal("did not retrieve the original formal answer")
			}
			if row := (*got.Reviews)[0]; row.SharedAlias != "结算复核" || row.DisplayName != "" || row.PeerRunning != nil || got.Running != nil {
				t.Fatal("expected only the reviewer's current shared name, no private notes or background checks")
			}
		}
		for _, query := range []reviewReadInput{{Topic: "仅私信"}, {Topic: "重放同一笔"}, {QuestionID: ordinary.Message.ID}, {QuestionID: sentReply}, {QuestionID: r}} {
			if got := recallCLI(t, query, "not_found"); len(*got.Reviews) != 0 {
				t.Fatal("ordinary mail or answer selected as question")
			}
		}
		if !maps.Equal(before, taskHistoryDisk(t, root)) {
			t.Fatal("recall wrote local state")
		}
	})
}

func TestReviewRecallIdentityAndScope(t *testing.T) {
	f := namedReviewPair(t)
	a, b := f.a, f.b
	q := reviewMsg(t, a, "NO_EXPORT settlement", "request", "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	r := reviewMsg(t, b, "settlement answer", reviewByID("answer", a.self.Name, q)...).entry.Message.ID
	deliver(t, f.y)
	x, y := reviewClient(t, a, true), reviewClient(t, b, true)
	input := reviewReadInput{Op: "recall", Topic: "settlement"}
	reject := func() {
		t.Helper()
		var out bytes.Buffer
		if reviewRecallCommand(t.Context(), strings.NewReader(`{"topic":"settlement"}`), &out) == nil || out.Len() != 0 || invoke(t.Context(), x, "review_read", input, new(reviewResult)) == nil {
			t.Fatal("unverified chat returned history")
		}
	}
	reject()
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	reject()
	must(t, a.rememberHere(t.Context(), io.Discard))
	if invoke(t.Context(), y, "review_read", input, new(reviewResult)) == nil {
		t.Fatal("MCP tool read another profile")
	}
	v := callReviewRead(t, x, input)
	if v.Answer == nil || v.Answer.ID != r || v.Question != nil || v.Phase != "answer_received" {
		t.Fatal("wrong named answer")
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	reject()
	t.Setenv("CODEX_THREAD_ID", "")
	must(t, b.policy(a.self.Name, Blocked))
	reject()
	must(t, b.policy(a.self.Name, Free))
	must(t, os.Remove(a.file("inbox", r)))
	recallCLI(t, reviewReadInput{QuestionID: q}, "no_saved_answer")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if v, err := reviewHistory(ctx, a, input); !errors.Is(err, context.Canceled) || v.Reviews != nil || v.Answer != nil {
		t.Fatal("canceled query disclosed history")
	}
}

func TestReviewRecallBeforePaging(t *testing.T) {
	f := namedReviewPair(t)
	a, b, c := f.a, f.b, newOwned(t, "third")
	ownName(t, b, "编辑")
	ownName(t, c, "编辑")
	q := reviewMsg(t, a, "NO_EXPORT 结算重试", "request", "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	r := reviewMsg(t, b, "original", reviewByID("answer", a.self.Name, q)...).entry.Message.ID
	deliver(t, f.y)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	must(t, a.rememberHere(t.Context(), io.Discard))
	save := func(n int, topic string) string {
		id := fmt.Sprintf("%032x", n)
		e := Entry{State: "delivered", Route: "local", Replies: true, PeerFingerprint: hash(c.card().Key), Message: Message{
			ID: id, From: a.self.Name, To: c.self.Name, Created: time.Now().UnixMilli() + int64(n+1), Text: "NO_EXPORT " + topic, NamedReview: true,
		}}
		storePageEntry(t, a, "sent", e)
		must(t, a.markReviewMail(id, namedReviewKey(id)))
		return id
	}
	var unrelated string
	for n := 1; n <= 15; n++ {
		unrelated = save(n, "other")
	}
	query := reviewReadInput{Topic: "结算重试"}
	if v := recallCLI(t, query, "answer_received"); v.Answer.ID != r {
		t.Fatal("missed old match")
	}
	pending := save(16, query.Topic)
	v := recallCLI(t, query, "multiple_matches")
	if len(*v.Reviews) != 2 || v.NextBefore != "" {
		t.Fatal("unanswered second match discarded")
	}
	recallCLI(t, reviewReadInput{QuestionID: pending}, "no_saved_answer")
	for n := 17; n <= 27; n++ {
		save(n, query.Topic)
	}
	v = recallCLI(t, query, "multiple_matches")
	if len(*v.Reviews) != 12 || v.NextBefore != pending {
		t.Fatal("wrong filtered pagination")
	}
	v = recallCLI(t, reviewReadInput{Topic: query.Topic, Before: v.NextBefore}, "multiple_matches")
	if len(*v.Reviews) != 1 || (*v.Reviews)[0].QuestionID != q || v.NextBefore != "" {
		t.Fatal("lost older match")
	}
	if v := recallCLI(t, reviewReadInput{QuestionID: q}, "answer_received"); v.Answer.ID != r {
		t.Fatal("wrong disambiguated answer")
	}
	var out bytes.Buffer
	if err := reviewRecallCommand(t.Context(), strings.NewReader(`{"topic":"结算重试","before":"`+unrelated+`"}`), &out); !errors.Is(err, errReviewRecentCursor) || out.Len() != 0 {
		t.Fatal("accepted unrelated cursor", err)
	}
}

func TestReviewRecallIncomplete(t *testing.T) {
	f := namedReviewPair(t)
	a, b := f.a, f.b
	q := reviewMsg(t, a, "a retry?", "request", "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	reviewMsg(t, b, "real reply", reviewByID("answer", a.self.Name, q)...)
	deliver(t, f.y)
	other := reviewMsg(t, a, "NO_EXPORT another retry?", "request", "--to", b.self.Name).entry.Message.ID
	must(t, os.WriteFile(a.file("sent", other), []byte("{"), 0600))
	t.Setenv("CODEX_THREAD_ID", testChatID)
	must(t, a.rememberHere(t.Context(), io.Discard))
	var out bytes.Buffer
	if err := reviewRecallCommand(t.Context(), strings.NewReader(`{"topic":"retry"}`), &out); !errors.Is(err, errFollowData) || out.Len() != 0 {
		t.Fatal("partial scan returned a seemingly unique answer", err)
	}
	recallCLI(t, reviewReadInput{QuestionID: q}, "answer_received")
}

func TestReviewRecallInput(t *testing.T) {
	for _, item := range []string{
		`"topic":""`, `"topic":"  "`, `"Topic":"a"`, `"topic":"a","topic":"b"`, `"topic":"a","peer":"editor"`, `"topic":"a","question_id":""`,
		`"topic":"a","before":""`, `"topic":"a","text":"send"`, `"topic":"a","wait_seconds":1`, `"question_id":"bad"`, `"topic":null`, `"question_id":"` + randomID() + `","before":"` + randomID() + `"`,
		`"topic":"` + strings.Repeat("a", 129) + `"`, `"topic":"x","approved":false`, `"topic":"x","op":"recall"`,
	} {
		if _, err := parseReviewRead([]byte(`{"op":"recall",` + item + "}")); err != errReviewReadInput {
			t.Fatal("accepted invalid MCP input")
		}
		var out bytes.Buffer
		if err := reviewRecallCommand(t.Context(), strings.NewReader("{"+item+"}"), &out); err != errRecallInput || out.Len() != 0 {
			t.Fatal("accepted invalid CLI input", err)
		}
	}
}
