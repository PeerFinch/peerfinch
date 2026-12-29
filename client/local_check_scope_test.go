package main

import (
	"errors"
	"os"
	"testing"
)

func TestLocalCheckScanScope(t *testing.T) {
	f := localChecks(t)
	ctx := t.Context()
	ask := checkInput{Text: "Correct on retry?", SHA256: hash([]byte("bytes"))}
	q := f.ask(t, ask.Text, ask.SHA256).Message.ID
	reply := checkInput{Text: "Only one write.", SHA256: ask.SHA256, Verdict: "pass"}
	r, err := f.b.writeCheck(ctx, f.code, "reply", q, reply)
	must(t, err)
	deliver(t, f.y)
	for _, tc := range []struct {
		p      *Profile
		folder string
	}{{f.a, "sent"}, {f.a, "inbox"}, {f.b, "sent"}, {f.b, "inbox"}} {
		// The truncated row might be a prior send or a missing reply.
		// It cannot invalidate a separately verified question at a known ID.
		bad := tc.p.file(tc.folder, randomID())
		must(t, os.WriteFile(bad, []byte("{"), 0600))
		if _, err := tc.p.checkStatus(ctx, f.code, "", 0); !errors.Is(err, errCheckData) {
			t.Fatal("incomplete status returned", err)
		}
		op, id, want, in := "ask", "", q, ask
		read := "result"
		if tc.p == f.b {
			op, id, want, in = "reply", q, r.Message.ID, reply
			read = "match"
		}
		e, err := tc.p.writeCheck(ctx, f.code, op, id, in)
		if tc.folder == "sent" {
			if !errors.Is(err, errCheckData) {
				t.Fatal("ignored possible duplicate", op, err)
			}
		} else if err != nil || e.Message.ID != want {
			t.Fatal("unrelated incoming mail prevented reuse", op, err)
		}
		got, err := tc.p.checkAction(ctx, f.code, read, q, checkInput{SHA256: ask.SHA256})
		if read == "result" && tc.folder == "inbox" {
			if !errors.Is(err, errCheckData) {
				t.Fatal("ignored possible damaged reply", err)
			}
		} else {
			must(t, err)
			if v := got.(checkResult); read == "match" && (v.ID != q || v.State != "match") || read == "result" && (v.ID != r.Message.ID || v.State != "pass") {
				t.Fatal("wrong verified entry", read, v)
			}
		}
		must(t, os.Remove(bad))
	}
}

func TestLocalCheckMatchVerifiesDirectQuestion(t *testing.T) {
	f := localChecks(t)
	in := checkInput{SHA256: hash([]byte("bytes"))}
	q := f.ask(t, "Same version?", in.SHA256).Message.ID
	path := f.b.file("inbox", q)
	original, err := os.ReadFile(path)
	must(t, err)
	for _, change := range []func(*Entry){
		func(e *Entry) { e.Route = "relay" },
		func(e *Entry) { e.PeerFingerprint = hash([]byte("other")) },
		func(e *Entry) { e.Message.Check = nil },
		func(e *Entry) { e.Message.Check.Pair = hash([]byte("other pair")) },
		func(e *Entry) { e.Message.Text = "changed" },
	} {
		var e Entry
		must(t, readJSON(path, &e))
		change(&e)
		must(t, writeJSON(path, e))
		if _, err := f.b.checkAction(t.Context(), f.code, "match", q, in); !errors.Is(err, errCheckData) {
			t.Fatal("accepted damaged question", err)
		}
		must(t, os.WriteFile(path, original, 0600))
	}
	if _, err := f.b.checkAction(t.Context(), f.code, "match", randomID(), in); !errors.Is(err, errCheckQuestion) {
		t.Fatal("missing question", err)
	}
}
