package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func namedReviewPair(t *testing.T) checkFixture {
	t.Helper()
	f := localChecks(t)
	f.x.namedReviews, f.y.namedReviews = true, true
	return f
}

func reviewByID(op, peer, id string) []string {
	args := []string{op, "--peer", "@" + peer, "--question", id}
	if op == "answer" {
		args = append(args, "--approved")
	}
	return args
}

func TestNamedReviewRoundTrip(t *testing.T) {
	f := namedReviewPair(t)
	a, b := f.a, f.b
	c := newOwned(t, "other")
	ownName(t, b, "测试复核")
	ownName(t, c, "测试复核")
	x, y := reviewClient(t, a, true), reviewClient(t, b, true)
	question, reply := "NO_EXPORT Retry after timeout?", "NO_EXPORT Retry. Only one record should exist."
	// Hold for approval. A shared reservation cannot become a B-side task.
	must(t, a.policy(b.self.Name, Send))
	membership := reviewBytes(t, filepath.Join(a.owner, "account.json"))
	var ask reviewResult
	input := map[string]string{"text": question}
	returnCommand(t, a, &ask, input, "review", "request", "--to", "@"+b.self.Name)
	if ask.State != "requested" || ask.Role != "asker" || ask.Peer != b.self.Name || ask.DisplayName != "测试复核" ||
		ask.Accepted != 0 || ask.Expires-ask.Created != reviewRetention || ask.Code != "" || ask.Receipt.State != "awaiting_owner" ||
		ask.Phase != "question_unconfirmed" || ask.Question != nil || ask.Reused || ask.PeerConnectorVersion != version {
		t.Fatal("unexpected request receipt", ask)
	}
	id := ask.Receipt.ID
	if _, err := os.Lstat(filepath.Join(a.owner, reviewFile)); !os.IsNotExist(err) {
		t.Fatal("named request created an invitation visible to previous releases")
	}
	if bytes.Contains(reviewBytes(t, filepath.Join(a.owner, reviewRequestFile)), []byte(`"accepted"`)) {
		t.Fatal("named request recorded a reviewer acceptance")
	}
	retry := callReview(t, x, reviewInput{Op: "request", To: b.self.Name, Text: question})
	if !retry.Reused || retry.Receipt.ID != id || len(runFollow(t, b).Reviews) != 0 {
		t.Fatal("duplicated or exposed a held request")
	}
	for _, op := range []string{"read", "cancel", "answer"} {
		attempt := reviewInput{Op: op, Peer: a.self.Name, QuestionID: id}
		if op == "answer" {
			attempt.Approved, attempt.Text = true, reply
		}
		rejectReviewTool(t, y, attempt)
	}
	if !bytes.Equal(membership, reviewBytes(t, filepath.Join(a.owner, "account.json"))) || bytes.Contains(reviewBytes(t, filepath.Join(a.owner, reviewRequestFile)), []byte("NO_EXPORT")) {
		t.Fatal("request changed membership or shared its text in the index")
	}
	must(t, a.decide(id, "approve"))
	deliver(t, f.x)
	read := reviewInput{Op: "read", Peer: a.self.Name, QuestionID: id}
	if v := callReview(t, y, read); v.Role != "reviewer" || v.State != "requested" || v.Accepted != 0 || v.Phase != "question_received" || v.Question.Text != question || v.Answer != nil {
		t.Fatal("wrong reviewer read", v)
	}
	rows := runFollow(t, b).Reviews
	if len(rows) != 1 || rows[0].Question != id || rows[0].Next != "read_by_question" || rows[0].Role != "reviewer" {
		t.Fatal("missing resume reference", rows)
	}
	rejectReview(t, a, errReviewUnavailable, reviewByID("read", c.self.Name, id)...)
	rejectReview(t, c, errReviewUnavailable, reviewByID("cancel", a.self.Name, id)...)
	ordinary, err := b.queueDirect(t.Context(), a.self.Name, "", reply, nil, id)
	must(t, err)
	deliver(t, f.y)
	lookup := reviewByID("read", b.self.Name, id)
	if v := runReview(t, a, lookup...); v.Phase != "waiting_for_answer" || v.Answer != nil {
		t.Fatal("ordinary reply completed a formal review")
	}
	must(t, b.policy(a.self.Name, Send))
	answer := reviewInput{Op: "answer", Peer: a.self.Name, QuestionID: id, Text: reply}
	rejectReviewTool(t, y, answer)
	answer.Approved = true
	out := callReview(t, y, answer)
	if out.Phase != "answer_unconfirmed" || out.Receipt.State != "awaiting_owner" || out.Receipt.ReplyTo != id || out.Receipt.ID == ordinary.Message.ID || runReview(t, a, lookup...).Answer != nil {
		t.Fatal("owner attestation bypassed an approval or picked the wrong answer")
	}
	var repeated reviewResult
	returnCommand(t, b, &repeated, map[string]string{"text": reply}, append([]string{"review"}, reviewByID("answer", a.self.Name, id)...)...)
	if !repeated.Reused || repeated.Receipt.ID != out.Receipt.ID {
		t.Fatal("CLI and MCP used different reservations")
	}
	answer.Text = "different"
	rejectReviewTool(t, y, answer)
	must(t, b.decide(out.Receipt.ID, "approve"))
	deliver(t, f.y)
	// A can still verify its own two messages without the other profile's mail.
	must(t, os.Remove(b.file("inbox", id)))
	must(t, os.Remove(b.file("sent", out.Receipt.ID)))
	a, err = namedProfile(a.self.Name)
	must(t, err)
	if got := runReview(t, a, lookup...); got.Phase != "answer_received" || got.Answer.ID != out.Receipt.ID || got.Answer.ReplyTo != id || got.Answer.Text != reply {
		t.Fatal("lost the original answer", got)
	}
	rejectReviewTool(t, y, read)
	rejectReview(t, b, errReviewUnavailable, reviewByID("cancel", a.self.Name, id)...)
	var found History
	returnCommand(t, a, &found, map[string]any{"text": "sent", "terms": []string{"Retry"}}, "find")
	if len(found.Messages) != 1 || found.Messages[0].ReviewAnswerID != out.Receipt.ID || *found.Messages[0].LinkedReplyCount != 2 {
		t.Fatal("incorrect formal or ordinary reply attribution")
	}
}

func TestNamedReviewInvitationCompatibilityAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := namedReviewPair(t)
		a, b := f.a, f.b
		code := reviewPair(t, a, b)
		q := "Same words"
		invited := reviewMsg(t, a, q, "ask", code, "--to", b.self.Name).entry.Message.ID
		deliver(t, f.x)
		old := reviewBytes(t, filepath.Join(a.owner, reviewFile))
		direct := reviewMsg(t, a, q, "request", "--to", b.self.Name).entry.Message.ID
		deliver(t, f.x)
		if !bytes.Equal(old, reviewBytes(t, filepath.Join(a.owner, reviewFile))) {
			t.Fatal("mutated the legacy invitation book")
		}
		if invited == direct || runReview(t, b, reviewByID("read", a.self.Name, invited)...).State != "accepted" || runReview(t, b, reviewByID("read", a.self.Name, direct)...).State != "requested" {
			t.Fatal("collapsed separate modes")
		}
		ans := reviewMsg(t, b, "original answer", reviewByID("answer", a.self.Name, invited)...)
		deliver(t, f.y)
		if v := runReview(t, a, "read", code); v.Answer.ID != ans.entry.Message.ID || v.Question.ID != invited {
			t.Fatal("invitation no longer readable")
		}
		time.Sleep(24 * time.Hour)
		if len(runFollow(t, b).Reviews) != 0 {
			t.Fatal("expired review still active")
		}
		for _, id := range []string{invited, direct} {
			for _, op := range []string{"read", "cancel", "answer"} {
				r, err := parseReview(reviewByID(op, a.self.Name, id))
				must(t, err)
				if op == "answer" {
					r.text = "too late"
				}
				if _, err = b.reviewAction(t.Context(), r); !errors.Is(err, errReviewUnavailable) {
					t.Fatal("expired reference", op, err)
				}
			}
		}
		var result History
		returnCommand(t, a, &result, map[string]any{"text": "sent", "terms": []string{q}}, "find")
		if len(result.Messages) != 2 {
			t.Fatal("expired review removed original mail")
		}
		for _, row := range result.Messages {
			if !row.ReviewQuestion || (row.ID == invited) != (row.ReviewAnswerID == ans.entry.Message.ID) {
				t.Fatal("lost formal answer after expiry")
			}
		}
	})
}

func TestNamedReviewConcurrentSendersAndOppositeDirections(t *testing.T) {
	f := namedReviewPair(t)
	a, b, c := f.a, f.b, newOwned(t, "third")
	type result struct {
		v   reviewResult
		err error
	}
	race := func(from *Profile, args []string) <-chan result {
		r, err := parseReview(args)
		must(t, err)
		r.text = "Same authorized words"
		done := make(chan result, 4)
		for range cap(done) {
			profile, err := namedProfile(from.self.Name)
			must(t, err)
			go func() { v, e := profile.reviewAction(t.Context(), r); done <- result{v, e} }()
		}
		return done
	}
	collect := func(done <-chan result, peer string) string {
		t.Helper()
		id := ""
		fresh := 0
		for range cap(done) {
			got := <-done
			must(t, got.err)
			if !got.v.Reused {
				fresh++
			}
			if got.v.entry.Message.To != peer || id != "" && got.v.entry.Message.ID != id {
				t.Fatal("crossed or duplicated request")
			}
			id = got.v.entry.Message.ID
		}
		if fresh != 1 {
			t.Fatal("incorrect reservation count", fresh)
		}
		return id
	}
	ab := race(a, []string{"request", "--to", b.self.Name})
	cb := race(c, []string{"request", "--to", b.self.Name})
	ba := race(b, []string{"request", "--to", a.self.Name})
	one, two, three := collect(ab, b.self.Name), collect(cb, b.self.Name), collect(ba, a.self.Name)
	if one == two || two == three || one == three {
		t.Fatal("crossed senders")
	}
	deliver(t, f.x)
	deliver(t, f.y)
	rejectReview(t, b, errReviewUnavailable, reviewByID("read", a.self.Name, two)...)
	rejectReview(t, b, errReviewUnavailable, reviewByID("cancel", c.self.Name, two)...)
	r1 := race(b, reviewByID("answer", a.self.Name, one))
	r2 := race(a, reviewByID("answer", b.self.Name, three))
	first, second := collect(r1, a.self.Name), collect(r2, b.self.Name)
	deliver(t, f.x)
	deliver(t, f.y)
	if runReview(t, a, reviewByID("read", b.self.Name, one)...).Answer.ID != first || runReview(t, b, reviewByID("read", a.self.Name, three)...).Answer.ID != second {
		t.Fatal("swapped replies")
	}
	if closed := runReview(t, c, reviewByID("cancel", b.self.Name, two)...); closed.OwnDelivery != "cancelled" || !c.isCancelled(two) || len(runFollow(t, b).Reviews) != 2 {
		t.Fatal("cancellation affected a different conversation")
	}
}

func TestNamedReviewRequiresLocalPairAndThisChat(t *testing.T) {
	a, b := localReviewers(t)
	ask, err := parseReview([]string{"request", "--to", "editor"})
	must(t, err)
	ask.text = "approved"
	reject := func(want error) {
		t.Helper()
		if v, err := a.reviewAction(t.Context(), ask); !errors.Is(err, want) || v != (reviewResult{}) {
			t.Fatalf("wrong rejection %v for %v", err, want)
		}
	}
	// Remote members, even with the same exact card, are out of scope.
	account, err := loadOwner(a.owner)
	must(t, err)
	remote := account
	remote.Local, remote.Remote = []Card{a.card()}, []Card{b.card()}
	must(t, remote.save(a.owner))
	reject(errReviewUnavailable)
	must(t, account.save(a.owner))
	must(t, b.policy(a.self.Name, Blocked))
	reject(errReviewUnavailable)
	must(t, b.policy(a.self.Name, Free))
	t.Setenv("CODEX_THREAD_ID", testChatID)
	reject(errFollowIdentity)
	must(t, b.rememberHere(t.Context(), io.Discard))
	reject(errChatConflict)
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	reject(errNoChatIdentity)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", "")
	path := filepath.Join(a.owner, reviewRequestFile)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("failed attempt modified review book")
	}
	id := reviewMsg(t, a, ask.text, "request", "--to", "editor").entry.Message.ID
	t.Setenv("CODEX_THREAD_ID", testChatID)
	rejectReview(t, a, errChatConflict, reviewByID("cancel", "editor", id)...)
	t.Setenv("CODEX_THREAD_ID", "")
	must(t, b.policy(a.self.Name, Blocked))
	reject(errReviewUnavailable)
	rejectReview(t, a, errReviewUnavailable, reviewByID("read", "editor", id)...)
	if got := runReview(t, a, reviewByID("cancel", "editor", id)...); got.OwnDelivery != "cancelled" || got.Peer != "" || got.Question != nil || !a.isCancelled(id) {
		t.Fatal("block prevented closing only our own delivery")
	}
	must(t, b.policy(a.self.Name, Free))
	rejectReview(t, a, errReviewUnavailable, reviewByID("read", "editor", id)...)
	must(t, editAccount(t.Context(), []string{"remove", "editor", hash(b.card().Key)[:24]}, io.Discard))
	reject(errReviewUnavailable)
}

func TestNamedReviewStrictSelectorsAndApproval(t *testing.T) {
	id := randomID()
	for _, args := range [][]string{
		{"request", "--to", "测试复核"}, {"request", "--to", "@@editor"}, {"request", "--to", "editor", "--approved"},
		{"answer", "--peer", "editor", "--question", id}, {"answer", "--peer", "editor", "--question", id, "--approved", "no"},
		{"answer", "--peer", "editor", "--question", newReviewCode(), "--approved"}, {"read", "--peer", "editor", "--question", "ref:" + id},
		{"read", "--peer", "editor", "--question", id, "--wait", "0"}, {"read", "--peer", "editor", "--question", id, "--wait", "121"},
		{"cancel", "--peer", "editor", "--question", id, "--approved"}, {"status", "--peer", "editor", "--question", id},
	} {
		if _, err := parseReview(args); err == nil {
			t.Fatal("accepted mixed or invalid review selector", args[0])
		}
	}
	for _, raw := range []string{
		`{"op":"request","to":"editor","text":"ok","files":[]}`,
		`{"op":"request","to":"editor","text":"ok","code":""}`,
		`{"op":"request","to":"editor","text":"ok","approved":true}`,
		`{"op":"request","to":"editor","text":"ok","text":"changed"}`,
		`{"op":"request","to":"editor","text":""}`,
		`{"op":"read","peer":"editor","question_id":"ID","code":""}`,
		`{"op":"read","peer":"editor","question_id":"ID","wait_seconds":0}`,
		`{"op":"answer","peer":"editor","question_id":"ID","text":"ok","approved":false}`,
		`{"op":"answer","peer":"editor","question_id":"ID","text":"ok","approved":true,"approved":true}`,
		`{"op":"answer","peer":"editor","question_id":"ID","text":"ok","approved":true,"reply_to":"ID"}`,
		`{"op":"cancel","peer":"editor","question_id":"ID","text":""}`,
	} {
		if _, err := parseReviewTool([]byte(strings.ReplaceAll(raw, "ID", id))); err == nil {
			t.Fatal("accepted mixed or invalid MCP review selector", raw)
		}
	}
}

func TestNamedReviewOfflineQueueAndUpgrade(t *testing.T) {
	f := namedReviewPair(t)
	a, b := f.a, f.b
	request, err := parseReview([]string{"request", "--to", b.self.Name})
	must(t, err)
	request.text = "Only the question"
	for _, p := range []*Profile{a, b} {
		marker := filepath.Join(p.path, connectorFile)
		must(t, writeJSON(marker, "old/groups-7"))
		if _, err := a.reviewAction(t.Context(), request); !errors.Is(err, errReviewReceiver) {
			t.Fatal("no upgrade guidance", err)
		}
		must(t, writeJSON(marker, connectorMarker))
	}
	asked, err := a.reviewAction(t.Context(), request)
	must(t, err)
	id := asked.entry.Message.ID
	// Pretend B stopped and reconnected on an older version before transfer.
	f.x.namedReviews = false
	deliver(t, f.x)
	got := runReview(t, a, reviewByID("read", b.self.Name, id)...)
	if got.Question.State != "awaiting_peer_upgrade" || !strings.Contains(got.SourceNotice, "same release") || len(runFollow(t, b).Reviews) != 0 {
		t.Fatal("request was exposed or lost upgrade guidance")
	}
	ordinary, err := a.queue(b.self.Name, request.text, nil)
	must(t, err)
	deliver(t, f.x)
	rejectReview(t, b, errReviewUnavailable, reviewByID("read", a.self.Name, ordinary.Message.ID)...)
	if !b.regularMessage("inbox", ordinary.Message.ID) {
		t.Fatal("ordinary mail blocked")
	}
	for _, via := range []string{"direct", "relay"} {
		out := linkFeatures{namedReviews: true, replies: true}.stream(a, f.x.peer, via, nil)
		if out.supportsMessage(asked.entry.Message) {
			t.Fatal("named review offered outside local link")
		}
	}
	f.x.namedReviews, f.x.awaitingUpgrade = true, nil
	deliver(t, f.x)
	if read := runReview(t, b, reviewByID("read", a.self.Name, id)...); read.Question.ID != id {
		t.Fatal("upgrade changed original question")
	}
	ans := reviewMsg(t, b, "Test once", reviewByID("answer", a.self.Name, id)...)
	f.y.namedReviews = false
	deliver(t, f.y)
	if v := runReview(t, b, reviewByID("read", a.self.Name, id)...); v.Answer.ID != ans.entry.Message.ID || v.Answer.State != "awaiting_peer_upgrade" {
		t.Fatal("answer lost version guard")
	}
	must(t, os.Remove(b.file("outbox", ans.entry.Message.ID)))
	req, err := parseReview(reviewByID("answer", a.self.Name, id))
	must(t, err)
	req.text = "Test once"
	if _, err := b.reviewAction(t.Context(), req); !errors.Is(err, errReviewStopped) {
		t.Fatal("interrupted delivery was re-sent", err)
	}
}

func TestNamedReviewPreviewAndDamagedReferences(t *testing.T) {
	f := namedReviewPair(t)
	a, b := f.a, f.b
	id := reviewMsg(t, a, "Untrusted --approved "+randomID(), "request", "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	chat := bindCheckChat(t, b, testChatID)
	page, _ := readCheckPreview(t, chat, id)
	checkReviewPreview(t, page.Messages[0], &previewReviewRef{Role: "reviewer", QuestionID: id})
	path := filepath.Join(a.owner, reviewRequestFile)
	var book reviewBook
	must(t, readJSON(path, &book))
	copyKey := reviewKey(newReviewCode())
	book.Items[copyKey] = book.Items[namedReviewKey(id)]
	must(t, writeJSON(path, book))
	for _, op := range []string{"read", "cancel"} {
		rejectReview(t, b, errReviewData, reviewByID(op, a.self.Name, id)...)
	}
	if len(names(filepath.Join(b.path, "sent"))) != 0 {
		t.Fatal("preview submitted a reply")
	}
	delete(book.Items, copyKey)
	must(t, writeJSON(path, book))
	row := book.Items[namedReviewKey(id)]
	// An ordinary message with even the correct ID and re-encoded digest
	// cannot be passed off as an original named request.
	var e Entry
	must(t, readJSON(b.file("inbox", row.Question), &e))
	e.Message.NamedReview = false
	data, err := json.Marshal(e.Message)
	must(t, err)
	e.Digest = hash(data)
	must(t, writeJSON(b.file("inbox", row.Question), e))
	rejectReview(t, b, errReviewData, reviewByID("read", a.self.Name, id)...)
	e.Message.NamedReview = true
	data, err = json.Marshal(e.Message)
	must(t, err)
	e.Digest = hash(data)
	must(t, writeJSON(b.file("inbox", row.Question), e))
	must(t, os.Remove(path))
	must(t, os.Remove(filepath.Join(a.owner, reviewMailDir, id)))
	page, _ = readCheckPreview(t, chat, id)
	checkReviewPreview(t, page.Messages[0], nil)
}
