package main

import (
	"context"
	"os"
	"time"
)

// A lost receipt must never undo an existing review, claim, answer or
// recheck. Only an incomplete ask can leave a new review with no usable code.
func (s patchScope) lostReceipt(complete bool) error {
	if s.created == nil {
		return errPatchOutput
	}
	if complete {
		return errPatchKept
	}
	// Output can block while another chat uses an invitation. Reacquire the
	// existing lock and require the exact original, unclaimed record.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if s.check(ctx) != nil {
		return errPatchKept
	}
	unlock, err := openPatchLock(ctx, s.dir, false)
	if err != nil {
		return errPatchKept
	}
	defer unlock()
	want := patchRecord{Question: *s.created}
	want.Digest = want.digest(s.answer)
	var got patchRecord
	if exchangeRecord(s.path(), handoffLimit, &got) != nil || got != want ||
		s.check(ctx) != nil || os.Remove(s.path()) != nil {
		return errPatchKept
	}
	return errPatchRemoved
}
