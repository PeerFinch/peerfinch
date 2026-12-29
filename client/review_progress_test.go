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

func TestReviewProgressReceivers(t *testing.T) {
	a, b := localReviewers(t)
	marker := func(p *Profile) string { return filepath.Join(p.path, connectorFile) }
	must(t, writeJSON(marker(a), connectorMarker))
	code := runReview(t, a, "invite").Code
	preview := func() reviewResult { return runReview(t, b, "preview", code) }
	// A leftover marker does not prove that a receiver is still running.
	if v := preview(); v.PeerRunning == nil || *v.PeerRunning || v.PeerConnectorVersion != "" || v.ConnectorVersion != "" {
		t.Fatal("reported a stopped receiver's version", v)
	}
	lockA, err := a.endpointLock()
	must(t, err)
	defer lockA.Close()
	lockB, err := b.endpointLock()
	must(t, err)
	defer lockB.Close()
	if v := runReview(t, a, "status", code); v.State != "waiting" || v.ConnectorVersion != version || v.PeerRunning != nil || v.PeerConnectorVersion != "" {
		t.Fatal("inferred a peer before acceptance", v)
	}
	if v := runReview(t, a, "read", code); v.State != "waiting" || v.Phase != "not_asked" || v.ConnectorVersion != "" || v.PeerConnectorVersion != "" {
		t.Fatal("mixed up the invitation and exchange", v)
	}
	if v := preview(); v.State != "available" || v.ConnectorVersion != "unknown" || v.PeerConnectorVersion != version {
		t.Fatal("could not distinguish an unknown receiver", v)
	}
	must(t, writeJSON(marker(b), "0.16.0/groups-7"))
	accepted := runReview(t, b, "accept", code, "--from", a.self.Name)
	if accepted.State != "accepted" || accepted.ConnectorVersion != "0.16.0" || accepted.PeerConnectorVersion != version {
		t.Fatal("mixed up receiver versions", accepted)
	}
	if v := runReview(t, a, "status", code); v.ConnectorVersion != version || v.PeerConnectorVersion != "0.16.0" {
		t.Fatal("wrong perspective after acceptance", v)
	}
	var out bytes.Buffer
	if err := a.reviewCommand(t.Context(), []string{"ask", code, "--to", b.self.Name}, strings.NewReader(`{"text":"Ready?"}`), &out); err == nil ||
		out.Len() != 0 || len(names(filepath.Join(a.path, "sent"))) != 0 {
		t.Fatal("version reporting changed the existing send guard")
	}
	must(t, writeJSON(marker(b), connectorMarker))
	replay := runReview(t, b, "accept", code, "--from", a.self.Name)
	if !replay.Reused || replay.Accepted != accepted.Accepted || replay.ConnectorVersion != version || replay.PeerConnectorVersion != version {
		t.Fatal("repeated accept returned stale versions")
	}
	must(t, lockA.Close())
	if v := preview(); v.PeerRunning == nil || *v.PeerRunning || v.PeerConnectorVersion != "" || v.ConnectorVersion != version {
		t.Fatal("stale marker after shutdown", v)
	}
}

func TestReviewProgressRejectsUntrustedVersions(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	code := reviewPair(t, a, b)
	other := newOwned(t, "outsider")
	rejectReview(t, other, errReviewUnavailable, "preview", code)
	path := filepath.Join(a.path, connectorFile)
	unknown := func() {
		t.Helper()
		var out bytes.Buffer
		must(t, b.reviewCommand(t.Context(), []string{"preview", code}, nil, &out))
		var v reviewResult
		must(t, json.Unmarshal(out.Bytes(), &v))
		if v.PeerConnectorVersion != "unknown" || v.PeerRunning == nil || !*v.PeerRunning || v.Peer != a.self.Name ||
			strings.Contains(out.String(), other.self.Name) || strings.Contains(out.String(), a.path) {
			t.Fatal("echoed an untrusted marker or disclosed another identity")
		}
	}
	for _, value := range []string{other.self.Name, a.path, "0.16.0/groups-7/private", version + "/groups-6", strings.Repeat("1", 100) + ".0.0/groups-7"} {
		must(t, writeJSON(path, value))
		unknown()
	}
	must(t, os.WriteFile(path, []byte(`"`+connectorMarker+`" {}`), 0600))
	unknown()
	must(t, os.Remove(path))
	if err := os.Symlink(filepath.Join(b.path, connectorFile), path); err == nil {
		unknown()
	}
	must(t, a.policy(b.self.Name, Blocked))
	rejectReview(t, b, errReviewUnavailable, "preview", code)
	rejectReview(t, b, errReviewUnavailable, "accept", code, "--from", a.self.Name)
	rejectReview(t, b, errReviewUnavailable, "status", code)
}

// Exercise the CLI after queueing in an in-memory transport. A repeated
// write returns its original receipt without initiating another transfer.
func reviewReceipt(t *testing.T, p *Profile, text string, args ...string) reviewResult {
	t.Helper()
	var out bytes.Buffer
	in, err := json.Marshal(map[string]string{"text": text})
	must(t, err)
	must(t, selectAgent(t.Context(), append([]string{"as", p.self.Name, "review"}, args...), bytes.NewReader(in), &out))
	var v reviewResult
	must(t, json.Unmarshal(out.Bytes(), &v))
	if v.State != "accepted" || v.Receipt == nil || v.Question != nil || v.Answer != nil || strings.Contains(out.String(), text) {
		t.Fatal("send receipt changed scope", v)
	}
	return v
}

func TestReviewProgressLocalPerspective(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	code := reviewPair(t, a, b)
	read := func(p *Profile, want string) reviewResult {
		t.Helper()
		v := runReview(t, p, "read", code)
		if v.Phase != want || v.State != "accepted" || v.Receipt != nil {
			t.Fatalf("expected %s, got %+v", want, v)
		}
		return v
	}
	read(a, "not_asked")
	read(b, "waiting_for_question")
	ask := []string{"ask", code, "--to", b.self.Name}
	const question = "PRIVATE_QUESTION"
	q := reviewMsg(t, a, question, ask...).entry.Message.ID
	if v := reviewReceipt(t, a, question, ask...); !v.Reused || v.Receipt.ID != q || v.Receipt.State != "queued" || v.Phase != "question_unconfirmed" {
		t.Fatal("lost queued question", v)
	}
	read(a, "question_unconfirmed")
	if v := read(b, "waiting_for_question"); v.Question != nil {
		t.Fatal("disclosed the other agent's queue")
	}
	deliver(t, f.x)
	read(b, "question_received")
	read(a, "waiting_for_answer")
	// An ordinary reply with the correct parent is still not this review.
	_, err := b.queueDirect(t.Context(), a.self.Name, "", "other reply", nil, q)
	must(t, err)
	deliver(t, f.y)
	if read(a, "waiting_for_answer").Answer != nil {
		t.Fatal("used an unrelated reply")
	}
	answer := []string{"answer", code, "--reply-to", q}
	const finding = "PRIVATE_ANSWER"
	r := reviewMsg(t, b, finding, answer...).entry.Message.ID
	if v := reviewReceipt(t, b, finding, answer...); !v.Reused || v.Receipt.ID != r || v.Receipt.State != "queued" || v.Phase != "answer_unconfirmed" {
		t.Fatal("lost queued answer", v)
	}
	read(b, "answer_unconfirmed")
	read(a, "waiting_for_answer")
	deliver(t, f.y)
	read(b, "answer_delivered")
	if v := read(a, "answer_received"); v.Answer.ID != r || v.Answer.ReplyTo != q || v.Answer.Text != finding {
		t.Fatal("returned an answer for a different question")
	}
	if v := reviewReceipt(t, a, question, ask...); v.Phase != "question_delivered" || !v.Reused || v.Receipt.ID != q {
		t.Fatal("replayed a question or inferred a read from the receipt", v)
	}
	if v := reviewReceipt(t, b, finding, answer...); v.Phase != "answer_delivered" || !v.Reused || v.Receipt.ID != r {
		t.Fatal("replayed an answer", v)
	}
	// Metadata-only calls must work even when neither copy can be read.
	for _, id := range []string{q, r} {
		for _, p := range []*Profile{a, b} {
			for _, folder := range []string{"inbox", "sent"} {
				if p.regularMessage(folder, id) {
					must(t, os.WriteFile(p.file(folder, id), []byte("{"), 0600))
				}
			}
		}
	}
	for _, op := range []string{"status", "preview"} {
		var out bytes.Buffer
		must(t, b.reviewCommand(t.Context(), []string{op, code}, nil, &out))
		for _, secret := range []string{q, r, question, finding, `"phase"`, `"question"`, `"answer"`, `"receipt"`} {
			if strings.Contains(out.String(), secret) {
				t.Fatal("metadata exposed the exchange", op)
			}
		}
	}
	rejectReview(t, a, errReviewStopped, "read", code)
}

func TestReviewProgressLostReceipts(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	code := reviewPair(t, a, b)
	dropAck := func(send func(frame) error) func(frame) error {
		return func(packet frame) error {
			if packet.Type == "ack" {
				return nil
			}
			return send(packet)
		}
	}
	f.x.send = dropAck(f.x.send)
	f.y.send = dropAck(f.y.send)
	q := reviewMsg(t, a, "Need review?", "ask", code, "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	if v := runReview(t, a, "read", code); v.Question.State != "awaiting_receipt" || v.Phase != "question_unconfirmed" {
		t.Fatal("claimed a receipt that never arrived", v)
	}
	if v := runReview(t, b, "read", code); v.Question.ID != q || v.Phase != "question_received" {
		t.Fatal("missed an incoming question", v)
	}
	r := reviewMsg(t, b, "Test the retry.", "answer", code, "--reply-to", q).entry.Message.ID
	deliver(t, f.y)
	if v := runReview(t, b, "read", code); v.Answer.State != "awaiting_receipt" || v.Phase != "answer_unconfirmed" {
		t.Fatal("guessed the answer was delivered", v)
	}
	if v := runReview(t, a, "read", code); v.Answer.ID != r || v.Phase != "answer_received" {
		t.Fatal("lost the exact answer while waiting for a receipt", v)
	}
}

func TestReviewProgressStopAndRefusal(t *testing.T) {
	for _, part := range []string{"question", "answer"} {
		for _, reason := range []string{"interrupted", "refused", "failed"} {
			t.Run(part+"_"+reason, func(t *testing.T) {
				f := localChecks(t)
				code := reviewPair(t, f.a, f.b)
				from, to, link := f.a, f.b, f.x
				args := []string{"ask", code, "--to", to.self.Name}
				hidden := "waiting_for_question"
				if part == "answer" {
					q := reviewMsg(t, from, "Check the retry?", args...).entry.Message.ID
					deliver(t, link)
					from, to, link = f.b, f.a, f.y
					args = []string{"answer", code, "--reply-to", q}
					hidden = "waiting_for_answer"
				}
				const text = "PRIVATE_APPROVAL"
				must(t, from.policy(to.self.Name, Send))
				v := reviewReceipt(t, from, text, args...)
				if v.Phase != part+"_unconfirmed" || v.Receipt.State != "awaiting_owner" {
					t.Fatal("owner approval misrepresented", v)
				}
				id := v.Receipt.ID
				switch reason {
				case "refused":
					must(t, from.decide(id, "approve"))
					must(t, to.policy(from.self.Name, Both))
					deliver(t, link)
					must(t, to.decide(id, "deny"))
					deliver(t, link)
				case "interrupted":
					must(t, os.Remove(from.file("outbox", id)))
					r, err := parseReview(args)
					must(t, err)
					r.text = text
					if _, err := from.reviewAction(t.Context(), r); !errors.Is(err, errReviewStopped) {
						t.Fatal("retried interrupted send", err)
					}
				case "failed":
					must(t, from.decide(id, "deny"))
				}
				if got := runReview(t, from, "read", code); got.Phase != part+"_"+reason || got.State != "accepted" {
					t.Fatal("lost terminal state", got)
				}
				if got := runReview(t, to, "read", code); got.Phase != hidden || got.Answer != nil || part == "question" && got.Question != nil {
					t.Fatal("leaked the other agent's delivery state", got)
				}
			})
		}
	}
}
