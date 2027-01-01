package main

import (
	"context"
	"time"
)

// A known status includes both booleans even when false. A mismatched
// selection discloses only the state, just like the other patch commands.
type patchStatus struct {
	State          string               `json:"state"`
	Round          uint32               `json:"round,omitempty"`
	HasAnswer      *bool                `json:"has_answer,omitempty"`
	Nearby         *bool                `json:"nearby,omitempty"`
	ExpiresAt      int64                `json:"expires_at,omitempty"`
	SameQuestion   bool                 `json:"same_question,omitempty"`
	PendingContext *patchContextRequest `json:"pending_context,omitempty"`
}

// Read one existing record without claiming a round, running Git or opening
// any selected path. Subsequent commands independently verify their approval.
func (s patchScope) status(ctx context.Context, in patchInput, wait time.Duration) (patchStatus, error) {
	if err := s.checkHere(ctx); err != nil {
		return patchStatus{}, err
	}
	review := in.ReviewCode
	if in.ResultCode != "" {
		review = patchReviewCode(in.ResultCode)
	}
	s.answer = patchAnswerCode(review)
	dir, err := patchDir(false)
	if err != nil {
		return patchStatus{}, err
	}
	s.dir = dir
	selection := patchSelection(in.Files)
	if wait > 0 {
		if in.ReviewCode == "" || in.ResultCode != "" {
			return patchStatus{}, errPatchInput
		}
		return s.next(ctx, selection, in.Round, wait)
	}
	r, err := s.statusRecord(ctx)
	if err != nil {
		return patchStatus{}, err
	}
	if in.ResultCode != "" && s.actor != r.Question.Owner || in.ReviewCode != "" && s.actor != r.Reviewer {
		return patchStatus{}, errPatchUnavailable
	}
	if selection != r.Question.Selection {
		return patchStatus{State: "changed"}, nil
	}
	answered := r.Verdict != ""
	nearby := r.Question.Nearby || r.Question.sameQuestion()
	status := patchStatus{
		State: "known", Round: max(r.Question.Round, 1), HasAnswer: &answered,
		Nearby: &nearby, ExpiresAt: r.Question.Expires, SameQuestion: r.Question.sameQuestion(),
	}
	if r.Question.pendingContext() {
		status.PendingContext = r.Question.contextRequest()
	}
	return status, nil
}

func (s patchScope) statusRecord(ctx context.Context) (patchRecord, error) {
	unlock, err := openPatchLock(ctx, s.dir, false)
	if err != nil {
		return patchRecord{}, err
	}
	defer unlock()
	return s.load(ctx, "status")
}

// Only B may wait for the immediate successor to its completed round.
// The question may already have arrived when this one foreground call starts.
func (s patchScope) next(ctx context.Context, selection string, completed uint32, wait time.Duration) (patchStatus, error) {
	deadline := time.Now().Add(wait)
	bounded, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	var previous patchQuestion
	var answeredDigest string
	var canRequestContext bool
	for {
		final := answeredDigest != "" && time.Until(deadline) <= 0
		var r patchRecord
		var err error
		if final {
			// Recheck under the existing lock even at timeout. Bound this
			// final verification separately so a busy writer cannot start
			// another full lock wait or authorize a stale response.
			check, stop := context.WithTimeout(ctx, 20*time.Millisecond)
			r, err = s.statusRecord(check)
			stop()
		} else {
			r, err = s.statusRecord(bounded)
		}
		if err != nil {
			return patchStatus{}, err
		}
		if ctx.Err() != nil {
			return patchStatus{}, ctx.Err()
		}
		q := r.Question
		if r.Reviewer != s.actor {
			return patchStatus{}, errPatchUnavailable
		}
		if q.Selection != selection {
			return patchStatus{State: "changed"}, nil
		}
		if q.pendingContext() && q.Round == completed {
			// While waiting, accept only a reservation of the exact answer
			// we saw. Never report the expanded scope as a ready fix.
			if answeredDigest != "" {
				r.Question.ContextRound = previous.ContextRound
				r.Question.ContextSkipped = previous.ContextSkipped
				if r.digest(s.answer) != answeredDigest {
					return patchStatus{}, errPatchUnavailable
				}
			}
			return patchStatus{State: "confirm_context", PendingContext: q.contextRequest(), ExpiresAt: q.Expires}, nil
		}
		if q.Round >= 2 && r.Verdict == "" {
			// If a new fix superseded an unread reservation, the last
			// real review is two numbers earlier. Both writes may have
			// occurred between polls. Never follow a skipped number.
			predecessor := q.Round - 1
			skipped := q.ContextSkipped && q.ContextRound == predecessor
			if skipped {
				predecessor--
			}
			if q.sameQuestion() || max(completed, 1) != predecessor {
				return patchStatus{}, errPatchRound
			}
			sameContext := previous.ContextRound == q.ContextRound && previous.ContextSkipped == q.ContextSkipped
			if answeredDigest != "" && (previous.Owner != q.Owner || previous.Expires != q.Expires ||
				previous.Nearby != q.Nearby || previous.Version == q.Version ||
				!sameContext && !(skipped && canRequestContext)) {
				return patchStatus{}, errPatchUnavailable
			}
			return patchStatus{State: "ready", Round: q.Round, Nearby: &q.Nearby, ExpiresAt: q.Expires}, nil
		}
		if q.Round != completed || r.Verdict == "" || answeredDigest != "" && answeredDigest != r.Digest {
			return patchStatus{}, errPatchRound
		}
		if final {
			return patchStatus{State: "waiting"}, nil
		}
		// Retain only the scope and digest between polls.
		q.Text = ""
		canRequestContext = r.Verdict == "unverified" && !q.Nearby && !q.sameQuestion()
		previous, answeredDigest = q, r.Digest
		select {
		case <-ctx.Done():
			return patchStatus{}, ctx.Err()
		case <-time.After(min(200*time.Millisecond, time.Until(deadline))):
		}
	}
}
