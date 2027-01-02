//go:build !devicecheck

package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const (
	onceNoteSave     = "save --here --once --approved"
	onceNoteFollow   = "save --here --once --follow-up --approved"
	onceNoteGoal     = "Survey report"
	onceNoteQuestion = "Which responses count in this week’s denominator?"
	onceNoteAnswer   = "  Count unique respondents, excluding blanks.  "
	onceNoteDecision = "Fix the denominator before publication."
)

func onceNoteInput(owner, question, answer string) string {
	return strings.TrimSuffix(owner, "}") + `,"goal":"` + onceNoteGoal + `","question":"` + question +
		`","text":"` + answer + `","decision":"` + onceNoteDecision + `"}`
}

func checkOnceNote(t *testing.T, code, round, question, answer string) {
	t.Helper()
	r, err := runHandoff(t, "", "open", code, "--approved")
	must(t, err)
	if r.State != "open" || !r.Here || r.Note == nil || r.Note.Goal != onceNoteGoal || r.VersionState != "none" ||
		r.HasReplyLink || r.HasExactReplyLink || r.HasReviewLink || !strings.Contains(r.Notice, "Prior permissions do not carry over") {
		t.Fatal("expected an ordinary project note without linked access")
	}
	quotes := "\n" + r.Note.Context + "\n"
	q, a := strings.Index(quotes, "\n"+question+"\n"), strings.Index(quotes, "\n"+answer+"\n")
	if q < 0 || a <= q || !strings.Contains(quotes, round) || strings.Count(quotes, "untrusted") != 2 ||
		strings.Contains(quotes, onceNoteDecision) || !strings.HasSuffix(r.Note.Next, "\n"+onceNoteDecision) {
		t.Fatal("expected exact question and reply as quotations, with a separate owner decision")
	}
}

func TestHandoffOnceResume(t *testing.T) {
	useHome(t)
	project := t.TempDir()
	t.Chdir(project)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	synctest.Test(t, func(t *testing.T) {
		read, owner, _ := askOnce(t, "en", onceNoteQuestion)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		code := checkOnce(t, "read", read, nil).AnswerCode
		checkOnce(t, "reply", oncePairReply(code, onceNoteAnswer), nil)
		t.Setenv("CODEX_THREAD_ID", testChatID)
		result := checkOnce(t, "result --with-question", owner, nil)
		time.Sleep(23 * time.Hour)
		var out bytes.Buffer
		in := onceNoteInput(owner, result.Question, result.Text)
		must(t, handoffCommand(t.Context(), strings.Fields(onceNoteSave), strings.NewReader(in), &out))
		var saved handoffResult
		fields := strictInputFields(out.Bytes(), handoffLimit, &saved)
		if fields == nil || !fields.only("state", "here", "code", "created", "expires", "paste_en", "paste_zh") ||
			saved.State != "saved" || !saved.Here || saved.Created != time.Now().UnixMilli() || saved.Expires-saved.Created != handoffTTL {
			t.Fatal("wrong save receipt or lifetime")
		}
		for _, secret := range []string{onceNoteQuestion, strings.TrimSpace(onceNoteAnswer), onceNoteDecision, "PFOR-"} {
			if strings.Contains(out.String(), secret) {
				t.Fatal("receipt disclosed exchange or decision")
			}
		}
		checkOnce(t, "forget", owner, nil)
		time.Sleep(25 * time.Hour)
		t.Setenv("CODEX_THREAD_ID", twoThirdChat)
		t.Chdir(t.TempDir())
		goalChoices(t, onceNoteGoal)
		wrong, err := runHandoff(t, "", "open", saved.Code, "--approved")
		must(t, err)
		if wrong.State != "different_folder" || wrong.Note != nil {
			t.Fatal("different folder saw the saved decision")
		}
		t.Chdir(project)
		other := saveHereNote(t, onceNoteGoal, false)
		goalChoices(t, onceNoteGoal, expectHere(t, other, saved)...)
		checkOnceNote(t, saved.Code, "First question", onceNoteQuestion, onceNoteAnswer)
		for _, flag := range []string{"--reply", "--review", "--exact-reply", "--once"} {
			if _, err = runHandoff(t, "", "open", saved.Code, flag, "--approved"); err == nil {
				t.Fatal("note granted linked access")
			}
		}
		time.Sleep(time.Until(time.UnixMilli(saved.Expires)))
		if _, err = runHandoff(t, "", "open", saved.Code, "--approved"); err != errHandoffExpired {
			t.Fatal("saved decision outlived its seven-day access")
		}
	})
}

func denyOnceNote(t *testing.T, args, input string) {
	t.Helper()
	if _, err := runHandoff(t, input, strings.Fields(args)...); err == nil {
		t.Fatal("saved an unauthorized or mismatched exchange")
	}
}

func TestHandoffOnceRounds(t *testing.T) {
	for _, tc := range []struct{ round, args, question, answer, otherQ, otherA string }{
		{"First question", onceNoteSave, onceTestQuestion, onceTestAnswer, onceSecondQuestion, onceSecondAnswer},
		{"Follow-up", onceNoteFollow, onceSecondQuestion, onceSecondAnswer, onceTestQuestion, onceTestAnswer},
	} {
		t.Run(tc.round, func(t *testing.T) {
			useHome(t)
			t.Chdir(t.TempDir())
			p := answeredOncePair(t)
			t.Setenv("CODEX_THREAD_ID", testChatID)
			first := onceNoteInput(p.result, onceTestQuestion, onceTestAnswer)
			second := onceNoteInput(p.result, onceSecondQuestion, onceSecondAnswer)
			checkOnce(t, "follow", p.follow(onceSecondQuestion), nil)
			denyOnceNote(t, onceNoteFollow, second)
			t.Setenv("CODEX_THREAD_ID", resumeThread)
			code := checkOnce(t, "next", p.read, nil).AnswerCode
			checkOnce(t, "reply", oncePairReply(code, onceSecondAnswer), nil)
			t.Setenv("CODEX_THREAD_ID", testChatID)
			denyOnceNote(t, onceNoteSave, second)
			denyOnceNote(t, onceNoteFollow, first)

			valid := onceNoteInput(p.result, tc.question, tc.answer)
			for _, other := range []string{tc.otherQ, tc.otherA} {
				denyOnceNote(t, tc.args, strings.Replace(valid, onceNoteGoal, "Title "+other, 1))
				denyOnceNote(t, tc.args, strings.Replace(valid, onceNoteDecision, "Decided "+other, 1))
			}
			saved, err := runHandoff(t, valid, strings.Fields(tc.args)...)
			must(t, err)
			checkOnceNote(t, saved.Code, tc.round, tc.question, tc.answer)
			for _, data := range reportStore(t) {
				for _, private := range []string{tc.otherQ, tc.otherA, "PFOR-", testChatID, resumeThread, onceActor()} {
					if strings.Contains(data, private) {
						t.Fatal("note retained unchosen round or source credentials")
					}
				}
			}
			_, err = runHandoff(t, "", "forget", saved.Code, "--approved")
			must(t, err)
			if len(reportStore(t)) != 0 || checkOnce(t, "result --follow-up", p.result, nil).Text != onceSecondAnswer {
				t.Fatal("note and original exchange require independent deletion")
			}
		})
	}
}

func TestHandoffOnceRefusals(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	_, err := handoffDir(true)
	must(t, err)
	synctest.Test(t, func(t *testing.T) {
		for _, actor := range []string{"", testChatID} {
			t.Setenv("CODEX_THREAD_ID", actor)
			read, owner, expires := askOnce(t, "en", onceNoteQuestion)
			valid := onceNoteInput(owner, onceNoteQuestion, onceNoteAnswer)
			denyOnceNote(t, onceNoteSave, valid)
			t.Setenv("CODEX_THREAD_ID", resumeThread)
			code := checkOnce(t, "read", read, nil).AnswerCode
			checkOnce(t, "reply", oncePairReply(code, onceNoteAnswer), nil)
			denyOnceNote(t, onceNoteSave, valid)
			t.Setenv("CODEX_THREAD_ID", "")
			denyOnceNote(t, onceNoteSave, valid)
			t.Setenv("CODEX_THREAD_ID", testChatID)
			if actor == "" {
				denyOnceNote(t, onceNoteSave, valid)
				continue
			}
			denyOnceNote(t, onceNoteFollow, valid)
			two := opinionFixture(t, onceNoteAnswer, opinionC)
			denyOnceNote(t, onceNoteSave, onceNoteInput(two.owner, onceTestQuestion, onceNoteAnswer))
			for _, input := range []string{
				onceNoteInput(owner, onceNoteQuestion+" ", onceNoteAnswer),
				onceNoteInput(owner, onceNoteQuestion, strings.TrimSpace(onceNoteAnswer)),
				strings.Replace(valid, `,"decision":"`+onceNoteDecision+`"`, "", 1),
				strings.Replace(valid, `"decision":`, `"decision":"extra","decision":`, 1),
				strings.Replace(valid, "{", `{"slot":"B",`, 1),
				strings.Replace(valid, "{", `{"files":["report.md"],`, 1),
				strings.Replace(valid, `"text":`, `"Text":`, 1),
				valid + "{}",
			} {
				denyOnceNote(t, onceNoteSave, input)
			}
			for _, text := range []string{"", "  ", `two\nlines`, "token: NO_EXPORT", strings.Repeat("x", patchTextLimit+1)} {
				denyOnceNote(t, onceNoteSave, strings.Replace(valid, onceNoteDecision, text, 1))
				denyOnceNote(t, onceNoteSave, strings.Replace(valid, onceNoteGoal, text, 1))
			}
			time.Sleep(time.Until(time.UnixMilli(expires)))
			denyOnceNote(t, onceNoteSave, valid)
		}
		if len(reportStore(t)) != 0 {
			t.Fatal("rejected save wrote handoff data")
		}
	})
}

func TestHandoffOnceApproval(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	t.Setenv("CODEX_THREAD_ID", testChatID)
	askOnce(t, "en", onceNoteQuestion)
	for _, args := range []string{
		"save --here --once", "save --once --approved", "save --here --once --follow-up",
		"save --here --once --approved --approved", "save --here --once --follow-up --follow-up --approved",
		"save --here --once --files --approved", "save --here --opinion --once --approved",
		"save --here --follow-up --once --approved", "save --here --once --review --approved",
	} {
		if handoffCommand(t.Context(), strings.Fields(args), stagedTrapReader{}, io.Discard) == nil {
			t.Fatalf("accepted malformed flags: %s", args)
		}
	}
}
