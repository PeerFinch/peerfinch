package main

import (
	"context"
	"errors"
	"os"
	"time"
)

var errPatchSnapshot = errors.New("the review was busy during verification. Check the selected files again")

const patchCaptureAttempts = 4

var errPatchGit = errors.New("cannot verify the selected staged text changes. Check the trusted checkout root, Git and exact selection")

var errPatchSelection = errors.New("each selected file needs staged text changes. Check the exact paths and staged changes in your editor. If you only saved a file, stage just the intended changes yourself before asking again. No invitation created")

var errPatchNearby = errors.New("review scope mismatch. Both chats must agree on the same context before reading")

func patchChanges(ctx context.Context, files []string) ([]stagedChange, error) {
	return patchContext(ctx, files, false, "")
}

func patchContext(ctx context.Context, files []string, nearby bool, expected string) ([]stagedChange, error) {
	// The staged reader creates an empty temporary working directory.
	if !patchOutsideCheckout(os.TempDir()) {
		return nil, errPatchGit
	}
	view := stagedLocal
	if nearby {
		view = stagedNearby
	}
	return readStagedContext(ctx, files, view, expected)
}

func (s *patchScope) ask(ctx context.Context, in patchInput) (patchResult, error) {
	version, err := in.questionVersion(ctx, s.nearby, "")
	if err != nil {
		return patchResult{}, err
	}
	return s.startQuestion(ctx, in, version)
}

func (in patchInput) questionVersion(ctx context.Context, nearby bool, previous string) (string, error) {
	changes, version, err := in.snapshot(ctx, nearby, "")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err == errStagedFiles {
		return "", errPatchSelection
	}
	if err != nil {
		return "", errPatchGit
	}
	// With rename detection off, a rename of a tracked file looks like
	// a deletion. A changed revisit requires all original paths in the index.
	if previous != "" && version != previous {
		for _, c := range changes {
			if c.Status == "D" {
				return "", errPatchSelection
			}
		}
	}
	return version, nil
}

func (s *patchScope) startQuestion(ctx context.Context, in patchInput, version string) (patchResult, error) {
	if err := s.checkHere(ctx); err != nil {
		return patchResult{}, err
	}
	var err error
	s.dir, err = patchDir(true)
	if err != nil {
		return patchResult{}, err
	}
	unlock, err := patchSnapshotLock(ctx, s.dir, true)
	if err != nil {
		return patchResult{}, err
	}
	defer unlock()
	return s.createQuestion(ctx, in, version)
}

// Under the patch lock, bind only the new question and the captured version.
func (s *patchScope) createQuestion(ctx context.Context, in patchInput, version string) (patchResult, error) {
	result := "PFR-" + randomID()
	review := patchReviewCode(result)
	s.answer = patchAnswerCode(review)
	if _, err := os.Lstat(s.path()); !os.IsNotExist(err) {
		return patchResult{}, errPatchStore
	}
	now := time.Now().UnixMilli()
	q := patchQuestion{
		Workspace: s.workspace, Owner: s.actor, Text: in.Text, Created: now, Expires: now + patchTTL,
		Selection: in.selection(), Version: version, Branch: s.branch, Nearby: s.nearby, Helper: s.helper,
	}
	if err := s.save(ctx, patchRecord{Question: q}); err != nil {
		return patchResult{}, err
	}
	s.created = &q
	return patchResult{State: "waiting", ReviewCode: review, ResultCode: result, ExpiresAt: q.Expires, Nearby: q.Nearby}, nil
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
	if wait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	for {
		unlock, err := openPatchLock(ctx, s.dir, op != "invite" && op != "compare")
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
		// A final locked read follows Git. A normal wait expiry can use this
		// last authorized record for the comparison, never for output.
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded && time.Until(deadline) <= 0 {
				return r, nil
			}
			return patchRecord{}, ctx.Err()
		case <-time.After(min(left, 200*time.Millisecond)):
			if time.Until(deadline) <= 0 {
				return r, nil
			}
		}
	}
}

func (s *patchScope) run(ctx context.Context, op string, in patchInput, wait time.Duration) (patchResult, error) {
	if err := s.checkHere(ctx); err != nil {
		return patchResult{}, err
	}
	s.round = in.Round
	switch op {
	case "revisit":
		return s.revisit(ctx, in)
	case "ask":
		for range patchCaptureAttempts {
			r, err := s.ask(ctx, in)
			if err != errPatchSnapshot {
				return r, err
			}
			if err := s.checkHere(ctx); err != nil {
				return patchResult{}, err
			}
		}
		return patchResult{}, errPatchSnapshot
	case "invite", "recheck", "result", "compare", "forget":
		s.answer = patchAnswerCode(patchReviewCode(in.ResultCode))
	case "read":
		s.answer = patchAnswerCode(in.ReviewCode)
	case "reply":
		s.answer = in.AnswerCode
		if s.round != 0 {
			s.answer = patchAnswerCode(in.ReviewCode)
		}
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
	selection := in.selection()
	before, err := s.selectRecord(ctx, op, selection, wait)
	if err != nil {
		return patchResult{}, err
	}
	result, err := s.afterSelection(ctx, op, in, before)
	if err == nil && result.State != "changed" {
		result.Round = s.round
	}
	return result, err
}

func (s patchScope) afterSelection(ctx context.Context, op string, in patchInput, before patchRecord) (patchResult, error) {
	selection := in.selection()
	for attempt := range patchCaptureAttempts {
		result, err := s.capture(ctx, op, in, before, selection)
		// Rechecks select a new version. Never silently substitute another
		// fix after contention. Existing checks stay pinned to their version.
		if err != errPatchSnapshot || op == "recheck" || attempt+1 == patchCaptureAttempts {
			return result, err
		}
		// No write has been made. Authorize against the same record,
		// discard all snapshots and never repeat a user wait.
		current, err := s.selectRecord(ctx, op, selection, 0)
		if err != nil {
			return patchResult{}, err
		}
		if !patchProgress(before, current) {
			return patchResult{}, errPatchUnavailable
		}
		before = current
	}
	return patchResult{}, errPatchSnapshot
}

func patchProgress(before, current patchRecord) bool {
	return before.Question == current.Question &&
		(before.Reviewer == "" || before.Reviewer == current.Reviewer) &&
		(!before.RoundRead || current.RoundRead) &&
		(before.Verdict == "" || before == current)
}

func (s patchScope) capture(ctx context.Context, op string, in patchInput, before patchRecord, selection string) (patchResult, error) {
	if before.Question.Selection != selection {
		return patchResult{State: "changed"}, nil
	}
	// A pasted invitation or an old review can never widen this read.
	if (op == "read" || op == "recheck") && !s.sameQuestion && before.Question.Nearby != s.nearby {
		return patchResult{}, errPatchNearby
	}
	if op == "reply" && in.AnswerCode != s.receipt(before.Question) {
		return patchResult{}, errPatchReceipt
	}
	// Only exact, approved names from this invocation can reach Git.
	// A verifies the original version only. Read the expanded hunks for
	// this one round only when B explicitly approves the reserved scope.
	var expected string
	if op == "read" && s.nearby {
		expected = before.Question.Version
	}
	changes, version, err := in.snapshot(ctx, s.nearby && !(op == "recheck" && s.sameQuestion), expected)
	if ctx.Err() != nil {
		return patchResult{}, ctx.Err()
	}
	if err == errStagedFiles || err == errStagedChanged {
		return patchResult{State: "changed"}, nil
	}
	if err == errStagedText && s.nearby && op == "read" {
		return patchResult{}, errors.New("cannot show the expanded selection. Use nonempty UTF-8 files up to 8 MiB and at most 128 KiB of changes including context. No new review was claimed")
	}
	if err != nil {
		return patchResult{}, errPatchGit
	}
	if op == "compare" {
		return s.compare(ctx, in.Files, before, changes)
	}
	unlock, err := patchSnapshotLock(ctx, s.dir, op != "invite")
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
	if !patchProgress(before, r) {
		return patchResult{}, errPatchUnavailable
	}
	if op == "recheck" {
		return s.recheck(ctx, r, in.Text, version)
	}
	if version != r.Question.Version {
		return patchResult{State: "changed"}, nil
	}
	switch op {
	case "invite":
		// Both loads require the original owner and an unclaimed question.
		// No read claim, new record, extended time limit or saved draft.
		return patchResult{State: "waiting", ReviewCode: patchReviewCode(in.ResultCode), ExpiresAt: r.Question.Expires, Nearby: r.Question.Nearby}, nil
	case "read":
		if r.Verdict != "" {
			return patchResult{}, errPatchDone
		}
		if r.Reviewer == "" || s.round != 0 && !r.RoundRead {
			r.Reviewer = s.actor
			r.RoundRead = s.round != 0
			if err := s.save(ctx, r); err != nil {
				return patchResult{}, err
			}
		}
		if s.nearby {
			for i := range changes {
				changes[i].Patch = changes[i].nearbyHunks
			}
		}
		for i, label := range s.fileLabels(r.Question, changes) {
			changes[i].FileNumber, changes[i].Citation = i+1, label
		}
		return patchResult{State: "match", Text: r.Question.Text, Changes: changes, AnswerCode: s.receipt(r.Question), Nearby: s.nearby, SameQuestion: s.sameQuestion}, nil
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
		citation := s.citedFile(r, changes)
		if r.Question.sameQuestion() {
			out := patchResult{State: "waiting", Nearby: true, SameQuestion: true, Verdict: r.Verdict, Text: r.Text}
			if !r.RoundRead {
				out.PendingContext = r.Question.contextRequest()
			} else if r.Verdict != "" {
				out.State, out.CitedFile = "answered", citation
			}
			return out, nil
		}
		if r.Verdict == "" {
			return patchResult{State: "waiting"}, nil
		}
		return patchResult{State: "answered", Verdict: r.Verdict, Text: r.Text, Nearby: r.Question.Nearby, CitedFile: citation}, nil
	}
	return patchResult{}, errPatchInput
}
