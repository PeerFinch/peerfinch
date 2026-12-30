package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The asynchronous side never calls t.Fatal or relies on a previous connection.
type fgCall struct {
	v   reviewResult
	err error
}

func startFG(ctx context.Context, p *Profile, text string, args ...string) <-chan fgCall {
	done := make(chan fgCall, 1)
	go func() {
		var out bytes.Buffer
		data, _ := json.Marshal(map[string]string{"text": text})
		err := selectAgent(ctx, append([]string{"as", p.self.Name, "review"}, args...), bytes.NewReader(data), &out)
		var v reviewResult
		if err == nil {
			err = json.Unmarshal(out.Bytes(), &v)
		}
		done <- fgCall{v, err}
	}()
	return done
}

func finishFG(t *testing.T, done <-chan fgCall) reviewResult {
	t.Helper()
	select {
	case r := <-done:
		must(t, r.err)
		if r.v.Running == nil || *r.v.Running {
			t.Fatal("receiver still running")
		}
		return r.v
	case <-time.After(8 * time.Second):
		t.Fatal("foreground call did not finish")
	}
	return reviewResult{}
}

func awaitFG(t *testing.T, p *Profile, code string) {
	t.Helper()
	end := time.Now().Add(3 * time.Second)
	for time.Now().Before(end) {
		if p.foregroundHeld(reviewKey(code)) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("foreground endpoint not acquired")
}

func TestScopedReviewCLI(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	other := newOwned(t, "third")
	otherCode := reviewPair(t, a, b)
	// Queue three independent pieces of work. Their text, approval and
	// receipts must not move, even for another review with the same participants.
	old := reviewMsg(t, a, "different review", "ask", otherCode, "--to", b.self.Name).entry.Message.ID
	mail, err := a.queue(b.self.Name, "ordinary chat", nil)
	must(t, err)
	must(t, a.policy(other.self.Name, Both))
	third, err := a.queue(other.self.Name, "pending owner action", nil)
	must(t, err)
	saved := map[string][]byte{}
	for _, id := range []string{old, mail.Message.ID, third.Message.ID} {
		for _, folder := range []string{"sent", "outbox"} {
			file := a.file(folder, id)
			saved[file] = reviewBytes(t, file)
		}
	}
	pending := a.file("pending", third.Message.ID)
	saved[pending] = reviewBytes(t, pending)
	waiting := startFG(t.Context(), b, "", "read", code, "--foreground", "4")
	awaitFG(t, b, code)
	status := runReview(t, a, "status", code)
	if status.PeerRunning == nil || !*status.PeerRunning || status.PeerConnectorVersion != version {
		t.Fatal("missing matched receiver version")
	}
	q := strings.Repeat("界", 4000)
	ask := startFG(t.Context(), a, q, "ask", code, "--to", b.self.Name, "--foreground", "5")
	got := finishFG(t, waiting)
	if got.ForegroundStatus != "complete" || got.Phase != "question_received" || got.Question.Text != q || got.Answer != nil {
		t.Fatalf("bad question %+v", got)
	}
	if b.running() {
		t.Fatal("B stayed online while preparing an answer")
	}
	if !strings.Contains(got.SourceNotice, "--foreground") {
		t.Fatal("resume guide did not identify a temporary question")
	}
	// An older guide might switch to an unscoped or by-ID command on
	// resumption. Neither may enqueue an answer for a future receiver.
	for _, argv := range [][]string{
		{"answer", code, "--reply-to", got.Question.ID},
		{"answer", "--peer", a.self.Name, "--question", got.Question.ID, "--approved"},
	} {
		if v := <-startFG(t.Context(), b, "one useful test", argv...); !errors.Is(v.err, errReviewScopedAnswer) || v.v.Receipt != nil {
			t.Fatalf("unexpected ordinary answer %+v, error %v", v.v, v.err)
		}
	}
	if len(names(filepath.Join(b.path, "outbox"))) != 0 || runReview(t, b, "read", code).Answer != nil {
		t.Fatal("ordinary send leaked into the queue")
	}
	answer := finishFG(t, startFG(t.Context(), b, "one useful test", "answer", code, "--reply-to", got.Question.ID, "--foreground", "4"))
	found := finishFG(t, ask)
	if answer.Phase != "answer_delivered" || answer.ForegroundStatus != "complete" || found.ForegroundStatus != "complete" || found.Phase != "answer_received" ||
		found.Answer.ID != answer.Receipt.ID || found.Answer.ReplyTo != found.Question.ID || found.Answer.Text != "one useful test" ||
		found.Question.ID != got.Question.ID || found.Receipt.State != "delivered" || found.Receipt.Route != "local" {
		t.Fatalf("wrong answer %+v / %+v", found, answer)
	}
	for path, before := range saved {
		if !bytes.Equal(before, reviewBytes(t, path)) {
			t.Fatal("unrelated state changed", path)
		}
	}
	for _, p := range []*Profile{a, b} {
		if p.running() || p.foregroundHeld(reviewKey(code)) || len(names(filepath.Join(p.path, "inbox"))) != 1 {
			t.Fatal("crossed queues or receiver leak")
		}
		for _, file := range []string{connectorFile, readyFile, startFile, ".routes.json", ".review-port-" + reviewKey(code) + ".json"} {
			if _, err := os.Stat(filepath.Join(p.path, file)); !os.IsNotExist(err) {
				t.Fatal("unexpected endpoint artifact", file)
			}
		}
	}
	if len(names(filepath.Join(other.path, "inbox"))) != 0 {
		t.Fatal("third agent received mail")
	}
}

func TestScopedReviewBothTimeoutsAndDeduplication(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	ask := []string{"ask", code, "--to", b.self.Name, "--foreground", "1"}
	waiting := finishFG(t, startFG(t.Context(), a, "one question", ask...))
	if waiting.ForegroundStatus != "timeout" || waiting.Phase != "question_unconfirmed" || waiting.Receipt.State != "queued" ||
		waiting.Receipt.PendingDelivery.NextAction != "review_foreground" {
		t.Fatalf("not a private queue %+v", waiting)
	}
	qid := waiting.Receipt.ID
	// A regular current or older connector only processes out, never this queue.
	var pending Pending
	must(t, readJSON(a.file("outbox", qid), &pending))
	if pending.Direction == "out" {
		t.Fatal("legacy endpoint can send this item")
	}
	c, err := a.get(b.self.Name)
	must(t, err)
	ordinary := linkFeatures{replies: true}.stream(a, c, "local", func(f frame) error { t.Fatal("unexpected offer", f.Type); return nil })
	must(t, ordinary.offer())
	if result := <-startFG(t.Context(), a, "other question", ask...); !errors.Is(result.err, errReviewRecorded) {
		t.Fatal("replacement allowed", result.err)
	}
	wait := startFG(t.Context(), a, "", "read", code, "--foreground", "1")
	received := finishFG(t, startFG(t.Context(), b, "", "read", code, "--foreground", "3"))
	after := finishFG(t, wait)
	if received.Question.ID != qid || after.Phase != "waiting_for_answer" || after.Receipt.State != "delivered" || after.ForegroundStatus != "timeout" {
		t.Fatalf("wrong recovery %+v", after)
	}
	answer := finishFG(t, startFG(t.Context(), b, "approved answer", "answer", code, "--reply-to", qid, "--foreground", "1"))
	if answer.ForegroundStatus != "timeout" || answer.Phase != "answer_unconfirmed" || answer.Receipt.State != "queued" {
		t.Fatal("answer not retained")
	}
	r := startFG(t.Context(), a, "", "read", code, "--foreground", "3")
	bDone := finishFG(t, startFG(t.Context(), b, "", "read", code, "--foreground", "3"))
	aDone := finishFG(t, r)
	if bDone.Phase != "answer_delivered" || aDone.Phase != "answer_received" || aDone.Answer.ID != answer.Receipt.ID || aDone.Answer.ReplyTo != qid {
		t.Fatal("wrong recovered answer")
	}
	again := finishFG(t, startFG(t.Context(), a, "one question", ask...))
	if !again.Reused || again.Receipt.ID != qid || again.Answer.ID != answer.Receipt.ID {
		t.Fatal("did not reuse exact question")
	}
	for _, p := range []*Profile{a, b} {
		if len(names(filepath.Join(p.path, "sent"))) != 1 || len(names(filepath.Join(p.path, "inbox"))) != 1 ||
			len(names(filepath.Join(p.path, "outbox"))) != 0 || p.running() {
			t.Fatal("unexpected mail or receiver")
		}
	}
}

func TestScopedReviewRejectsWrongContext(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	for _, args := range [][]string{
		{"invite", "--foreground", "2"}, {"preview", code, "--foreground", "2"}, {"status", code, "--foreground", "0"},
		{"read", code, "--foreground", "0"}, {"read", code, "--foreground", "241"}, {"read", code, "--foreground", "3", "--wait", "2"},
		{"read", "--peer", b.self.Name, "--question", randomID(), "--foreground", "1"},
		{"answer", code, "--reply-to", randomID(), "--foreground", "1", "--approved"},
	} {
		if _, err := parseReview(args); err == nil {
			t.Fatal("accepted", args)
		}
	}
	req, err := parseReview([]string{"read", code, "--foreground", "240"})
	must(t, err)
	if req.foreground != 240*time.Second {
		t.Fatal("wrong time limit")
	}
	third := newOwned(t, "third")
	rejectReview(t, third, errReviewUnavailable, "read", code, "--foreground", "1")
	for _, p := range []*Profile{a, b} {
		lock, err := p.endpointLock()
		must(t, err)
		clear, err := p.publishVersion()
		must(t, err)
		rejectReview(t, b, errReviewForegroundBusy, "read", code, "--foreground", "1")
		if !p.running() || reviewVersion(p) != version {
			t.Fatal("touched a different receiver")
		}
		clear()
		must(t, lock.Close())
	}
	if got := <-startFG(t.Context(), a, "one question", "ask", code, "--to", third.self.Name, "--foreground", "1"); !errors.Is(got.err, errReviewUnavailable) {
		t.Fatal("changed recipient accepted")
	}
	if len(names(filepath.Join(a.path, "sent"))) != 0 {
		t.Fatal("unexpected sent mail")
	}
	t.Setenv("CODEX_THREAD_ID", "9ea84e3d-c884-4504-ab3d-c356f6d5e4ce")
	rejectReview(t, b, errFollowIdentity, "read", code, "--foreground", "1")
}

func TestScopedReviewCancellationAndParallel(t *testing.T) {
	a, b := localReviewers(t)
	first, second := reviewPair(t, a, b), reviewPair(t, a, b)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	waiting := startFG(ctx, b, "", "read", first, "--foreground", "240")
	awaitFG(t, b, first)
	rejectReview(t, b, errReviewForegroundBusy, "read", first, "--foreground", "1")
	r := <-startFG(t.Context(), a, "new question", "ask", second, "--to", b.self.Name, "--foreground", "1")
	if !errors.Is(r.err, errReviewForegroundBusy) {
		t.Fatal("cross-invitation activity", r.err)
	}
	cancel()
	select {
	case done := <-waiting:
		if !errors.Is(done.err, context.Canceled) || b.running() {
			t.Fatal("cancelled command stayed alive", done.err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel slow")
	}
	pending := startFG(t.Context(), a, "one approved question", "ask", first, "--to", b.self.Name, "--foreground", "240")
	end := time.Now().Add(3 * time.Second)
	for runReview(t, a, "read", first).Question == nil {
		if time.Now().After(end) {
			t.Fatal("question not queued")
		}
		time.Sleep(10 * time.Millisecond)
	}
	closed := runReview(t, a, "cancel", first)
	if closed.OwnDelivery != "cancelled" {
		t.Fatal("did not cancel queue")
	}
	select {
	case done := <-pending:
		if !errors.Is(done.err, errReviewUnavailable) || a.running() {
			t.Fatal("closed review active", done.err)
		}
	case <-time.After(time.Second):
		t.Fatal("review cancellation slow")
	}
	if len(names(filepath.Join(a.path, "outbox"))) != 0 || len(names(filepath.Join(b.path, "inbox"))) != 0 {
		t.Fatal("cancelled mail moved")
	}
}

func TestScopedReviewApprovals(t *testing.T) {
	for _, choice := range []string{"approve", "deny"} {
		t.Run(choice, func(t *testing.T) {
			a, b := localReviewers(t)
			code := reviewPair(t, a, b)
			must(t, a.policy(b.self.Name, Send))
			must(t, b.policy(a.self.Name, Both))
			question := finishFG(t, startFG(t.Context(), a, "check exactly once", "ask", code, "--to", b.self.Name, "--foreground", "2"))
			if question.ForegroundStatus != "awaiting_owner" || question.Receipt.State != "awaiting_owner" {
				t.Fatal("sender approval bypassed")
			}
			id := question.Receipt.ID
			must(t, a.policy(b.self.Name, Free))
			if current := finishFG(t, startFG(t.Context(), a, "", "read", code, "--foreground", "2")); current.ForegroundStatus != "awaiting_owner" {
				t.Fatal("policy change bypassed review")
			}
			must(t, a.decide(id, "approve"))
			requester := startFG(t.Context(), a, "", "read", code, "--foreground", "3")
			reviewing := finishFG(t, startFG(t.Context(), b, "", "read", code, "--foreground", "3"))
			sender := finishFG(t, requester)
			if sender.ForegroundStatus != "awaiting_peer" || sender.Receipt.State != "awaiting_peer" ||
				reviewing.ForegroundStatus != "awaiting_owner" || reviewing.Question != nil || b.regularMessage("inbox", id) {
				t.Fatalf("not withheld %+v / %+v", sender, reviewing)
			}
			must(t, b.policy(a.self.Name, Free))
			must(t, b.decide(id, choice))
			pending := startFG(t.Context(), a, "", "read", code, "--foreground", "2")
			bResult := finishFG(t, startFG(t.Context(), b, "", "read", code, "--foreground", "2"))
			aResult := finishFG(t, pending)
			if choice == "deny" {
				if aResult.ForegroundStatus != "refused" || aResult.Receipt.State != "refused" || bResult.ForegroundStatus != "refused" ||
					bResult.Question != nil || b.regularMessage("inbox", id) || a.regularMessage("outbox", id) {
					t.Fatal("refusal ignored")
				}
				if retry := finishFG(t, startFG(t.Context(), a, "", "read", code, "--foreground", "1")); retry.ForegroundStatus != "refused" {
					t.Fatal("denied send was restarted")
				}
			} else if bResult.Phase != "question_received" || bResult.Question.ID != id || aResult.Receipt.State != "delivered" {
				t.Fatal("approved question did not arrive")
			}
		})
	}
}

func TestScopedReviewNoApprovalSweep(t *testing.T) {
	a, b := localReviewers(t)
	third := newOwned(t, "third")
	code := reviewPair(t, a, b)
	must(t, a.policy(b.self.Name, Both))
	stale := time.Now().Add(-25 * time.Hour).UnixMilli()
	saved := map[string][]byte{}
	for range pendingLimit {
		id := randomID()
		file := a.file("pending", id)
		must(t, writeJSON(file, Pending{id, third.self.Name, hash([]byte(id)), "in", stale}))
		saved[file] = reviewBytes(t, file)
	}
	// A stale receiver marker must not enable garbage collection of third-party requests.
	clear, err := a.publishVersion()
	must(t, err)
	defer clear()
	r := <-startFG(t.Context(), a, "approved text", "ask", code, "--to", b.self.Name, "--foreground", "1")
	if !errors.Is(r.err, errPendingFull) {
		t.Fatal("unexpected capacity decision", r.err)
	}
	for file, buf := range saved {
		if !bytes.Equal(buf, reviewBytes(t, file)) {
			t.Fatal("swept unrelated approval")
		}
	}
	if len(names(filepath.Join(a.path, "decisions"))) != 0 || runReview(t, a, "read", code).Phase != "not_asked" {
		t.Fatal("touched other decisions or reserved ID")
	}
}

func scopedTestStream(t *testing.T, p, peer *Profile, code string, send func(frame) error) *transfer {
	t.Helper()
	read := reviewRequest{op: "read", key: reviewKey(code), foreground: time.Second}
	v, err := p.reviewAction(t.Context(), read)
	must(t, err)
	c, err := p.get(peer.self.Name)
	must(t, err)
	scope := &foregroundReview{p: p, peer: c, read: read, ctx: t.Context(), asker: v.Role == "asker", original: *v.invitation}
	stream := linkFeatures{replies: true, foreground: scope}.stream(p, c, "local", send)
	return &stream
}

func TestScopedReviewLostReceipt(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	// Simulate a transport failure *after* the recipient saved each body.
	for _, answer := range []bool{false, true} {
		sender, receiver := a, b
		args := []string{"ask", code, "--to", b.self.Name, "--foreground", "1"}
		if answer {
			sender, receiver = b, a
			args = []string{"answer", code, "--reply-to", runReview(t, b, "read", code).Question.ID, "--foreground", "1"}
		}
		pending := reviewMsg(t, sender, "same text", args...).entry
		id := pending.Message.ID
		var x, y *transfer
		x = scopedTestStream(t, sender, receiver, code, func(f frame) error { return y.receive(f) })
		y = scopedTestStream(t, receiver, sender, code, func(f frame) error {
			if f.Type == "ack" {
				return nil
			}
			return x.receive(f)
		})
		deliver(t, x)
		if v := runReview(t, sender, "read", code); answer && v.Answer.State != "awaiting_receipt" || !answer && v.Question.State != "awaiting_receipt" {
			t.Fatal("lost receipt looked delivered")
		}
		before := reviewBytes(t, receiver.file("inbox", id))
		// Both hosts use only read. The existing copy answers the exact offer.
		resumed := startFG(t.Context(), sender, "", "read", code, "--foreground", "2")
		v := finishFG(t, startFG(t.Context(), receiver, "", "read", code, "--foreground", "2"))
		again := finishFG(t, resumed)
		if again.Receipt.State != "delivered" || again.Receipt.ID != id || v.ForegroundStatus != "complete" ||
			!bytes.Equal(before, reviewBytes(t, receiver.file("inbox", id))) {
			t.Fatalf("bad recovery %+v / %+v", again, v)
		}
	}
}

func TestScopedReviewRejectsOtherFrames(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	other := reviewPair(t, a, b)
	q := reviewMsg(t, a, "approved", "ask", code, "--to", b.self.Name, "--foreground", "1").entry
	otherQ := reviewMsg(t, a, "other", "ask", other, "--to", b.self.Name, "--foreground", "1").entry
	must(t, b.policy(a.self.Name, Both))
	stream := scopedTestStream(t, b, a, code, func(frame) error { return nil })
	for _, f := range []frame{
		{Type: "offer", ID: otherQ.Message.ID, Digest: otherQ.Digest},
		{Type: "profile", ID: q.Message.ID, Digest: q.Digest},
		{Type: "binary", ID: q.Message.ID, Digest: q.Digest},
		{Type: "manifest", ID: q.Message.ID, Digest: q.Digest},
		{Type: "pack", ID: q.Message.ID, Digest: q.Digest},
		{Type: "ack", ID: q.Message.ID, Digest: q.Digest},
	} {
		if err := stream.receive(f); !errors.Is(err, errProtocol) {
			t.Fatal("unexpected frame accepted", f.Type, err)
		}
	}
	if len(names(filepath.Join(b.path, "pending"))) != 0 {
		t.Fatal("created unrelated approval")
	}
	must(t, b.policy(a.self.Name, Free))
	for _, alter := range []func(*Message){
		func(m *Message) { m.Files = []Attachment{{Name: "never.txt", Bytes: []byte("no")}} },
		func(m *Message) { m.Text = groupPrefix + "not-a-question" },
		func(m *Message) { m.ReplyTo = randomID() },
		func(m *Message) { m.NamedReview = true },
		func(m *Message) { m.Created = 1 },
	} {
		m := q.Message
		alter(&m)
		data, err := json.Marshal(m)
		must(t, err)
		f := frame{Type: "offer", ID: m.ID, Digest: hash(data)}
		stream = scopedTestStream(t, b, a, code, func(frame) error { return nil })
		must(t, stream.receive(f))
		chunk := f.as("chunk")
		chunk.Data = data
		must(t, stream.receive(chunk))
		if err = stream.receive(f.as("finish")); !errors.Is(err, errProtocol) {
			t.Fatal("unauthorized envelope accepted", err)
		}
		if b.regularMessage("inbox", q.Message.ID) {
			t.Fatal("bad body committed")
		}
	}
}

func TestForegroundRestartMixedGuidance(t *testing.T) {
	a, b := localReviewers(t)
	code := reviewPair(t, a, b)
	private := reviewMsg(t, a, "NO_EXPORT foreground", "ask", code, "--to", b.self.Name, "--foreground", "1").entry
	normal, err := a.queue(b.self.Name, "NO_EXPORT normal", nil)
	must(t, err)
	back, err := namedProfile(a.self.Name)
	must(t, err)
	follow := runFollow(t, back)
	if len(follow.Deliveries) != 2 {
		t.Fatal("lost pending sends")
	}
	for _, d := range follow.Deliveries {
		expected := ""
		switch d.ID {
		case private.Message.ID:
			expected = "review_foreground"
		case normal.Message.ID:
			expected = "start_sender"
		default:
			t.Fatal("unrelated delivery")
		}

		if d.Next != expected {
			t.Error("foreground and normal sends share one hint")
		}
	}
}

func TestForegroundRestartClosedGuidance(t *testing.T) {
	for _, end := range []string{"expired", "peer_cancelled", "sender_cancelled"} {
		t.Run(end, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := localReviewers(t)
				code := reviewPair(t, a, b)
				entry := reviewMsg(t, a, "NO_EXPORT foreground", "ask", code, "--to", b.self.Name, "--foreground", "1").entry
				if end == "expired" {
					time.Sleep(24*time.Hour + time.Second)
				} else if end == "peer_cancelled" {
					runReview(t, b, "cancel", code)
				} else {
					runReview(t, a, "cancel", code)
				}
				p, err := namedProfile(a.self.Name)
				must(t, err)
				rejectReview(t, p, errReviewUnavailable, "read", code, "--foreground", "1")
				follow := runFollow(t, p)
				v, err := p.recentReviews(t.Context(), "")
				must(t, err)
				if len(v.Reviews) != 1 || len(follow.Deliveries) != 1 || len(follow.Reviews) != 0 {
					t.Fatal("unexpected prior question or active review count")
				}
				item := v.Reviews[0]
				d := follow.Deliveries[0]
				var history bytes.Buffer
				must(t, p.liveProfileCommand(t.Context(), []string{"history", b.self.Name, entry.Message.ID}, nil, &history))
				var parsed map[string]any
				must(t, json.Unmarshal(history.Bytes(), &parsed))
				want := map[string]string{"expired": "expired", "peer_cancelled": "interrupted", "sender_cancelled": "cancelled"}[end]
				if item.State != want || d.State != want || d.Next != "check_delivery" {
					t.Fatalf("recent=%s delivery=%s next=%s, want %s", item.State, d.State, d.Next, want)
				}
				if d.Next == "review_foreground" || bytes.Contains(history.Bytes(), []byte("review_foreground")) {
					t.Error("recovery instruction points to a closed invitation")
				}
				if d.State == "queued" {
					t.Error("undeliverable foreground message still appears queued")
				}
			})
		})
	}
}

func TestScopedReviewListenerClosesDuringTimeout(t *testing.T) {
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	must(t, err)
	defer l.Close()
	must(t, setReviewAcceptDeadline(t.Context(), l))
	must(t, l.Close())
	timed, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	if err = setReviewAcceptDeadline(timed, l); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("missing final receipt check on timeout: %v", err)
	}
	if err = setReviewAcceptDeadline(t.Context(), l); !errors.Is(err, net.ErrClosed) {
		t.Fatal("unrelated close was treated as a timeout")
	}
}
