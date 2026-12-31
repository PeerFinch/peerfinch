package main

import (
	"context"
	"errors"
	"os"
	"time"
)

var errPatchGit = errors.New("cannot verify the selected staged text changes. Check the trusted checkout root, Git and exact selection")

func patchChanges(ctx context.Context, files []string) ([]stagedChange, error) {
	// The staged reader creates an empty temporary working directory.
	if !patchOutsideCheckout(os.TempDir()) {
		return nil, errPatchGit
	}
	return readStagedChanges(ctx, files)
}

func (s patchScope) ask(ctx context.Context, in patchInput) (patchResult, error) {
	changes, err := patchChanges(ctx, in.Files)
	if ctx.Err() != nil {
		return patchResult{}, ctx.Err()
	}
	if err != nil {
		return patchResult{}, errPatchGit
	}
	if err = s.checkHere(ctx); err != nil {
		return patchResult{}, err
	}
	s.dir, err = patchDir(true)
	if err != nil {
		return patchResult{}, err
	}
	unlock, err := patchLock(ctx, s.dir)
	if err != nil {
		return patchResult{}, err
	}
	defer unlock()
	result := "PFR-" + randomID()
	review := patchReviewCode(result)
	s.answer = patchAnswerCode(review)
	if _, err := os.Lstat(s.path()); !os.IsNotExist(err) {
		return patchResult{}, errPatchStore
	}
	now := time.Now().UnixMilli()
	q := patchQuestion{
		Workspace: s.workspace, Owner: s.actor, Text: in.Text, Created: now, Expires: now + patchTTL,
		Selection: patchSelection(in.Files), Version: stagedVersion(changes),
	}
	if err := s.save(ctx, patchRecord{Question: q}); err != nil {
		return patchResult{}, err
	}
	return patchResult{State: "waiting", ReviewCode: review, ResultCode: result, ExpiresAt: q.Expires}, nil
}

func (s patchScope) forget(ctx context.Context) (patchResult, error) {
	unlock, err := patchLock(ctx, s.dir)
	if err != nil {
		return patchResult{}, err
	}
	defer unlock()
	if _, err := s.load(ctx, "forget"); err != nil {
		return patchResult{}, err
	}
	if os.Remove(s.path()) != nil {
		return patchResult{}, errPatchStore
	}
	return patchResult{State: "forgotten"}, nil
}

// Poll only this record. Another command can claim, answer or forget it
// during the wait. Do not run Git until an answer arrives or time runs out.
func (s patchScope) selectRecord(ctx context.Context, op, selection string, wait time.Duration) (patchRecord, error) {
	deadline := time.Now().Add(wait)
	var question patchQuestion
	for {
		unlock, err := openPatchLock(ctx, s.dir, op != "invite")
		if err != nil {
			return patchRecord{}, err
		}
		r, err := s.load(ctx, op)
		unlock()
		if err != nil {
			return patchRecord{}, err
		}
		if question.Created != 0 && question != r.Question {
			return patchRecord{}, errPatchUnavailable
		}
		question = r.Question
		left := time.Until(deadline)
		if left <= 0 || r.Verdict != "" || question.Selection != selection {
			return r, nil
		}
		select {
		case <-ctx.Done():
			return patchRecord{}, ctx.Err()
		case <-time.After(min(left, 200*time.Millisecond)):
		}
	}
}

func (s patchScope) run(ctx context.Context, op string, in patchInput, wait time.Duration) (patchResult, error) {
	if err := s.checkHere(ctx); err != nil {
		return patchResult{}, err
	}
	switch op {
	case "ask":
		return s.ask(ctx, in)
	case "invite", "result", "forget":
		s.answer = patchAnswerCode(patchReviewCode(in.ResultCode))
	case "read":
		s.answer = patchAnswerCode(in.ReviewCode)
	case "reply":
		s.answer = in.AnswerCode
	default:
		return patchResult{}, errPatchInput
	}
	dir, err := patchDir(false)
	if err != nil {
		return patchResult{}, err
	}
	s.dir = dir
	if op == "forget" {
		return s.forget(ctx)
	}
	selection := patchSelection(in.Files)
	before, err := s.selectRecord(ctx, op, selection, wait)
	if err != nil {
		return patchResult{}, err
	}
	if before.Question.Selection != selection {
		return patchResult{State: "changed"}, nil
	}
	// Only exact, approved names from this invocation can reach Git.
	changes, err := patchChanges(ctx, in.Files)
	if ctx.Err() != nil {
		return patchResult{}, ctx.Err()
	}
	if err == errStagedFiles || err == errStagedChanged {
		return patchResult{State: "changed"}, nil
	}
	if err != nil {
		return patchResult{}, errPatchGit
	}
	unlock, err := openPatchLock(ctx, s.dir, op != "invite")
	if err != nil {
		return patchResult{}, err
	}
	defer unlock()
	// Re-read the actual record after Git. Only an unclaimed question
	// becoming claimed or an unanswered question becoming answered is valid.
	r, err := s.load(ctx, op)
	if err != nil {
		return patchResult{}, err
	}
	if before.Question != r.Question || before.Reviewer != "" && before.Reviewer != r.Reviewer ||
		before.Verdict != "" && before != r {
		return patchResult{}, errPatchUnavailable
	}
	if stagedVersion(changes) != r.Question.Version {
		return patchResult{State: "changed"}, nil
	}
	switch op {
	case "invite":
		// Both loads require the original owner and an unclaimed question.
		// No read claim, new record, extended time limit or saved draft.
		return patchResult{State: "waiting", ReviewCode: patchReviewCode(in.ResultCode), ExpiresAt: r.Question.Expires}, nil
	case "read":
		if r.Verdict != "" {
			return patchResult{}, errPatchDone
		}
		if r.Reviewer == "" {
			r.Reviewer = s.actor
			if err := s.save(ctx, r); err != nil {
				return patchResult{}, err
			}
		}
		return patchResult{State: "match", Text: r.Question.Text, Changes: changes, AnswerCode: s.answer}, nil
	case "reply":
		if r.Verdict != "" {
			if r.Verdict != in.Verdict || r.Text != in.Text {
				return patchResult{}, errPatchDone
			}
		} else {
			r.Verdict, r.Text = in.Verdict, in.Text
			if err := s.save(ctx, r); err != nil {
				return patchResult{}, err
			}
		}
		return patchResult{State: "answered"}, nil
	case "result":
		if r.Verdict == "" {
			return patchResult{State: "waiting"}, nil
		}
		return patchResult{State: "answered", Verdict: r.Verdict, Text: r.Text}, nil
	}
	return patchResult{}, errPatchInput
}
