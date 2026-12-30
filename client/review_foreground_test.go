package main

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestForegroundInvitationOnly(t *testing.T) {
	code := newReviewCode()
	for _, op := range []string{"read", "status"} {
		args := []string{op, code, "--wait", "240"}
		r, err := parseReview(args)
		must(t, err)
		if r.wait != 240*time.Second || r.writesMail() {
			t.Fatal("wrong scope")
		}
		input, err := json.Marshal(reviewInput{Op: op, Code: code, WaitSeconds: 240})
		must(t, err)
		m, err := parseReviewTool(input)
		must(t, err)
		if m != r {
			t.Fatal("MCP and CLI selectors differ")
		}
	}
	for _, args := range [][]string{
		{"read", code, "--wait", "241"}, {"status", code, "--wait", "241"},
		{"answer", code, "--wait", "240"}, {"ask", code, "--wait", "240"},
		{"accept", code, "--wait", "240"}, {"preview", code, "--wait", "240"},
		{"read", "--peer", "editor", "--question", randomID(), "--wait", "121"},
	} {
		if _, err := parseReview(args); err == nil {
			t.Fatal("out-of-scope wait")
		}
	}
}

func TestForegroundThreeHumanPauses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := localChecks(t)
		a, b := f.a, f.b
		code := runReview(t, a, "invite").Code
		start := time.Now()
		go func() {
			time.Sleep(125 * time.Second)
			runReview(t, b, "accept", code, "--from", a.self.Name)
		}()
		v := runReview(t, a, "status", code, "--wait", "240")
		if v.State != "accepted" || v.Peer != b.self.Name || v.PeerConnectorVersion != version || v.Question != nil {
			t.Fatal("status not ready")
		}
		if n := len(names(filepath.Join(a.path, "sent"))); n != 0 {
			t.Fatal("approval was bypassed")
		}
		go func() {
			time.Sleep(125 * time.Second)
			reviewMsg(t, a, "approved question", "ask", code, "--to", b.self.Name)
			deliver(t, f.x)
		}()
		q := runReview(t, b, "read", code, "--wait", "240")
		if q.Phase != "question_received" || q.Question.Text != "approved question" {
			t.Fatal("wrong question")
		}
		go func() {
			time.Sleep(125 * time.Second)
			reviewMsg(t, b, "approved answer", "answer", code, "--reply-to", q.Question.ID)
			deliver(t, f.y)
		}()
		answer := runReview(t, a, "read", code, "--wait", "240")
		if answer.Phase != "answer_received" || answer.Answer.ReplyTo != q.Question.ID ||
			answer.Answer.Text != "approved answer" || time.Since(start) < 375*time.Second {
			t.Fatal("lost answer")
		}
		for _, p := range []*Profile{a, b} {
			if len(names(filepath.Join(p.path, "sent"))) != 1 {
				t.Fatal("more than one send")
			}
		}
	})
}

func TestForegroundBoundedAndGuarded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := localChecks(t)
		code := reviewPair(t, f.a, f.b)
		start := time.Now()
		v := runReview(t, f.b, "read", code, "--wait", "240")
		if v.Phase != "waiting_for_question" || time.Since(start) != 240*time.Second {
			t.Fatal("unsafe timeout")
		}
		must(t, f.a.policy(f.b.self.Name, Both))
		start = time.Now()
		v = runReview(t, f.b, "read", code, "--wait", "240")
		if v.Phase != "waiting_for_question" || time.Since(start) > 90*time.Second {
			t.Fatal("hid contact approval")
		}
	})
}
