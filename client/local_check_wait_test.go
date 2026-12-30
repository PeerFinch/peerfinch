package main

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

func TestCheckToolWaitForReviewerAcrossPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := localChecks(t)
		sha := hash([]byte("sample"))
		q, err := f.b.writeCheck(t.Context(), "@"+f.a.self.Name, "ask", "", checkInput{Text: "Review this?", SHA256: sha})
		must(t, err)
		deliver(t, f.y)
		time.Sleep(time.Millisecond)
		for i := range 21 {
			f.ask(t, fmt.Sprintf("Own question %d?", i), sha)
		}

		in := checkToolInput{Op: "status", Peer: f.b.self.Name, WaitSeconds: 5}
		started := time.Now()
		got, err := f.a.runCheckTool(t.Context(), in)
		must(t, err)
		if time.Since(started) != 0 || got.NextBefore == "" {
			t.Fatal("wait missed an incoming question beyond page one")
		}
		last, err := f.a.runCheckTool(t.Context(), checkToolInput{Op: "status", Peer: f.b.self.Name, Before: got.NextBefore})
		must(t, err)
		if last.Checks == nil || len(*last.Checks) != 2 || (*last.Checks)[1].ID != q.Message.ID || (*last.Checks)[1].Role != "reviewer" {
			t.Fatal("lost pending question when paging")
		}

		_, err = f.a.writeCheck(t.Context(), "@"+f.b.self.Name, "reply", q.Message.ID, checkInput{Text: "Looks good.", SHA256: sha, Verdict: "pass"})
		must(t, err)
		deliver(t, f.x)
		started = time.Now()
		got, err = f.a.runCheckTool(t.Context(), in)
		must(t, err)
		if elapsed := time.Since(started); elapsed != 5*time.Second || got.NextBefore == "" {
			t.Errorf("own questions ended a reviewer wait after %v", elapsed)
		}
	})
}
