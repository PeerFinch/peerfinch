package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"
)

var errReadyFromPatch = errors.New("cannot verify the original staged reviewer. Use the exact answered patch result input in the original chat and project within 24 hours. Check --receipt-only before setup. For matching, connect both original chats and enable text previews in the reviewer. Nothing sent. Do not substitute another contact")

// A staged review already records both exact chat digests. Match them only
// on explicit request with the original result capability. A handoff note,
// shared folder, file selection or verdict alone cannot identify a reviewer.
// Never read Git or files. This identifies a chat, not a current verdict.
func readyFromPatch(ctx context.Context, in io.Reader, out io.Writer, receiptOnly bool) error {
	if in == nil || out == nil || ctx.Err() != nil {
		return errReadyFromPatch
	}
	actor := patchActor()
	_, workspace, err := handoffFolder()
	if err != nil || !validHash.MatchString(actor) {
		return errReadyFromPatch
	}
	dir, err := patchDir(false)
	if err != nil {
		return errReadyFromPatch
	}
	const limit = 6*patchTextLimit + 16384
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	var input patchInput
	fields := strictInputFields(data, limit, &input)
	if err != nil || fields == nil || !input.validFields("result", fields, false) {
		return errReadyFromPatch
	}
	s := patchScope{actor: actor, workspace: workspace, dir: dir, answer: patchAnswerCode(patchReviewCode(input.ResultCode)), round: input.Round}
	match := func() (patchRecord, bool) {
		unlock, err := openPatchLock(ctx, dir, false)
		if err != nil {
			return patchRecord{}, false
		}
		defer unlock()
		r, err := s.load(ctx, "result")
		return r, err == nil && r.paired() && r.Verdict != "" && !r.Question.pendingContext() && r.Question.Selection == patchSelection(input.Files)
	}
	record, ok := match()
	if !ok || s.check(ctx) != nil || time.Now().UnixMilli() >= record.Question.Expires {
		return errReadyFromPatch
	}
	if receiptOnly {
		return json.NewEncoder(out).Encode(struct {
			State string `json:"state"`
		}{"eligible"})
	}
	// Recheck for deletion, expiry or replacement after consulting the local
	// bindings. Do not hold a patch lock across profile lookups or writes.
	r, ok := liveReviewPair(ctx, record.Reviewer)
	if !ok {
		return errReadyFromPatch
	}
	current, ok := match()
	if !ok || current != record || s.check(ctx) != nil || time.Now().UnixMilli() >= record.Question.Expires {
		return errReadyFromPatch
	}
	return json.NewEncoder(out).Encode(matchedReviewer{r, "staged_receipt"})
}
