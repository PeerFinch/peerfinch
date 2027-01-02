package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
)

// Model an independent receiver publishing the ACK at a cancellation check.
// Vary the point of arrival so the test does not need actual concurrent I/O.
type receiptArrivalContext struct {
	context.Context
	remaining int
	arrive    func()
}

func (c *receiptArrivalContext) Err() error {
	c.remaining--
	if c.remaining == 0 {
		c.arrive()
	}
	return c.Context.Err()
}

func TestPrivateReceiptACKDuringRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		chat := identityChat(t)
		a, b := newOwned(t, "lin"), newOwned(t, "wang")
		must(t, chat.saveIdentity(a))
		for step := 1; step <= 6; step++ {
			root := privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: "Check the date."})
			ctx := &receiptArrivalContext{Context: t.Context(), remaining: step, arrive: func() {
				deliverPrivateStep(t, a, b, root)
			}}
			var out bytes.Buffer
			must(t, a.privateTaskCommand(ctx, []string{"wang", "--receipt", root.TaskID, "--until", "delivered", "--wait", "3"}, nil, &out))
			var r privateReceipt
			must(t, json.Unmarshal(out.Bytes(), &r))
			if !r.BriefDelivered || r.Outcome != "met" || r.NextAction != "wait_for_confirmation" || r.Accepted {
				t.Fatalf("ACK and next action disagree at check %d: %+v", step, r)
			}
		}
	})
}
