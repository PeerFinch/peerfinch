package main

import (
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func TestDirectApprovalAfterOffer(t *testing.T) {
	for _, tc := range []struct {
		name, policy, before, after string
	}{
		{"both approvals", Send, "awaiting_peer", "expired"},
		{"receiver approval only", Free, "awaiting_peer", "awaiting_peer"},
		{"lost receipt", Send, "awaiting_receipt", "awaiting_receipt"},
		{"delivered", Send, "delivered", "delivered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				useHome(t)
				a := newOwned(t, "lin")
				b, err := initProfile(t.TempDir(), "wang")
				must(t, err)
				must(t, a.pin(b.card(), tc.policy))
				must(t, b.add(a.card()))
				if tc.before == "awaiting_peer" {
					must(t, b.policy(a.self.Name, Both))
				}
				e, err := a.queue(b.self.Name, "Which date is missing?", nil)
				must(t, err)
				id := e.Message.ID
				// The receiver saw the offer only an hour before the sender's
				// deadline. Their approval windows end at different times.
				time.Sleep(23 * time.Hour)
				if tc.policy == Send {
					must(t, a.decide(id, "approve"))
				}
				x, y := pipe(t, a, b, tc.before == "awaiting_receipt")
				deliver(t, x)
				x.close()
				y.close()
				a, err = namedProfile(a.self.Name)
				must(t, err)
				check := func(want string) {
					t.Helper()
					before := taskHistoryDisk(t, a)
					h, err := a.sentHistory(b.self.Name, id)
					must(t, err)
					replies, err := a.repliesPage(t.Context(), b.self.Name, id, "")
					must(t, err)
					f, err := a.followUp(t.Context(), followInput{})
					must(t, err)
					if h.Messages[0].State != want || replies.ParentDelivery == nil ||
						replies.ParentDelivery.State != want || (f.Totals.Stopped == 1) != (want == "expired") ||
						want != "delivered" && (len(f.Deliveries) != 1 || f.Deliveries[0].State != want) {
						t.Errorf("want %s, receipt=%s parent=%+v deliveries=%+v", want, h.Messages[0].State, replies.ParentDelivery, f.Deliveries)
					}
					if !reflect.DeepEqual(before, taskHistoryDisk(t, a)) {
						t.Fatal("approval lookup changed local records")
					}
				}
				time.Sleep(time.Hour - time.Millisecond)
				check(tc.before)
				time.Sleep(time.Millisecond)
				check(tc.after)
				if tc.before == "awaiting_peer" {
					must(t, b.decide(id, "approve"))
					x, y = pipe(t, a, b, false)
					deliver(t, x)
					x.close()
					y.close()
				}
				if b.regularMessage("inbox", id) != (tc.after != "expired") {
					t.Fatal("receipt disagreed with actual delivery")
				}
			})
		})
	}
}
