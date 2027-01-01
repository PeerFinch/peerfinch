//go:build !devicecheck

package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func helpersAsk(t *testing.T, lang string) twoFixture {
	t.Helper()
	t.Setenv("CODEX_THREAD_ID", testChatID)
	got := checkOnce(t, "ask --lang "+lang+" --helpers", `{"text":"`+onceTestQuestion+`"}`, nil)
	f := inspectTwoReceipt(t, got)
	for role, inv := range map[string]string{"B": got.Invitations.B, "C": got.Invitations.C} {
		if !strings.Contains(inv, " "+role) || !strings.Contains(inv, "guide helper") || strings.Contains(inv, "https://") || strings.Contains(inv, "once-opinion") {
			t.Fatal("expected a native task with an assigned role and no external link")
		}
	}
	return f
}

func TestOnceHelpersReturnToOriginalChat(t *testing.T) {
	useHome(t)
	for _, lang := range []string{"zh", "en"} {
		f := helpersAsk(t, lang)
		checkOnce(t, "read --helper B", f.b, errOnceLocal)
		t.Setenv("CODEX_THREAD_ID", twoThirdChat)
		checkOnce(t, "read --helper B", f.c, errOnceLocal)
		checkOnce(t, "read", f.c, errOnceLocal)
		checkOnce(t, "result", f.owner, errOnceLocal)
		c := checkOnce(t, "read --helper C", f.c, nil)
		if c.State != "question" || c.Slot != "C" || c.Text != onceTestQuestion || c.Opinions != nil || c.ResultCode != "" {
			t.Fatal("C must see only the approved question")
		}
		cReply := oncePairReply(c.AnswerCode, "C expects one record per document")
		checkOnce(t, "reply --helper B", cReply, errOnceLocal)
		checkOnce(t, "reply", cReply, errOnceLocal)
		checkOnce(t, "read --helper B", f.b, errOnceLocal)
		if r := checkOnce(t, "reply --helper C", cReply, nil); r != (onceResult{State: "answered", Slot: "C"}) {
			t.Fatal("another slot leaked into receipt")
		}
		checkOnce(t, "reply --helper C", cReply, errOnceDone)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		p := checkOnce(t, "result --with-question", f.owner, nil)
		if p.State != "partial" || p.Opinions == nil || p.Opinions.B.State != "waiting" || p.Opinions.C.Text != "C expects one record per document" || p.Question != onceTestQuestion {
			t.Fatal("wrong partial answer")
		}
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		b := checkOnce(t, "read --helper B", f.b, nil)
		if b != (onceResult{State: "question", Slot: "B", Text: onceTestQuestion, ExpiresAt: f.expires, AnswerCode: b.AnswerCode}) || b.AnswerCode == "" {
			t.Fatal("B saw more than the question")
		}
		checkOnce(t, "reply --helper C", cReply, errOnceLocal)
		checkOnce(t, "reply --helper B", oncePairReply(b.AnswerCode, onceTestAnswer), nil)
		checkOnce(t, "result --with-question", f.owner, errOnceLocal)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		done := checkOnce(t, "result --with-question", f.owner, nil)
		if done.State != "answered" || done.Opinions == nil || done.Opinions.Answered != 2 || done.Opinions.B.Text != onceTestAnswer || done.Opinions.C.Text != p.Opinions.C.Text || done.ExpiresAt != 0 || done.Opinions.SameText {
			t.Fatal("wrong answer assignment")
		}
		checkOnce(t, "forget", f.owner, nil)
		checkOnce(t, "result", f.owner, errOnceLocal)
	}
}

func TestOnceHelpersSeparateConsent(t *testing.T) {
	useHome(t)
	normal := newTwoFixture(t)
	single, _, _ := askOnce(t, "en", "When does a draft change?")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	checkOnce(t, "read --helper B", single, errOnceReviewCode)
	checkOnce(t, "read --helper B", normal.b, errOnceLocal)
	b := checkOnce(t, "read", normal.b, nil)
	answer := oncePairReply(b.AnswerCode, onceTestAnswer)
	checkOnce(t, "reply --helper B", answer, errOnceLocal)
	checkOnce(t, "reply", answer, nil)
	for _, args := range []string{
		"ask --lang en --helpers", "ask --lang en --helpers --keep-here --approved",
		"ask --lang en --helpers --two --approved", "ask --lang en --helpers --follow-up --approved",
		"read --helper B", "read --helper --approved", "read --helper A --approved", "read --helper c --approved",
		"reply --helper C", "reply --helper C --helper C --approved", "next --helper B --approved",
		"result --helper B --approved", "forget --helper B --approved", "here --helpers --approved",
	} {
		if err := onceCommand(t.Context(), strings.Fields(args), strings.NewReader(normal.b), io.Discard); !errors.Is(err, errOnceInput) {
			t.Fatalf("accepted bad flags for %s", args)
		}
	}
	h := helpersAsk(t, "en")
	t.Setenv("CODEX_THREAD_ID", "")
	checkOnce(t, "read --helper B", h.b, errOnceTwoChat)
	checkOnce(t, "ask --lang en --helpers", `{"text":"review"}`, errOnceTwoChat)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if out := checkOnce(t, "result", h.owner, nil); out.State != "waiting" || out.Opinions.Answered != 0 {
		t.Fatal("refused requests claimed a role")
	}
}

func TestOnceHelpersExpiredAndRecalled(t *testing.T) {
	useHome(t)
	synctest.Test(t, func(t *testing.T) {
		h := helpersAsk(t, "en")
		t.Setenv("CODEX_THREAD_ID", twoThirdChat)
		b := checkOnce(t, "read --helper B", h.b, nil)
		time.Sleep(24 * time.Hour)
		checkOnce(t, "reply --helper B", oncePairReply(b.AnswerCode, onceTestAnswer), errOnceLocal)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		checkOnce(t, "read --helper C", h.c, errOnceLocal)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		checkOnce(t, "result", h.owner, errOnceLocal)
		checkOnce(t, "forget", h.owner, nil)
		i := helpersAsk(t, "en")
		ctx, stop := context.WithCancel(t.Context())
		stop()
		if _, err := invokeOnce(ctx, "read --helper B", i.b); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		checkOnce(t, "forget", i.owner, nil)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		checkOnce(t, "read --helper B", i.b, errOnceLocal)
	})
}
