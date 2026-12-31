package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

func TestLocalCheckRecheckOriginalVersion(t *testing.T) {
	for _, scope := range []string{"code to code", "code to handle", "handle to handle"} {
		t.Run(scope, func(t *testing.T) {
			f := localChecks(t)
			ctx := t.Context()
			a, b := f.a, f.b
			first, next := f.code, "@"+b.self.Name
			if scope == "handle to handle" {
				first = next
			} else if scope == "code to code" {
				next = first
			}
			oldSHA, newSHA := hash([]byte("fresh key")), hash([]byte("same key"))
			q, err := a.writeCheck(ctx, first, "ask", "", checkInput{Text: "Can a retry duplicate an order?", SHA256: oldSHA})
			must(t, err)
			deliver(t, f.x)
			id := q.Message.ID
			_, err = b.writeCheck(ctx, "@"+a.self.Name, "reply", id, checkInput{
				Text: "The retry uses another key.", SHA256: oldSHA, Verdict: "block",
			})
			must(t, err)
			deliver(t, f.y)
			if scope == "code to handle" {
				// Looking up by handle includes older meetings. A new code
				// for the same two agents must not include the old question.
				other := f.pairAgain(t)
				_, err = a.writeCheck(ctx, other, "ask", "", checkInput{Text: "Fixed?", Previous: id, SHA256: newSHA})
				if !errors.Is(err, errCheckQuestion) {
					t.Fatalf("another meeting recognized the old question: %v", err)
				}
			}
			must(t, a.policy(b.self.Name, Send))
			must(t, b.policy(a.self.Name, Both))
			client := checkClient(t, a, true)
			ask := checkToolInput{Op: "ask", Text: "Does the fix prevent duplicate orders?", Previous: id, SHA256: oldSHA}
			if next == f.code {
				ask.Code = next
			} else {
				ask.Peer = b.self.Name
			}
			cli := func(sha string) (checkReceipt, error) {
				t.Helper()
				data, err := json.Marshal(checkInput{Text: ask.Text, Previous: id, SHA256: sha})
				must(t, err)
				var buf bytes.Buffer
				var out checkReceipt
				err = selectAgent(ctx, []string{"as", a.self.Name, "check", next, "ask"}, bytes.NewReader(data), &buf)
				if err == nil {
					must(t, json.Unmarshal(buf.Bytes(), &out))
				} else if buf.Len() != 0 {
					t.Fatal("failed recheck returned a receipt")
				}
				return out, err
			}
			if _, err = cli(oldSHA); !errors.Is(err, errCheckInput) {
				t.Fatalf("unchanged bytes were not rejected: %v", err)
			}
			rejectCheckTool(t, client, ask)
			ask.SHA256 = newSHA
			must(t, a.policy(b.self.Name, Blocked))
			if _, err = cli(newSHA); !errors.Is(err, errCheckPair) {
				t.Fatalf("blocked contact accepted for recheck: %v", err)
			}
			rejectCheckTool(t, client, ask)
			if len(names(filepath.Join(a.path, "sent"))) != 1 || len(names(filepath.Join(a.path, "outbox"))) != 0 ||
				len(names(filepath.Join(a.path, "pending"))) != 0 {
				t.Fatal("rejected recheck created a message or approval")
			}

			must(t, a.policy(b.self.Name, Send))
			r := callCheck(t, client, ask)
			if r.State != "awaiting_owner" || r.Reused || r.Previous != id || r.ID == id {
				t.Fatal("changed bytes did not create a separately approved recheck")
			}
			again, err := cli(newSHA)
			must(t, err)
			if !again.Reused || again.ID != r.ID || again.State != "awaiting_owner" || again.Previous != id {
				t.Fatal("CLI did not resume the same pending recheck")
			}
			deliver(t, f.x)
			if b.regularMessage("pending", r.ID) || b.regularMessage("inbox", r.ID) {
				t.Fatal("recheck bypassed the sender's approval")
			}
			must(t, a.decide(r.ID, "approve"))
			deliver(t, f.x)
			if !b.regularMessage("pending", r.ID) || b.regularMessage("inbox", r.ID) {
				t.Fatal("recheck bypassed the recipient's approval")
			}
			must(t, b.decide(r.ID, "approve"))
			deliver(t, f.x)
			got, err := b.checkAction(ctx, "@"+a.self.Name, "match", r.ID, checkInput{SHA256: newSHA})
			must(t, err)
			if got.(checkResult).State != "match" {
				t.Fatal("reviewer could not match the changed bytes")
			}
		})
	}
}
