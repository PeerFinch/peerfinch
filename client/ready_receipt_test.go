//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Once access should expire without changing new messages approved later.
func TestReadyFromOnceNextDay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := readyQuestionChats(t)
		read, result, _ := askOnce(t, "zh", onceTestQuestion)
		entryHost(t, entryB)
		item := checkOnce(t, "read", read, nil)
		checkOnce(t, "reply", `{"answer_code":"`+item.AnswerCode+`","text":"`+onceTestAnswer+`"}`, nil)
		entryHost(t, entryA)
		var buf bytes.Buffer
		must(t, readyFromOnce(t.Context(), strings.NewReader(result), &buf, false))
		var r questionReadiness
		must(t, json.Unmarshal(buf.Bytes(), &r))
		if r != readyQuestionCLI(t, "ready") {
			t.Fatal("wrong initial pair")
		}
		q, err := a.queueHere(t.Context(), r.Peer, hereQuestion{Pair: r.Pair, Text: "Allow adjacent bookings?", Wait: 1})
		must(t, err)
		ca, err := a.get(r.Peer)
		must(t, err)
		cb, err := b.get(r.Self)
		must(t, err)
		x, y := &transfer{p: a, peer: ca, replies: true}, &transfer{p: b.Profile, peer: cb, replies: true}
		x.send, y.send = y.receive, x.receive
		deliver(t, x)
		entryHost(t, entryB)
		answer, err := b.queueDirect(t.Context(), r.Self, "", "Yes, if they only touch.", nil, q.Message.ID)
		must(t, err)
		deliver(t, y)
		entryHost(t, entryA)
		time.Sleep(25 * time.Hour)
		checkOnce(t, "result", result, errOnceLocal)
		buf.Reset()
		if readyFromOnce(t.Context(), strings.NewReader(result), &buf, false) != errReadyFromOnce || buf.Len() != 0 {
			t.Fatal("once match survived 25 hours")
		}
		fresh, err := namedProfile(r.Self)
		must(t, err)
		page, err := fresh.repliesPage(t.Context(), r.Peer, q.Message.ID, "")
		must(t, err)
		if len(page.Messages) != 1 || page.Messages[0].ID != answer.Message.ID || page.Messages[0].ReplyTo != q.Message.ID || page.Messages[0].Text != answer.Message.Text {
			t.Fatal("lost linked answer after 25 hours")
		}
		current := readyQuestionCLI(t, "ready")
		follow, err := fresh.queueHere(t.Context(), r.Peer, hereQuestion{Pair: current.Pair, Text: "And empty intervals?", Wait: 1, Follow: messageRef(answer.Message.ID)})
		must(t, err)
		thread, err := fresh.directThread(t.Context(), r.Peer, q.Message.ID, "")
		must(t, err)
		linked := false
		for _, line := range thread.Messages {
			if line.ID == follow.Message.ID && line.FollowUpTo == answer.Message.ID {
				linked = true
			}
		}
		if follow.State != "queued" || !linked {
			t.Fatal("lost follow up reference")
		}
	})
}

// Verify that a lookup reads a particular answer without extending the record
// or mutating the profiles, cursor or mail. Reject a second reviewer even when
// both answers exist and the first invitation was answered by the ready agent.
func TestReadyFromOnceReadOnly(t *testing.T) {
	a, _ := readyQuestionChats(t)
	cfg := &Profile{path: filepath.Dir(a.owner)}
	expected, err := json.Marshal(readyQuestionCLI(t, "ready"))
	must(t, err)
	probe := func(ctx context.Context, body io.Reader, ok bool) {
		t.Helper()
		snap := taskHistoryDisk(t, cfg)
		var out bytes.Buffer
		err := readyFromOnce(ctx, body, &out, false)
		if ok {
			must(t, err)
			if !bytes.Equal(out.Bytes(), append(expected, '\n')) {
				t.Fatal("extra data")
			}
		} else if err != errReadyFromOnce || out.Len() != 0 {
			t.Fatal("unexpected result")
		}
		if !maps.Equal(snap, taskHistoryDisk(t, cfg)) {
			t.Fatal("changed disk state")
		}
	}
	answer := func(session, invitation string) {
		entryHost(t, session)
		code := checkOnce(t, "read", invitation, nil).AnswerCode
		checkOnce(t, "reply", oncePairReply(code, onceTestAnswer), nil)
		entryHost(t, entryA)
	}
	for _, pair := range []bool{false, true} {
		f := askOnceHere(t, onceTestQuestion, pair)
		answer(entryB, f.read)
		probe(t.Context(), strings.NewReader(f.result), true)
		probe(t.Context(), askHereRead{strings.NewReader(f.result), func() { entryHost(t, testChatID) }}, false)
		entryHost(t, entryA)
		ctx, cancel := context.WithCancel(t.Context())
		probe(ctx, askHereRead{strings.NewReader(f.result), cancel}, false)
		probe(t.Context(), strings.NewReader(f.result), true)
	}
	r := checkOnce(t, "ask --lang zh --two", `{"text":"`+onceTestQuestion+`"}`, nil)
	two := inspectTwoReceipt(t, r)
	answer(entryB, two.b)
	answer(twoThirdChat, two.c)
	probe(t.Context(), strings.NewReader(two.owner), false)
}

// A receipt can rule out setup before either chat connects. Eligibility is
// not readiness: no profile, address, pair token or historical text is needed.
func TestReadyFromOnceBeforeSetup(t *testing.T) {
	useHome(t)
	entryHost(t, entryA)
	read, result, _ := askOnce(t, "zh", onceTestQuestion)
	dir, err := onceDir(false)
	must(t, err)
	scope := &Profile{path: filepath.Dir(dir)}
	probe := func(command, body string, ok bool) {
		t.Helper()
		before := taskHistoryDisk(t, scope)
		var out bytes.Buffer
		err := selectAgent(t.Context(), strings.Fields(command), strings.NewReader(body), &out)
		if ok {
			must(t, err)
			if out.String() != "{\"state\":\"eligible\"}\n" {
				t.Fatal("extra data")
			}
		} else if err == nil || out.Len() != 0 {
			t.Fatal("unexpected answer", command)
		}
		if !maps.Equal(before, taskHistoryDisk(t, scope)) {
			t.Fatal("eligibility changed disk state")
		}
	}
	const command = "ready --from-once --receipt-only --approved"
	probe(command, result, false)
	entryHost(t, entryB)
	code := checkOnce(t, "read", read, nil).AnswerCode
	entryHost(t, entryA)
	probe(command, result, false)
	entryHost(t, entryB)
	checkOnce(t, "reply", oncePairReply(code, onceTestAnswer), nil)
	probe(command, result, false)
	entryHost(t, entryA)
	probe(command, result, true)
	probe(command, read, false)
	probe(command, result+result, false)
	probe(command, "{}", false)
	probe("ready --from-once --approved", result, false)
	probe("ready --from-once --receipt-only", result, false)
	probe(command+" extra", result, false)
	probe(command, result, true)
	checkOnce(t, "forget", result, nil)
	probe(command, result, false)
}

// Older records compare case-insensitive chat IDs. Real host bindings are
// case-sensitive. Never select a different listener under the same UUID.
func TestReadyFromOnceOriginalSpelling(t *testing.T) {
	a, _ := readyQuestionChats(t)
	const lower = entryB
	upper := strings.ToUpper(lower)
	if upper == lower || entryA == strings.ToUpper(entryA) {
		t.Fatal("fixture needs mixed case")
	}
	check := func(body string, want string) {
		t.Helper()
		var out bytes.Buffer
		err := readyFromOnce(t.Context(), strings.NewReader(body), &out, false)
		if want == "" {
			if err != errReadyFromOnce || out.Len() != 0 {
				t.Fatal("selected a substitute")
			}
			return
		}
		must(t, err)
		var got questionReadiness
		must(t, json.Unmarshal(out.Bytes(), &got))
		if got.State != "ready" || got.Peer != want || got.Self != a.self.Name {
			t.Fatal("selected the wrong chat")
		}
	}
	question := func(ask, readBy, answerBy string) string {
		t.Helper()
		entryHost(t, ask)
		read, result, _ := askOnce(t, "zh", onceTestQuestion)
		entryHost(t, readBy)
		code := checkOnce(t, "read", read, nil).AnswerCode
		entryHost(t, answerBy)
		checkOnce(t, "reply", oncePairReply(code, onceTestAnswer), nil)
		entryHost(t, entryA)
		return result
	}
	// Only the lowercase chat is connected. It never saw the question.
	original := question(entryA, upper, upper)
	check(original, "")
	check(question(strings.ToUpper(entryA), lower, lower), "")
	check(question(entryA, upper, lower), "")
	check(question(entryA, lower, upper), "")
	check(question(entryA, lower, lower), "editor")
	// Both are connected now. Only the original reviewer qualifies.
	c := bindTaskChat(t, newOwned(t, "other-reader"), upper)
	c.state.Started, c.state.Result = time.Now().UnixMilli(), "ready"
	c.save(t)
	entryHost(t, entryA)
	check(original, "other-reader")
	check(question(entryA, lower, lower), "editor")
}

func TestReadyFromOnceOlderOrDamaged(t *testing.T) {
	readyQuestionChats(t)
	prepare := func() (string, onceRequest) {
		t.Helper()
		read, result, _ := askOnce(t, "zh", onceTestQuestion)
		entryHost(t, entryB)
		code := checkOnce(t, "read", read, nil).AnswerCode
		checkOnce(t, "reply", oncePairReply(code, onceTestAnswer), nil)
		entryHost(t, entryA)
		dir, err := onceDir(false)
		must(t, err)
		q := onceRequest{op: "result", dir: dir}
		must(t, q.parse(strings.NewReader(result)))
		return result, q
	}
	check := func(body string) {
		t.Helper()
		for _, preflight := range []bool{true, false} {
			var out bytes.Buffer
			if readyFromOnce(t.Context(), strings.NewReader(body), &out, preflight) != errReadyFromOnce || out.Len() != 0 {
				t.Fatal("unverified match")
			}
		}
		if got := checkOnce(t, "result", body, nil); got.Text != onceTestAnswer {
			t.Fatal("lost a valid answer")
		}
	}
	first, q := prepare()
	second, other := prepare()
	marker, err := os.ReadFile(other.chatsPath())
	must(t, err)
	must(t, os.WriteFile(q.chatsPath(), marker, 0600))
	check(first)
	must(t, os.WriteFile(q.chatsPath(), []byte("{}"), 0600))
	check(first)
	must(t, os.Remove(q.chatsPath()))
	check(first)
	checkOnce(t, "forget", first, nil)
	checkOnce(t, "forget", second, nil)
}
