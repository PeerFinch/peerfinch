//go:build !devicecheck

package main

import (
	"fmt"
	"io"
	"maps"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Two projects asked the same follow-up. Only the original question
// distinguishes them. Never substitute the first answer or the newest one.
const (
	revisitFirst    = "预约重试时，连续点击能否重复占位？"
	revisitOld      = "原稿风险是相同预约可能占两次。"
	revisitRevision = "已加唯一键，还需要验证什么？"
	revisitNew      = "用两个账号同时提交同一时段，确认只有一个成功。"
	revisitOther    = "请验证重复扣款。"
)

func TestOnceRevisitUsesFirstTimestampWithRepeatedFollowUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		for i, first := range []string{revisitFirst, "超时重放能否重复收费？"} {
			t.Setenv("CODEX_THREAD_ID", testChatID)
			pair := askOnceHere(t, first, true)
			t.Setenv("CODEX_THREAD_ID", resumeThread)
			b := checkOnce(t, "read", pair.read, nil)
			checkOnce(t, "reply", oncePairReply(b.AnswerCode, []string{revisitOld, "账户可能多扣一次。"}[i]), nil)
			t.Setenv("CODEX_THREAD_ID", testChatID)
			checkOnce(t, "follow", pair.follow(revisitRevision), nil)
			t.Setenv("CODEX_THREAD_ID", resumeThread)
			b = checkOnce(t, "next", pair.read, nil)
			checkOnce(t, "reply", oncePairReply(b.AnswerCode, []string{revisitNew, revisitOther}[i]), nil)
			time.Sleep(time.Minute)
		}
		t.Setenv("CODEX_THREAD_ID", testChatID)
		time.Sleep(17 * time.Hour)
		seed := checkOnceHere(t, "", `{"keyword":"预约重试"}`, nil)
		if seed.Round != 1 || seed.Text != revisitOld || seed.FollowUpState != "answered" {
			t.Fatal("first answer")
		}
		checkOnceHere(t, "--follow-up", `{"keyword":"预约重试"}`, errOnceHere)
		ambiguous := checkOnceHere(t, "--follow-up", `{"keyword":"唯一键"}`, nil)
		if ambiguous.State != "ambiguous" || ambiguous.Text != "" {
			t.Fatal("guessed between follow-ups")
		}
		body := fmt.Sprintf(`{"created_at":%d}`, seed.CreatedAt)
		revision := checkOnceHere(t, "--follow-up", body, nil)
		if revision.CreatedAt != seed.CreatedAt || revision.Round != 2 || revision.State != "answered" || revision.Text != revisitNew || revision.Question != "" {
			t.Fatal("wrong revision")
		}
		time.Sleep(7 * time.Hour)
		checkOnceHere(t, "--follow-up", body, errOnceHere)
	})
}

func TestReviewRevisitUsesVerifiedFirstQuestionWithRepeatedFollowUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := namedReviewPair(t)
		var firstID string
		for i, first := range []string{revisitFirst, "超时重放能否重复收费？"} {
			entryHost(t, "")
			q := reviewMsg(t, f.a, first, "request", "--to", f.b.self.Name).entry.Message.ID
			deliver(t, f.x)
			reviewMsg(t, f.b, []string{revisitOld, "账户可能多扣一次。"}[i], reviewByID("answer", f.a.self.Name, q)...)
			deliver(t, f.y)
			entryHost(t, entryB)
			must(t, f.b.rememberHere(t.Context(), io.Discard))
			entryHost(t, entryA)
			must(t, f.a.rememberHere(t.Context(), io.Discard))
			next := laterOK(t, "question_left", revisitRevision, leaveArgs(f.b.self.Name, q)...)
			entryHost(t, entryB)
			laterOK(t, "question_received", "", takeArgs(next.Question)...)
			laterOK(t, "answer_left", []string{revisitNew, revisitOther}[i], replyArgs(f.a.self.Name, next.Question)...)
			entryHost(t, entryA)
			recallCLI(t, reviewReadInput{Previous: q}, "no_saved_answer")
			laterOK(t, "answer_received", "", takeArgs(next.Question)...)
			if i == 0 {
				firstID = q
			}
			time.Sleep(time.Minute)
		}
		time.Sleep(31 * time.Hour)
		root := &Profile{path: f.a.owner}
		before := taskHistoryDisk(t, root)
		seed := recallCLI(t, reviewReadInput{Topic: "预约重试"}, "answer_received")
		parent := (*seed.Reviews)[0]
		if parent.QuestionID != firstID || seed.Answer.Text != revisitOld || seed.Answer.ID != parent.ReviewAnswerID || seed.Answer.ReplyTo != parent.QuestionID {
			t.Fatal("wrong seed")
		}
		recallCLI(t, reviewReadInput{Topic: "唯一键"}, "multiple_matches")
		v := recallCLI(t, reviewReadInput{Previous: parent.QuestionID}, "answer_received")
		row := (*v.Reviews)[0]
		if row.Previous != parent.QuestionID || row.PreviousAnswer != parent.ReviewAnswerID || row.Peer != parent.Peer || v.Answer.ID != row.ReviewAnswerID || v.Answer.ReplyTo != row.QuestionID || v.Answer.Text != revisitNew {
			t.Fatal("wrong revision")
		}
		if !maps.Equal(before, taskHistoryDisk(t, root)) {
			t.Fatal("changed mailbox")
		}
		if !strings.Contains(seed.SourceNotice, "previous_question_id") {
			t.Errorf("missing follow-up guidance on unique first match: %s", seed.SourceNotice)
		}
	})
}
