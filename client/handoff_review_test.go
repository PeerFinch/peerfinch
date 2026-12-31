//go:build !devicecheck

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const (
	projectQuestion = "NO_EXPORT_QUESTION How should a retry work?"
	projectAnswer   = "Replay the same request.\nExpect one write."
)

// Run a full temporary invitation and both scoped deliveries in memory.
// Neither agent has a running receiver when the handoff is saved or opened.
func projectReview(t *testing.T, a, b *Profile, answer string) (string, string) {
	t.Helper()
	code := reviewPair(t, a, b)
	send := func(from, to *Profile, text string, args ...string) string {
		t.Helper()
		id := reviewMsg(t, from, text, append(args, "--foreground", "1")...).entry.Message.ID
		var y *transfer
		x := scopedTestStream(t, from, to, code, func(f frame) error { return y.receive(f) })
		y = scopedTestStream(t, to, from, code, x.receive)
		deliver(t, x)
		return id
	}
	q := send(a, b, projectQuestion, "ask", code, "--to", b.self.Name)
	r := send(b, a, answer, "answer", code, "--reply-to", q)
	if got := runReview(t, a, "read", code); got.Phase != "answer_received" || got.Answer == nil || got.Answer.ID != r || got.Answer.ReplyTo != q {
		t.Fatal("temporary review did not reach the asker")
	}
	return q, r
}

func projectReviewInput(a, b *Profile, q, r string) string {
	return strings.TrimSuffix(handoffFixture, "}") + fmt.Sprintf(`,"self":%q,"peer":%q,"question_id":%q,"review_answer_id":%q}`, a.self.Name, "@"+b.self.Name, q, r)
}

func projectReviewChat(t *testing.T, a *Profile) {
	t.Helper()
	t.Setenv("CODEX_THREAD_ID", testChatID)
	chat, err := detectChat("")
	must(t, err)
	must(t, chat.saveIdentity(a))
}

// Check the actual CLI JSON, including fields that older clients ignore.
type projectReviewOutput struct {
	State         string       `json:"state"`
	Code          string       `json:"code"`
	HasReviewLink bool         `json:"has_review_link"`
	Note          *handoffNote `json:"note"`
	Choices       []struct {
		Code          string `json:"code"`
		HasReviewLink bool   `json:"has_review_link"`
	} `json:"choices"`
	Review *struct {
		State      string `json:"state"`
		QuestionID string `json:"question_id"`
		AnswerID   string `json:"review_answer_id"`
		From       string `json:"from"`
		Text       string `json:"text"`
	} `json:"review"`
	raw string
}

func projectReviewCall(t *testing.T, input string, args ...string) projectReviewOutput {
	t.Helper()
	var out bytes.Buffer
	must(t, handoffCommand(t.Context(), args, strings.NewReader(input), &out))
	var v projectReviewOutput
	must(t, json.Unmarshal(out.Bytes(), &v))
	v.raw = out.String()
	for _, s := range []string{`"has_reply_link":true`, `"reply":`, projectQuestion, "OTHER_REVIEW", "LATER_COMMENT", testChatID} {
		if strings.Contains(v.raw, s) {
			t.Fatal("included unrelated mail, a question body, or the original chat ID")
		}
	}
	return v
}

func (v projectReviewOutput) noMail(t *testing.T, q, r string) {
	t.Helper()
	for _, s := range []string{q, r, `"builder"`, `"editor"`, "Replay the same request", `"question_id":`, `"review_answer_id":`, `"from":`, `"text":`, `"display_name":`, `"received_at":`} {
		if strings.Contains(v.raw, s) {
			t.Fatal("disclosed mail without a verified review read")
		}
	}
}

func saveProjectReview(t *testing.T, a, b *Profile, q, r string) string {
	t.Helper()
	v := projectReviewCall(t, projectReviewInput(a, b, q, r), "save", "--here", "--review", "--approved")
	if v.State != "saved" || !handoffCode.MatchString(v.Code) || !v.HasReviewLink || v.Review != nil || v.Note != nil || strings.Contains(v.raw, "NO_EXPORT") {
		t.Fatal("expected only a private review handoff receipt")
	}
	v.noMail(t, q, r)
	return v.Code
}

func TestHandoffReviewAcrossWeekend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := localReviewers(t)
		t.Chdir(t.TempDir())
		q, r := projectReview(t, a, b, projectAnswer)
		time.Sleep(time.Second)
		projectReview(t, a, b, "OTHER_REVIEW")
		projectReviewChat(t, a)
		code := saveProjectReview(t, a, b, q, r)
		dir, err := handoffDir(false)
		must(t, err)
		ref := handoffReplyPath(dir, code)
		for _, data := range reportStore(t) {
			for _, s := range []string{projectQuestion, "Replay the same request", testChatID} {
				if strings.Contains(data, s) {
					t.Fatal("copied chat data into the project handoff store")
				}
			}
		}
		time.Sleep(72 * time.Hour)
		now := time.Now().UnixMilli()
		followPost(t, a, b, now, now, q, func(e *Entry) { e.Message.Text = "LATER_COMMENT" })
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		chat, err := detectChat("")
		must(t, err)
		here := projectReviewCall(t, "", "here", "--approved")
		if here.State != "found" || len(here.Choices) != 1 || here.Choices[0].Code != code || !here.Choices[0].HasReviewLink || here.Review != nil || here.Note != nil {
			t.Fatal("missing folder choice or unexpected review read")
		}
		here.noMail(t, q, r)
		note := projectReviewCall(t, "", "open", code, "--approved")
		if note.State != "open" || !note.HasReviewLink || note.Note == nil || note.Review != nil {
			t.Fatal("ordinary open must leave the linked review unread")
		}
		note.noMail(t, q, r)
		for i := range 2 {
			if i == 1 {
				_, err = runHandoff(t, reportFixture, "report", code, "--approved")
				must(t, err)
			}
			v := projectReviewCall(t, "", "open", code, "--review", "--approved")
			got := v.Review
			if v.State != "open" || v.Note == nil || got == nil || got.State != "answer_received" || got.QuestionID != q || got.AnswerID != r || got.From != b.self.Name || got.Text != projectAnswer {
				t.Fatal("did not recover the selected formal answer after the invitation expired")
			}
			if p, err := chat.identity(); err != nil || p != nil || a.running() || b.running() {
				t.Fatal("read changed the new chat's identity or started a receiver")
			}
		}
		time.Sleep(4 * 24 * time.Hour)
		if _, err := runHandoff(t, "", "open", code, "--review", "--approved"); !errors.Is(err, errHandoffExpired) {
			t.Fatal("report or review read extended the seven-day lifetime")
		}
		if len(projectReviewCall(t, "", "here", "--approved").Choices) != 0 {
			t.Fatal("expired handoff still discoverable")
		}
		_, err = runHandoff(t, "", "forget", code, "--approved")
		must(t, err)
		if _, err := os.Lstat(ref); !os.IsNotExist(err) {
			t.Fatal("forgotten review reference remains")
		}
		t.Setenv("CODEX_THREAD_ID", testChatID)
		if v := recallCLI(t, reviewReadInput{QuestionID: q}, "answer_received"); v.Answer.ID != r {
			t.Fatal("forget affected original review history")
		}
	})
}

func TestHandoffReviewSelectionAndConsent(t *testing.T) {
	a, b := localReviewers(t)
	t.Chdir(t.TempDir())
	q, r := projectReview(t, a, b, projectAnswer)
	other, second := projectReview(t, a, b, "OTHER_REVIEW")
	third := newOwned(t, "third")
	now := time.Now().UnixMilli()
	plain := followPost(t, a, b, now, 0, "")
	reply := followPost(t, a, b, now, now, plain)
	comment := followPost(t, a, b, now, now, q)
	input := projectReviewInput(a, b, q, r)
	reject := func(body string, args ...string) {
		t.Helper()
		if _, err := runHandoff(t, body, args...); err == nil {
			t.Fatalf("accepted invalid operation %v", args)
		}
	}
	save := []string{"save", "--here", "--review", "--approved"}
	reject(input, save...) // Without an identifiable asking chat.
	projectReviewChat(t, a)
	reject(input, "save", "--review", "--approved")
	reject(input, "save", "--here", "--review")
	reject(input, "save", "--here", "--review", "--review", "--approved")
	reject(input, "save", "--here", "--review", "--reply", "--approved")
	reject(input, "save", "--here", "--approved")
	reject(withReplyInput(a, b.self.Name, q), "save", "--here", "--reply", "--approved")
	for _, bad := range []string{
		handoffFixture, withReplyInput(a, b.self.Name, plain),
		projectReviewInput(a, b, plain, reply), projectReviewInput(a, b, q, comment),
		projectReviewInput(a, b, other, r), projectReviewInput(a, b, q, second),
		projectReviewInput(a, b, r, q), projectReviewInput(b, a, q, r),
		projectReviewInput(a, third, q, r), projectReviewInput(a, b, q, q),
		projectReviewInput(a, b, "", r), projectReviewInput(a, b, q, ""),
		strings.Replace(input, "@", "", 1), strings.Replace(input, r, randomID(), 1),
		strings.Replace(input, `"question_id":`, `"question_id":null,"question_id":`, 1),
		strings.TrimSuffix(input, "}") + `,"review_answer_id":"` + r + `"}`,
		strings.TrimSuffix(input, "}") + `,"sent_id":"` + plain + `"}`,
	} {
		reject(bad, save...)
	}
	code := saveProjectReview(t, a, b, q, r)
	ordinary := linkReply(t, withReplyInput(a, b.self.Name, plain))
	reject("", "open", ordinary, "--review", "--approved")
	reject("", "open", code, "--reply", "--approved")
	reject("", "open", code, "--review")
	for _, extra := range []string{"--reply", "--moved", "--review"} {
		reject("", "open", code, "--review", extra, "--approved")
	}
	reject("", "here", "--review", "--approved")
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	reject(input, save...) // An unbound reader must not be able to create the link.
	if v := readLinkedReply(t, ordinary, "received"); v.Reply.ID != reply {
		t.Fatal("review selection changed ordinary reply behavior")
	}
	// Ordinary saved mail still follows the asker's existing contact policy.
	// A review additionally requires the reviewer's permission to stay free.
	must(t, b.policy(a.self.Name, Send))
	readLinkedReply(t, ordinary, "received")
	v := projectReviewCall(t, "", "open", code, "--review", "--approved")
	if v.Review == nil || v.Review.State != "unavailable" {
		t.Fatal("formal review failed to check the reverse permission")
	}
	v.noMail(t, q, r)
	must(t, a.policy(b.self.Name, Send))
	readLinkedReply(t, ordinary, "unavailable")
}

// An invitation on ordinary receivers has neither the foreground flag nor
// the named-review flag. A later linked comment still lacks the answer stamp.
func TestHandoffReviewOnRegularReceivers(t *testing.T) {
	for _, mode := range []string{"invitation", "named"} {
		t.Run(mode, func(t *testing.T) {
			f := namedReviewPair(t)
			t.Chdir(t.TempDir())
			a, b := f.a, f.b
			ask := []string{"request", "--to", b.self.Name}
			if mode == "invitation" {
				ask = []string{"ask", reviewPair(t, a, b), "--to", b.self.Name}
			}
			q := reviewMsg(t, a, projectQuestion, ask...).entry.Message.ID
			deliver(t, f.x)
			r := reviewMsg(t, b, projectAnswer, reviewByID("answer", a.self.Name, q)...).entry.Message.ID
			projectReviewChat(t, a)
			if _, err := runHandoff(t, projectReviewInput(a, b, q, r), "save", "--here", "--review", "--approved"); err == nil {
				t.Fatal("linked an answer reserved by the reviewer before it arrived")
			}
			t.Setenv("CODEX_THREAD_ID", "")
			deliver(t, f.y)
			comment, err := b.queueDirect(t.Context(), a.self.Name, "", "LATER_COMMENT", nil, q)
			must(t, err)
			deliver(t, f.y)
			t.Setenv("CODEX_THREAD_ID", testChatID)
			if _, err := runHandoff(t, projectReviewInput(a, b, q, comment.Message.ID), "save", "--here", "--review", "--approved"); err == nil {
				t.Fatal("ordinary comment accepted as the review")
			}
			if _, err := runHandoff(t, withReplyInput(a, b.self.Name, q), "save", "--here", "--reply", "--approved"); err == nil {
				t.Fatal("formal question accepted as ordinary mail")
			}
			code := saveProjectReview(t, a, b, q, r)
			t.Setenv("CODEX_THREAD_ID", "")
			t.Setenv("CLAUDE_CODE_SESSION_ID", resumeThread)
			v := projectReviewCall(t, "", "open", code, "--review", "--approved")
			if v.Review == nil || v.Review.State != "answer_received" || v.Review.AnswerID != r || v.Review.Text != projectAnswer {
				t.Fatal("lost the exact formal answer across hosts")
			}
		})
	}
}

func TestHandoffReviewRechecksEvidence(t *testing.T) {
	a, b := localReviewers(t)
	t.Chdir(t.TempDir())
	q, r := projectReview(t, a, b, projectAnswer)
	now := time.Now().UnixMilli()
	followPost(t, a, b, now, now, q, func(e *Entry) { e.Message.Text = "LATER_COMMENT" })
	projectReviewChat(t, a)
	original, err := detectChat("")
	must(t, err)
	code := saveProjectReview(t, a, b, q, r)
	other := saveProjectReview(t, a, b, q, r)
	dir, err := handoffDir(false)
	must(t, err)
	t.Setenv("CODEX_THREAD_ID", resumeThread)
	open := func(t *testing.T, id string) projectReviewOutput {
		t.Helper()
		return projectReviewCall(t, "", "open", id, "--review", "--approved")
	}
	unavailable := func(t *testing.T, id string) {
		t.Helper()
		v := open(t, id)
		if v.State != "open" || v.Note == nil || v.Review == nil || v.Review.State != "unavailable" {
			t.Fatal("failed verification must preserve the note without falling back to another answer")
		}
		v.noMail(t, q, r)
	}
	t.Run("different folder", func(t *testing.T) {
		t.Chdir(t.TempDir())
		v := open(t, code)
		if v.State != "different_folder" || v.Note != nil || v.Review != nil {
			t.Fatal("review crossed project folders")
		}
		v.noMail(t, q, r)
		moved := projectReviewCall(t, "", "open", code, "--moved", "--approved")
		if moved.State != "open" || moved.Note == nil || moved.HasReviewLink || moved.Review != nil {
			t.Fatal("moved recovery should only return the note")
		}
		moved.noMail(t, q, r)
	})
	t.Run("absent or ambiguous host chat", func(t *testing.T) {
		t.Setenv("CODEX_THREAD_ID", "")
		unavailable(t, code)
		t.Setenv("CODEX_THREAD_ID", resumeThread)
		t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
		unavailable(t, code)
	})
	t.Run("reader belongs to reviewer", func(t *testing.T) {
		t.Setenv("CODEX_THREAD_ID", "11111111-1111-4111-8111-111111111198")
		chat, err := detectChat("")
		must(t, err)
		must(t, chat.saveIdentity(b))
		unavailable(t, code)
	})
	must(t, os.WriteFile(handoffReplyPath(dir, other), reviewBytes(t, handoffReplyPath(dir, code)), 0600))
	unavailable(t, other)
	for name, path := range map[string]string{
		"original binding": filepath.Join(a.owner, ".chat-"+original.digest()+identitySuffix+".json"),
		"question":         a.file("sent", q),
		"answer":           a.file("inbox", r),
		"question marker":  filepath.Join(a.owner, reviewMailDir, q),
		"answer marker":    filepath.Join(a.owner, reviewMailDir, r),
	} {
		t.Run(name, func(t *testing.T) {
			must(t, os.Rename(path, path+".away"))
			t.Cleanup(func() { must(t, os.Rename(path+".away", path)) })
			unavailable(t, code)
		})
	}
	for _, record := range []struct{ folder, id string }{{"sent", q}, {"inbox", r}} {
		path := a.file(record.folder, record.id)
		data := reviewBytes(t, path)
		var e Entry
		must(t, json.Unmarshal(data, &e))
		e.Message.Text = "OTHER_REVIEW"
		storePageEntry(t, a, record.folder, e)
		unavailable(t, code)
		must(t, os.WriteFile(path, data, 0600))
	}
	if got := open(t, code).Review; got == nil || got.AnswerID != r || got.Text != projectAnswer {
		t.Fatal("valid original evidence no longer readable")
	}
	for _, pair := range [][2]*Profile{{a, b}, {b, a}} {
		from, to := pair[0], pair[1]
		for _, policy := range []string{Send, Both, Blocked} {
			must(t, from.policy(to.self.Name, policy))
			unavailable(t, code)
			t.Setenv("CODEX_THREAD_ID", testChatID)
			if _, err := runHandoff(t, projectReviewInput(a, b, q, r), "save", "--here", "--review", "--approved"); err == nil {
				t.Fatal("created a handoff without free permission in both directions")
			}
			t.Setenv("CODEX_THREAD_ID", resumeThread)
		}
		// Restore the default policy in the fixture before checking the other direction.
		must(t, os.Remove(from.file("personal", to.self.Name)))
		if got := open(t, code).Review; got == nil || got.AnswerID != r {
			t.Fatal("could not independently test both policy directions")
		}
	}
}
