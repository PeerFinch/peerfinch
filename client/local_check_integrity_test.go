package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalCheckDamagedPairCannotResend(t *testing.T) {
	f := localChecks(t)
	ask := checkInput{Text: "Can a retry duplicate the order?", SHA256: hash([]byte("draft"))}
	q := f.ask(t, ask.Text, ask.SHA256)
	reply := checkInput{Text: "No duplicate.", Verdict: "pass", SHA256: ask.SHA256}
	r, err := f.b.writeCheck(t.Context(), f.code, "reply", q.Message.ID, reply)
	must(t, err)
	deliver(t, f.y)
	// A different, intact meeting can involve the same agents.
	other := randomID()
	for _, side := range []struct {
		p    *Profile
		role string
	}{{f.a, "A"}, {f.b, "B"}} {
		_, err := enrollChat(t.Context(), other, side.role, side.p.self.Name)
		must(t, err)
	}
	second, err := f.a.checkPair(other)
	must(t, err)
	for _, tc := range []struct {
		p              *Profile
		op, parent, id string
		in             checkInput
	}{{f.a, "ask", "", q.Message.ID, ask}, {f.b, "reply", q.Message.ID, r.Message.ID, reply}} {
		list, err := tc.p.checkStatus(t.Context(), other, "", 0)
		must(t, err)
		if len(list.Checks) != 0 {
			t.Fatal("mixed two meetings")
		}
		path := tc.p.file("sent", tc.id)
		original, err := os.ReadFile(path)
		must(t, err)
		var entry Entry
		must(t, readJSON(path, &entry))
		entry.Message.Check.Pair = second.tag
		must(t, writeJSON(path, entry))
		if _, err := tc.p.writeCheck(t.Context(), f.code, tc.op, tc.parent, tc.in); !errors.Is(err, errCheckData) {
			t.Errorf("%s repeated after a corrupt pair label: %v", tc.op, err)
		}
		if len(names(filepath.Join(tc.p.path, "sent"))) != 1 || len(names(filepath.Join(tc.p.path, "outbox"))) != 0 {
			t.Errorf("duplicate %s queued", tc.op)
		}
		must(t, os.WriteFile(path, original, 0600))
	}
}

func TestLocalCheckInterruptedCommit(t *testing.T) {
	for _, policy := range []string{Free, Send} {
		f := localChecks(t)
		ctx := t.Context()
		must(t, f.a.policy(f.b.self.Name, policy))
		in := checkInput{Text: "How many attempts?", SHA256: hash([]byte("rev"))}
		q, err := f.a.writeCheck(ctx, f.code, "ask", "", in)
		must(t, err)
		id := q.Message.ID
		must(t, os.Remove(f.a.file("outbox", id)))
		list, err := f.a.checkStatus(ctx, f.code, "", 0)
		must(t, err)
		if len(list.Checks) != 1 || list.Checks[0].ID != id || list.Checks[0].State != "interrupted" || list.Checks[0].Delivery != "interrupted" {
			t.Fatal("interrupted check presented as queued", list)
		}
		value, err := f.a.checkAction(ctx, f.code, "result", id, checkInput{SHA256: in.SHA256})
		must(t, err)
		if got := value.(checkResult); got.State != "interrupted" || got.Delivery != "interrupted" {
			t.Fatal("interrupted check presented as waiting", got)
		}
		if _, err = f.a.writeCheck(ctx, "@"+f.b.self.Name, "ask", "", in); !errors.Is(err, errCheckStopped) {
			t.Fatal("silently accepted interrupted send", err)
		}
		if len(names(filepath.Join(f.a.path, "outbox"))) != 0 || len(names(filepath.Join(f.a.path, "sent"))) != 1 {
			t.Fatal("repaired an interrupted send without permission")
		}
		must(t, f.a.cancel(id))
		if f.a.deliveryState(q.Entry) != "cancelled" {
			t.Fatal("lost cancellation")
		}
	}
}

func TestLocalCheckPermissionAfterScan(t *testing.T) {
	f := localChecks(t)
	ctx := t.Context()
	for _, target := range []string{f.code, "@" + f.b.self.Name} {
		pair, err := f.a.checkPair(target)
		must(t, err)
		must(t, f.a.policy(f.b.self.Name, Blocked))
		if f.a.confirmCheck(ctx, target, pair) == nil {
			t.Fatal("policy change ignored")
		}
		must(t, f.a.policy(f.b.self.Name, Free))
	}
}
