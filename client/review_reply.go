package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The host owns a dedicated terminal for exactly one process. No other
// agent, command, file, invitation or recipient can be selected on stdin.
const maxReviewReplyLine = 1024 // compact UTF-8 JSON including LF

var (
	errReviewTerminal   = errors.New("requires a dedicated interactive terminal for one reply")
	errReviewReplyInput = errors.New("reply input closed, expired or invalid. Check the original review in this chat before replying")
)

type reviewTerminal interface {
	arm() error
	readLine(context.Context) ([]byte, error)
	close() error
}

func (o reviewEntryOptions) interactive(ctx context.Context, t chatTarget, tty reviewTerminal, code string, out io.Writer) (err error) {
	defer func() {
		if e := tty.close(); e != nil {
			err = errors.Join(err, fmt.Errorf("could not restore the terminal. Check the original review before retrying: %w", e))
		}
	}()
	if !o.replyOnce || o.request.op != "accept" || o.wait <= 0 || t.digest() == "" || o.unbound != "" {
		return errReviewEntryUsage
	}
	return o.receive(ctx, t, sessionSingle, tty, code, out)
}

func (o reviewEntryOptions) interactiveQuestion(v reviewEntryResult) bool {
	return o.replyOnce && !v.Reused && !v.approvalPolicy && v.Policy == Free &&
		v.State == "accepted" && v.Role == "reviewer" && v.Peer == o.request.from &&
		v.Phase == "question_received" && v.Question != nil && v.Answer == nil &&
		v.Question.State == "received" && v.Question.foreground && validID.MatchString(v.Question.ID)
}

// A machine-readable progress event, only for the opt-in interactive path.
// It never includes a question, marker, code or invitation to send input.
func (o reviewEntryOptions) reportPair(v reviewResult, out io.Writer) error {
	if !o.replyOnce || v.Reused || v.State != "accepted" || v.Role != "reviewer" || v.Self == "" || v.Peer != o.request.from {
		return errReviewUnavailable
	}
	return json.NewEncoder(out).Encode(struct {
		Phase string `json:"phase"`
		Self  string `json:"self"`
		Peer  string `json:"peer"`
	}{"paired", v.Self, v.Peer})
}

type reviewInputPrompt struct {
	reviewEntryResult
	Waiting  bool  `json:"waiting_for_reply_input"`
	Deadline int64 `json:"reply_input_until_ms"`
	Limit    int   `json:"reply_line_bytes"`
}

func parseReviewReply(line []byte, question, code string) (string, error) {
	if len(line) < 2 || len(line) > maxReviewReplyLine || line[len(line)-1] != '\n' ||
		bytes.IndexFunc(line[:len(line)-1], func(r rune) bool { return r < ' ' || r == 0x7f }) >= 0 {
		return "", errReviewReplyInput
	}
	var r struct {
		Question string `json:"question_id"`
		Text     string `json:"text"`
	}
	fields := strictInputFields(line, maxReviewReplyLine, &r)
	if len(fields) != 2 || !fields.only("question_id", "text") || r.Question != question ||
		!validID.MatchString(question) || !validReviewText(r.Text, code) || strings.ContainsRune(r.Text, utf8.RuneError) || strings.IndexFunc(r.Text, unicode.IsControl) >= 0 {
		return "", errReviewReplyInput
	}
	return r.Text, nil
}

func (o reviewEntryOptions) reply(ctx context.Context, original chatTarget, p *Profile, tty reviewTerminal, code string, v reviewEntryResult, until time.Time, out io.Writer) error {
	// The first read has released every receiver and profile lock. Keep no
	// draft on disk. Ordinary checks run again under lock before any send.
	// The advertised input window must leave the same send budget checked below.
	const sendReserve = time.Second
	deadline := time.Now().Add(time.Minute)
	if latest := until.Add(-sendReserve); latest.Before(deadline) {
		deadline = latest
	}
	if time.Until(deadline) <= 0 {
		return json.NewEncoder(out).Encode(v)
	}
	if err := tty.arm(); err != nil {
		return fmt.Errorf("question received by @%s. Check the original review in this chat: %w", v.Self, err)
	}
	input, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if err := json.NewEncoder(out).Encode(reviewInputPrompt{v, true, deadline.UnixMilli(), maxReviewReplyLine}); err != nil {
		return err
	}
	line, err := tty.readLine(input)
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %w", errWriteCanceled, ctx.Err())
	}
	if err != nil || input.Err() != nil || !time.Now().Before(deadline) {
		return errReviewReplyInput
	}
	text, err := parseReviewReply(line, v.Question.ID, code)
	if err != nil {
		return err
	}
	// Stay in the original chat and use the very same receiver settings.
	t, state := inspectChat("")
	if state != sessionSingle || original.digest() != t.digest() || t.otherListener(p) {
		return errFollowIdentity
	}
	budget := time.Until(until)
	if budget < sendReserve || input.Err() != nil {
		return errReviewReplyInput
	}
	reply, err := p.runReview(ctx, reviewRequest{op: "answer", key: o.request.key, from: v.Peer,
		parent: v.Question.ID, text: text, foreground: budget, freshReply: true})
	if err != nil {
		return fmt.Errorf("check the original review before attempting another reply: %w", err)
	}
	return json.NewEncoder(out).Encode(reply)
}
