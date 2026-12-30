package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDirectRestartInterruptedReceipt(t *testing.T) {
	useHome(t)
	for _, kind := range []string{"text", "file"} {
		t.Run(kind, func(t *testing.T) {
			a, b := friends(t)
			text := "tomorrow"
			var files []string
			if kind == "file" {
				text = ""
				files = []string{"release.zip"}
				must(t, os.WriteFile(filepath.Join(a.path, "share", files[0]), []byte("fixture"), 0600))
			}
			e, err := a.queue(b.self.Name, text, files)
			must(t, err)
			id := e.Message.ID
			// Simulate a shutdown after saving sent/ but before publishing outbox/.
			must(t, os.Remove(a.file("outbox", id)))
			before, err := os.ReadFile(a.file("sent", id))
			must(t, err)
			a, err = openProfile(a.path)
			must(t, err)
			b, err = openProfile(b.path)
			must(t, err)
			x, y := pipe(t, a, b, false)
			defer x.close()
			defer y.close()
			deliver(t, x)
			state, err := a.followState(e)
			must(t, err)
			if state != "interrupted" || b.regularMessage("inbox", id) {
				t.Fatal("interrupted message unexpectedly eligible for delivery", state)
			}
			exact, err := a.sentHistory(b.self.Name, id)
			must(t, err)
			page, err := a.sentPage(b.self.Name, "", kind == "file")
			must(t, err)
			for _, h := range []History{exact, page} {
				if len(h.Messages) != 1 || h.Messages[0].ID != id {
					t.Fatal("lost the original sent record")
				}
				if v := h.Messages[0]; v.State != state || v.PendingDelivery != nil {
					t.Errorf("follow-up=%s, original receipt=%s, pending=%+v", state, v.State, v.PendingDelivery)
				}
			}
			after, err := os.ReadFile(a.file("sent", id))
			must(t, err)
			if !bytes.Equal(before, after) || len(names(filepath.Join(a.path, "outbox"))) != 0 {
				t.Fatal("receipt lookup changed or requeued interrupted mail")
			}
		})
	}
}

func TestDirectRestartFinalReceiptWins(t *testing.T) {
	useHome(t)
	a, b := friends(t)
	e, err := a.queue(b.self.Name, "tomorrow", nil)
	must(t, err)
	id := e.Message.ID
	x, y := pipe(t, a, b, true)
	deliver(t, x)
	x.close()
	y.close()
	a, err = openProfile(a.path)
	must(t, err)
	b, err = openProfile(b.path)
	must(t, err)
	// A history scan can load the pending row just before the receiver
	// acknowledges the original offer and the sender clears its outbox.
	stale, ok := a.verifiedMail("sent", id)
	if !ok || a.deliveryState(stale) != "awaiting_receipt" {
		t.Fatal("lost ACK should stay unconfirmed with an intact queue")
	}
	x, y = pipe(t, a, b, false)
	defer x.close()
	defer y.close()
	deliver(t, x)
	if a.regularMessage("outbox", id) || a.deliveryState(stale) != "delivered" || len(b.log("", 5, true)) != 1 {
		t.Fatal("queue cleanup hid the final receipt or duplicated delivery")
	}
}
