package main

import (
	"context"
	"encoding/json"
	"errors"
)

var (
	errPatchRound     = errors.New("cannot verify this round. With approval, use patch status in the original chat. Omit round for the first review")
	errPatchRecheck   = errors.New("a recheck needs an answered review and two identifiable original chats. Check the previous result. If either chat cannot be identified, start a separate review with fresh approval")
	errPatchUnchanged = errors.New("the selected staged changes are still the reviewed version. Confirm that the intended fix has been staged before requesting a recheck")
	errPatchReceipt   = errors.New("cannot verify this reply. Use the original review_code and the answer_code from a matched read of this round in the original reviewing chat")
)

// The first read both identifies the reviewer and claims the question. On
// later rounds the identity stays pinned and each new read gets its own claim.
func (r patchRecord) validRound() bool {
	if r.Question.Round == 0 {
		return !r.RoundRead
	}
	return r.Question.Round >= 2 && r.Question.Owner != patchUnbound &&
		r.Reviewer != "" && r.Reviewer != patchUnbound && (r.RoundRead || r.Verdict == "")
}

// Called on every authorized load, including waits, comparisons and handoffs.
// A caller that doesn't know about rounds must never implicitly follow one.
func (s patchScope) checkRound(op string, r patchRecord) error {
	switch op {
	case "forget", "status":
		return nil
	case "recheck":
		if s.round < 2 || max(r.Question.Round, 1) != s.round-1 {
			return errPatchRound
		}
		if r.Verdict == "" || r.Question.Owner == patchUnbound || r.Reviewer == patchUnbound {
			return errPatchRecheck
		}
		return nil
	}
	if s.round != r.Question.Round {
		return errPatchRound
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
	raw, _ := json.Marshal(q)
	return "PFA-" + hash(append([]byte("PeerFinch patch round answer v1\n"+s.answer+"\n"), raw...))[:32]
}

// Under the snapshot lock after rechecking the complete answered predecessor.
// Copy its exact scope and original lease. Drop both the finding and read claim
// in the same atomic write, keeping only the original pair of chats.
func (s patchScope) recheck(ctx context.Context, r patchRecord, text, version string) (patchResult, error) {
	q := r.Question
	if q.Version == version {
		return patchResult{}, errPatchUnchanged
	}
	q.Round, q.Text, q.Version = s.round, text, version
	if err := s.save(ctx, patchRecord{Question: q, Reviewer: r.Reviewer}); err != nil {
		return patchResult{}, err
	}
	return patchResult{State: "waiting", ExpiresAt: q.Expires, Nearby: q.Nearby}, nil
}
