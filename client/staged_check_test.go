//go:build !devicecheck

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestStagedCheckLocalConsent(t *testing.T) {
	id := strings.Repeat("d", 32)
	command := func(op string) []string {
		v := []string{"@reviewer", "staged", op}
		if op != "ask" {
			v = append(v, id)
		}
		return append(v, "--approved")
	}
	try := func(s string, args []string, ok bool) {
		t.Helper()
		r, files, err := parseStagedCheck(args, strings.NewReader(s))
		if ok {
			if err != nil || r.Peer != "reviewer" || r.SHA256 != "" || len(files) == 0 {
				t.Fatal("valid request was lost")
			}
			data, err := json.Marshal(r)
			must(t, err)
			if strings.Contains(string(data), "cart.go") || strings.Contains(string(data), "\"files\"") {
				t.Fatal("local selection entered the check request")
			}
		} else if !errors.Is(err, errStagedUse) || files != nil || r != (checkToolInput{}) {
			t.Fatal("invalid request reached the review")
		}
	}
	body := `{"files":["app/cart.go"],"text":"Does the cart reject a repeated order?"}`
	ask := command("ask")
	try(body, ask, true)
	try(`{"files":["a"],"text":"What changes?"}`, ask, true)
	try(`{"files":["app/cart.go"],"text":"Fixed?","previous_question_id":"`+id+`"}`, ask, true)
	try(`{"files":["app/cart.go"]}`, command("match"), true)
	try(`{"files":["app/cart.go"]}`, command("result"), true)
	try(`{"files":["app/cart.go"],"text":"Try a repeat.","verdict":"block"}`, command("reply"), true)
	for _, v := range [][]string{ask[:3], {"reviewer", "staged", "ask", "--approved"}, {"@reviewer", "staged", "ask", id, "--approved"}, {"@reviewer", "staged", "match", "--approved"}, {"@reviewer", "staged", "result", "LATEST", "--approved"}, command("status"), command("preview")} {
		try(body, v, false)
	}
	for _, s := range []string{
		body + body, `{}`, `null`, `{"files":[],"text":"test"}`,
		`{"files":["app/cart.go"],"files":["other/file"],"text":"test"}`,
		`{"files":["cart.go"],"Text":"test"}`, `{"files":["cart.go"],"text":null}`,
		`{"files":["cart.go"],"text":"test","sha256":"` + strings.Repeat("a", 64) + `"}`,
		`{"files":["cart.go"],"text":"test","previous_question_id":""}`,
		`{"files":["cart.go"],"text":"see line 2 of CART.go"}`,
		`{"files":["app/cart.go"],"text":"see app/cart.go"}`,
		`{"files":["cart.go"],"text":"object ` + strings.Repeat("a", 40) + `"}`,
		`{"files":["cart.go"],"text":"@@ -2,3 +2,4 @@"}`,
		`{"files":["cart.go"],"text":"test","verdict":"pass"}`,
	} {
		try(s, ask, false)
	}
	try(body, command("result"), false)
	try(`{"files":["cart.go"],"verdict":"unverified","text":"Unknown"}`, command("reply"), false)
	if _, _, err := parseStagedCheck(ask, nil); err == nil {
		t.Fatal("implicit scope")
	}
	// An MCP request can never cause the CLI to read paths or invoke Git.
	for _, data := range []string{`{"peer":"reviewer","op":"staged","files":["cart.go"]}`, `{"peer":"reviewer","op":"ready","files":["cart.go"]}`} {
		if _, err := parseCheckTool([]byte(data)); err == nil {
			t.Fatal("MCP accepted file access")
		}
	}
}

func TestStagedCheckVersionBindsEveryFile(t *testing.T) {
	c := stagedChange{Path: "cart.go", Patch: "@@ -1 +1 @@\n-red\n+green\n", Status: "M", BeforeMode: "100644", AfterMode: "100644", before: "before", after: "after"}
	base := stagedVersion([]stagedChange{c})
	if !validHash.MatchString(base) {
		t.Fatal("invalid label")
	}
	for _, change := range []func(*stagedChange){
		func(x *stagedChange) { x.Path = "other.go" }, func(x *stagedChange) { x.BeforeMode = "100755" },
		func(x *stagedChange) { x.AfterMode = "100755" }, func(x *stagedChange) { x.Status = "A" },
		func(x *stagedChange) { x.before = "other" }, func(x *stagedChange) { x.after = "other" },
		func(x *stagedChange) { x.Patch += "\n" },
	} {
		altered := c
		change(&altered)
		if stagedVersion([]stagedChange{altered}) == base || stagedVersion([]stagedChange{c, altered}) == base {
			t.Fatal("selection drift was ignored")
		}
	}
}

func TestStagedCheckMissingApprovalReadsNothing(t *testing.T) {
	// Check the flag before touching either the local account or input.
	var p *Profile
	err := p.stagedCommand(context.Background(), []string{"@review", "staged", "ask"}, stagedTrapReader{}, io.Discard)
	if !errors.Is(err, errStagedUse) {
		t.Fatal("missing approval not rejected")
	}
}

type stagedTrapReader struct{}

func (stagedTrapReader) Read([]byte) (int, error) { panic("input read without consent") }

func TestStagedResultWaitConsent(t *testing.T) {
	id := randomID()
	var p *Profile
	reject := func(args string, in io.Reader) {
		t.Helper()
		var out bytes.Buffer
		err := p.checkCommand(t.Context(), strings.Split("@reviewer staged "+args, " "), in, &out)
		if !errors.Is(err, errStagedUse) || out.Len() != 0 {
			t.Fatal("invalid wait reached the profile or produced output")
		}
	}
	for _, n := range []string{"", "0", "-1", "+1", "01", "301", "1.5", "1s", "9999999999999999999999"} {
		reject("result "+id+" --wait "+n+" --approved", stagedTrapReader{})
	}
	for _, args := range []string{
		"ask --wait 1 --approved", "match " + id + " --wait 1 --approved", "reply " + id + " --wait 1 --approved",
		"result LATEST --wait 1 --approved", "result " + id + " --wait 1", "result " + id + " --wait --approved",
		"result " + id + " --approved --wait 1", "result " + id + " --wait 1 --wait 2 --approved",
		"result " + id + " --wait 1 --approve", "result " + id + " --before 1 --approved",
	} {
		reject(args, stagedTrapReader{})
	}
	for _, body := range []string{
		`{}`, `{"files":[]}`, `{"files":["../file"]}`, `{"files":["one"],"files":["two"]}`,
		`{"files":["one"],"wait_seconds":1}`, `{"files":["one"],"text":"extra"}`,
	} {
		reject("result "+id+" --wait 1 --approved", strings.NewReader(body))
	}
	data := `{"op":"result","peer":"reviewer","question_id":"` + id + `","sha256":"` + hash(nil) + `","wait_seconds":1}`
	if _, err := parseCheckTool([]byte(data)); err == nil {
		t.Fatal("staged CLI wait leaked into MCP result")
	}
}

const stagedWaitFiles = `{"files":["sample.txt"]}`

func stagedWaitFixture(t *testing.T) (checkFixture, string) {
	t.Helper()
	newStagedRepo(t)
	stagedWrite(t, "sample.txt", "NO_EXPORT original\n")
	stagedGit(t, "add", "--", "sample.txt")
	changes, err := readStagedChanges(t.Context(), []string{"sample.txt"})
	must(t, err)
	return localChecks(t), stagedVersion(changes)
}

func stagedWaitArgs(peer, id, seconds string) []string {
	args := []string{"@" + peer, "staged", "result", id}
	if seconds != "" {
		args = append(args, "--wait", seconds)
	}
	return append(args, "--approved")
}

func TestStagedResultWaitRequiresAsker(t *testing.T) {
	f, sha := stagedWaitFixture(t)
	id := f.ask(t, "Review?", sha).Message.ID
	var out bytes.Buffer
	peer := f.a.self.Name
	args := []string{"@" + peer, "staged", "match", id, "--approved"}
	must(t, f.b.checkCommand(t.Context(), args, strings.NewReader(stagedWaitFiles), &out))
	var match stagedResult
	must(t, json.Unmarshal(out.Bytes(), &match))
	if match.State != "match" || len(match.Changes) != 1 || !strings.Contains(match.Source, "staged reply rechecks") {
		t.Fatal("reviewer did not get the selection and automatic recheck guidance")
	}
	out.Reset()
	t.Chdir(t.TempDir())
	err := f.b.checkCommand(t.Context(), stagedWaitArgs(peer, id, "1"), strings.NewReader(stagedWaitFiles), &out)
	if !errors.Is(err, errCheckQuestion) || out.Len() != 0 {
		t.Fatal("reviewer reached Git or waited on someone else's question")
	}
}

func TestStagedResultWaitForAnswer(t *testing.T) {
	for _, mode := range []string{"unchanged", "restaged"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, sha := stagedWaitFixture(t)
				ctx := t.Context()
				id := f.ask(t, "Review this?", sha).Message.ID
				other := f.ask(t, "Another question?", sha).Message.ID
				_, err := f.b.writeCheck(ctx, "@"+f.a.self.Name, "ask", "", checkInput{Text: "Incoming work?", SHA256: sha})
				must(t, err)
				deliver(t, f.y)

				var out bytes.Buffer
				command := func(seconds string) error {
					return f.a.checkCommand(ctx, stagedWaitArgs(f.b.self.Name, id, seconds), strings.NewReader(stagedWaitFiles), &out)
				}
				done := make(chan error, 1)
				go func() { done <- command("300") }()
				synctest.Wait()
				reply := checkInput{Text: "Another answer.", SHA256: sha, Verdict: "pass"}
				_, err = f.b.writeCheck(ctx, f.code, "reply", other, reply)
				must(t, err)
				deliver(t, f.y)
				_, err = f.b.queueDirect(ctx, f.a.self.Name, "", "Ordinary reply.", nil, id)
				must(t, err)
				deliver(t, f.y)
				time.Sleep(2 * time.Second)
				synctest.Wait()
				if len(done) != 0 || out.Len() != 0 {
					t.Fatal("another question, ordinary reply or unrelated verdict ended the wait")
				}
				unlock, err := f.a.tryLockOutbox()
				must(t, err)
				unlock()
				if mode == "restaged" {
					stagedWrite(t, "sample.txt", "NO_EXPORT different\n")
					stagedGit(t, "add", "--", "sample.txt")
				}
				reply.Text, reply.Verdict = "Selected answer.", "block"
				answer, err := f.b.writeCheck(ctx, f.code, "reply", id, reply)
				must(t, err)
				deliver(t, f.y)
				arrival := time.Now()
				must(t, <-done)
				if time.Since(arrival) > time.Second || strings.Contains(out.String(), "NO_EXPORT") || strings.Contains(out.String(), "sample.txt") {
					t.Fatalf("late result or local data in output after %v", time.Since(arrival))
				}
				var result stagedResult
				must(t, json.Unmarshal(out.Bytes(), &result))
				if mode == "restaged" {
					if result.State != "changed" || result.ID != id || result.Reply != answer.Message.ID || result.Text != "" || result.Source != "" {
						t.Fatal("stale selection released an answer")
					}
				} else if result.State != "block" || result.ID != answer.Message.ID || result.ReplyTo != id || result.Text != reply.Text || result.Source != stagedResultNotice {
					t.Fatal("wrong verified answer")
				}
				saved := out.String()
				for _, wait := range []string{"300", ""} {
					out.Reset()
					start := time.Now()
					must(t, command(wait))
					if time.Since(start) != 0 || out.String() != saved {
						t.Fatal("already saved answer was delayed or changed")
					}
				}
			})
		})
	}
}

func TestStagedResultWaitRevocation(t *testing.T) {
	for _, reason := range []string{"cancel", "asker", "reviewer", "identity", "question"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := localChecks(t)
				t.Chdir(t.TempDir()) // No repository. An early Git read would fail.
				id := f.ask(t, "Question?", hash(nil)).Message.ID
				t.Setenv("CODEX_THREAD_ID", "12345678-1234-5678-9012-34567890abcd")
				must(t, f.a.rememberHere(t.Context(), io.Discard))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var out bytes.Buffer
				done := make(chan error, 1)
				go func() {
					done <- f.a.checkCommand(ctx, stagedWaitArgs(f.b.self.Name, id, "300"), strings.NewReader(stagedWaitFiles), &out)
				}()
				synctest.Wait()
				want := errCheckPair
				switch reason {
				case "cancel":
					cancel()
					want = errStagedWaitCanceled
				case "asker":
					must(t, f.a.policy(f.b.self.Name, Send))
				case "reviewer":
					must(t, f.b.policy(f.a.self.Name, Blocked))
				case "identity":
					target, err := localChat(true)
					must(t, err)
					must(t, os.Remove(filepath.Join(f.a.owner, ".chat-"+target.digest()+identitySuffix+".json")))
					want = errFollowIdentity
				case "question":
					path := f.a.file("sent", id)
					var q Entry
					must(t, readJSON(path, &q))
					q.Message.Text = "Replacement?"
					data, err := json.Marshal(q.Message)
					must(t, err)
					q.Digest = hash(data)
					must(t, writeJSON(path, q))
					want = errCheckData
				}
				start := time.Now()
				if err := <-done; !errors.Is(err, want) || out.Len() != 0 || time.Since(start) > time.Second {
					t.Fatalf("wait did not stop before reading Git or returning content: %v", err)
				}
			})
		})
	}
}

func TestStagedResultWaitDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, sha := stagedWaitFixture(t)
		ctx := t.Context()
		must(t, f.a.policy(f.b.self.Name, Send))
		q, err := f.a.writeCheck(ctx, f.code, "ask", "", checkInput{Text: "Review?", SHA256: sha})
		must(t, err)
		id := q.Message.ID
		check := func(seconds, state, delivery string, elapsed time.Duration) {
			t.Helper()
			var out bytes.Buffer
			start := time.Now()
			must(t, f.a.checkCommand(ctx, stagedWaitArgs(f.b.self.Name, id, seconds), strings.NewReader(stagedWaitFiles), &out))
			var result stagedResult
			must(t, json.Unmarshal(out.Bytes(), &result))
			if time.Since(start) != elapsed || result.ID != id || result.State != state || result.Delivery != delivery ||
				result.Text != "" || result.Reply != "" || result.ReplyTo != "" || result.Source != "" || len(result.Changes) != 0 {
				t.Fatalf("unexpected wait for %s, got %s after %v", delivery, result.State, time.Since(start))
			}
		}
		check("300", "waiting", "awaiting_owner", 0)
		if !f.a.regularMessage("pending", id) || f.b.regularMessage("inbox", id) {
			t.Fatal("wait released an unapproved question")
		}
		must(t, f.a.decide(id, "approve"))
		must(t, f.b.policy(f.a.self.Name, Both))
		deliver(t, f.x)
		check("300", "waiting", "awaiting_peer", 0)
		must(t, f.b.decide(id, "approve"))
		deliver(t, f.x)
		answer, err := f.b.writeCheck(ctx, f.code, "reply", id, checkInput{Text: "Unapproved.", SHA256: sha, Verdict: "pass"})
		must(t, err)
		deliver(t, f.y)
		check("", "waiting", "delivered", 0)
		check("1", "waiting", "delivered", time.Second)
		if !f.b.regularMessage("pending", answer.Message.ID) || f.a.regularMessage("inbox", answer.Message.ID) {
			t.Fatal("wait released an unapproved answer")
		}

		lost, err := f.a.writeCheck(ctx, f.code, "ask", "", checkInput{Text: "Interrupted?", SHA256: sha})
		must(t, err)
		id = lost.Message.ID
		must(t, os.Remove(f.a.file("outbox", id)))
		check("300", "interrupted", "interrupted", 0)
		if f.a.regularMessage("outbox", id) || len(names(filepath.Join(f.a.path, "sent"))) != 2 {
			t.Fatal("wait recreated a delivery or sent a new question")
		}
	})
}
