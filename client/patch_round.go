package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
)

var (
	errPatchRound     = errors.New("cannot verify this round. With approval, use patch status in the original chat. Omit round for the first review")
	errPatchRecheck   = errors.New("a normal recheck needs an answer and both original identifiable chats. If the staged files changed before a reply, see peerfinch help patch for how to replace an unanswered round with fresh approval")
	errPatchReviewer  = errors.New("a replacement needs both original identifiable chats and a reviewer who opened the first invitation. If unavailable, start a new review with fresh approval")
	errPatchUnchanged = errors.New("the selected staged changes are still the same. Confirm that the intended fix has been staged before requesting a recheck")
	errPatchReceipt   = errors.New("cannot verify this reply. Use the original review_code and the answer_code from a matched read of this round in the original reviewing chat")
	errPatchContext   = errors.New("extra context needs an unverified narrow review, the same question and staged version, and fresh permission in both original chats. Check patch status before proceeding")
)

// Only metadata. Neither waiting nor resuming grants access to any hunks.
type patchContextRequest struct {
	Round            uint32 `json:"round"`
	PreviousRound    uint32 `json:"previous_round"`
	FixRound         uint32 `json:"fix_round"`
	MaxLinesEachSide int    `json:"max_lines_each_side"`
}

func (q patchQuestion) pendingContext() bool {
	return q.ContextRound > q.Round
}

func (q patchQuestion) sameQuestion() bool {
	return q.ContextRound != 0 && q.ContextRound == q.Round
}

func (q patchQuestion) contextRequest() *patchContextRequest {
	n := q.ContextRound
	return &patchContextRequest{Round: n, PreviousRound: n - 1, FixRound: n + 1, MaxLinesEachSide: stagedNearbyLines}
}

// The first read both identifies the reviewer and claims the question. On
// later rounds the identity stays pinned and each new read gets its own claim.
func (r patchRecord) validRound() bool {
	q := r.Question
	if q.ContextSkipped && (q.ContextRound == 0 || q.ContextRound >= q.Round) {
		return false
	}
	if q.ContextRound != 0 {
		// A reservation always leaves a distinct round for a replacement
		// fix. The pending record retains the original unverified answer.
		if q.Nearby || q.ContextRound < 2 || q.ContextRound == math.MaxUint32 ||
			q.Owner == patchUnbound || r.Reviewer == "" || r.Reviewer == patchUnbound ||
			q.pendingContext() && (q.ContextRound-1 != max(q.Round, 1) || r.Verdict != "unverified") ||
			q.sameQuestion() && !r.RoundRead {
			return false
		}
	}
	if r.Question.Round == 0 {
		return !r.RoundRead
	}
	return r.Question.Round >= 2 && r.Question.Owner != patchUnbound &&
		r.Reviewer != "" && r.Reviewer != patchUnbound && (r.RoundRead || r.Verdict == "")
}

// Called on every authorized load, including waits, comparisons and handoffs.
// A caller that doesn't know about rounds must never implicitly follow one.
func (s patchScope) checkRound(op string, r patchRecord) error {
	q := r.Question
	switch op {
	case "forget", "status":
		return nil
	case "recheck":
		if s.round < 2 || max(q.Round, q.ContextRound, 1) != s.round-1 {
			return errPatchRound
		}
		if s.replacePending {
			// Check twice, before Git and under the final write lock. An
			// answer arriving in between must survive. A first invitation
			// alone never identifies B. Later rounds keep B even while unread.
			if !r.paired() {
				return errPatchReviewer
			}
			if r.Verdict != "" {
				return errPatchDone
			}
			return nil
		}
		if r.Verdict == "" || !r.paired() {
			return errPatchRecheck
		}
		if s.sameQuestion && (!s.nearby || q.Nearby || q.pendingContext() || q.sameQuestion() ||
			r.Verdict != "unverified" || s.round == math.MaxUint32) {
			return errPatchContext
		}
		return nil
	}
	if q.pendingContext() && s.round == q.ContextRound {
		switch op {
		case "read":
			if !s.sameQuestion || !s.nearby {
				return errPatchContext
			}
			return nil
		case "result", "compare":
			return nil
		}
	}
	if s.round != r.Question.Round {
		return errPatchRound
	}
	if op == "read" && (s.sameQuestion != q.sameQuestion() || s.sameQuestion && !s.nearby) {
		return errPatchContext
	}
	if op == "reply" && s.round != 0 && !r.RoundRead {
		return errPatchReceipt
	}
	return nil
}

// The original PFP still locates the single private record. Bind the PFA
// returned to B to the exact question, even when a fix restores older bytes.
func (s patchScope) receipt(q patchQuestion) string {
	if q.Round == 0 {
		return s.answer
	}
	// A reservation for a later round is not part of the already
	// reviewed question. Keep a lost receipt replayable until the
	// active round changes, including after a skipped reservation.
	if !q.sameQuestion() {
		q.ContextRound, q.ContextSkipped = 0, false
	}
	raw, _ := json.Marshal(q)
	return "PFA-" + hash(append([]byte("PeerFinch patch round answer v1\n"+s.answer+"\n"), raw...))[:32]
}

// Under the snapshot lock after checking the predecessor again. A changed
// fix always takes a fresh round and clears the prior read claim.
// A request for context reserves the immediate successor without discarding
// the prior answer. A changed fix skips a reservation, retiring its number.
func (s patchScope) recheck(ctx context.Context, r patchRecord, text, version string) (patchResult, error) {
	q := r.Question
	if s.sameQuestion {
		if q.Version != version {
			return patchResult{State: "changed"}, nil
		}
		r.Question.ContextRound, r.Question.ContextSkipped = s.round, false
		if err := s.save(ctx, r); err != nil {
			return patchResult{}, err
		}
		return patchResult{State: "waiting", ExpiresAt: q.Expires, Nearby: true, SameQuestion: true, PendingContext: r.Question.contextRequest()}, nil
	}
	if q.Version == version {
		return patchResult{}, errPatchUnchanged
	}
	if q.pendingContext() {
		q.ContextSkipped = true
	}
	q.Round, q.Text, q.Version = s.round, text, version
	if err := s.save(ctx, patchRecord{Question: q, Reviewer: r.Reviewer}); err != nil {
		return patchResult{}, err
	}
	return patchResult{State: "waiting", ExpiresAt: q.Expires, Nearby: q.Nearby}, nil
}
