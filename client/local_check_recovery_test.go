package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalCheckInterruptedDuringDelivery(t *testing.T) {
	for _, op := range []string{"ask", "reply"} {
		for _, phase := range []string{"awaiting_peer", "awaiting_receipt", "awaiting_peer_upgrade"} {
			t.Run(op+"/"+phase, func(t *testing.T) {
				f := localChecks(t)
				from, to, link := f.a, f.b, f.x
				in := checkInput{Text: "Approved words", SHA256: hash([]byte("sample"))}
				parent := ""
				if op == "reply" {
					parent = f.ask(t, "Can it retry?", in.SHA256).Message.ID
					from, to, link = f.b, f.a, f.y
					in.Verdict = "pass"
				}
				switch phase {
				case "awaiting_peer":
					must(t, to.policy(from.self.Name, Both))
				case "awaiting_receipt":
					send := link.send
					link.send = func(packet frame) error {
						if packet.Type == "finish" {
							return nil
						}
						return send(packet)
					}
				case "awaiting_peer_upgrade":
					link.checks = false
				}
				sent, err := from.writeCheck(t.Context(), f.code, op, parent, in)
				must(t, err)
				id := sent.Message.ID
				deliver(t, link)
				before, err := from.checkStatus(t.Context(), f.code, "", 0)
				must(t, err)
				if len(before.Checks) != 1 || before.Checks[0].State != phase {
					t.Fatal("wrong initial transfer status", before)
				}
				must(t, os.Remove(from.file("outbox", id)))
				from, err = namedProfile(from.self.Name)
				must(t, err)
				follow := runFollow(t, from).Checks
				if len(follow) != 1 || follow[0].State != "interrupted" {
					t.Fatal("missing interruption from follow-up", follow)
				}
				page, err := from.runCheckTool(t.Context(), checkToolInput{Op: "status", Peer: to.self.Name})
				must(t, err)
				if got := (*page.Checks)[0]; got.State != "interrupted" || got.Delivery != "interrupted" {
					t.Errorf("status reports state %s delivery %s after outbox lost", got.State, got.Delivery)
				}
				if op == "ask" {
					got, err := from.runCheckTool(t.Context(), checkToolInput{Op: "result", Peer: to.self.Name, QuestionID: id, SHA256: in.SHA256})
					must(t, err)
					if got.State != "interrupted" || got.Delivery != "interrupted" {
						t.Errorf("result reports state %s delivery %s after outbox lost", got.State, got.Delivery)
					}
				}
				if _, err = from.writeCheck(t.Context(), "@"+to.self.Name, op, parent, in); !errors.Is(err, errCheckStopped) {
					t.Errorf("retry did not report a stopped transfer: %v", err)
				}
				if len(names(filepath.Join(from.path, "outbox"))) != 0 || len(names(filepath.Join(from.path, "sent"))) != 1 {
					t.Fatal("recreated a missing queue item or sent twice")
				}
			})
		}
	}
}

// A status scan can load the pending row just before transfer.state commits
// the final receipt and removes its queue entry.
func TestLocalCheckFinalReceiptWins(t *testing.T) {
	f := localChecks(t)
	var ack frame
	send := f.y.send
	f.y.send = func(packet frame) error {
		if packet.Type == "ack" {
			ack = packet
			return nil
		}
		return send(packet)
	}
	q := f.ask(t, "Review?", hash([]byte("sample")))
	id := q.Message.ID
	stale, ok := f.a.verifiedMail("sent", id)
	if !ok || ack.ID != id || stale.State != "awaiting_receipt" || f.a.deliveryState(stale) != "awaiting_receipt" {
		t.Fatal("missing pending receipt")
	}
	must(t, f.x.receive(ack))
	if f.a.regularMessage("outbox", id) || f.a.deliveryState(stale) != "delivered" {
		t.Fatal("queue cleanup hid the final receipt")
	}
}
