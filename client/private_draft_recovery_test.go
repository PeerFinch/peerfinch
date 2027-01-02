package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrivateDraftSamePeerDistinctJobs(t *testing.T) {
	a, b, accepted := draftTestPair(t, true)
	id := accepted.TaskID
	deliverPrivateStep(t, b.Profile, a.Profile, accepted)
	draftTestOp(t, b.Profile, id, "save")
	root := privateSendTest(t, a.Profile, "wang", PrivateTaskInput{Op: "assign", Text: "Check the date."})
	deliverPrivateStep(t, a.Profile, b.Profile, root)
	g, err := b.privateChannel("@lin")
	must(t, err)
	other, err := b.acceptOn(t.Context(), g.latest.Header.ID, root.TaskID, true, nil, g)
	must(t, err)
	deliverPrivateStep(t, b.Profile, a.Profile, other)
	claim, err := b.claimOn(t.Context(), g.latest.Header.ID, root.TaskID, g)
	must(t, err)
	if !claim.Claimed {
		t.Fatal("expected second claim")
	}
	rejectPrivateDraft(t, b.Profile, root.TaskID, "open", errDraftUnavailable)
	draftTestOp(t, b.Profile, root.TaskID, "save")
	path := func(task string) string { return b.file(privateDraftDir, b.draftKey(b.state.Session, "lin", task)) }
	first, err := os.ReadFile(path(id))
	must(t, err)
	if bytes.Contains(first, []byte("Check the date.")) || bytes.Contains(first, []byte(b.thread)) ||
		bytes.Contains(first, []byte(b.state.ID)) || bytes.Contains(first, []byte("dispatch")) {
		t.Fatal("saved a brief, chat identifier or a grant")
	}
	must(t, os.WriteFile(path(root.TaskID), first, 0600))
	b.state.ID = randomID()
	b.save(t)
	for _, op := range []string{"save", "open", "resume", "forget"} {
		rejectPrivateDraft(t, b.Profile, root.TaskID, op, errDraftUnavailable)
	}
	draftTestOp(t, b.Profile, id, "resume")
	rejectPrivateDraft(t, b.Profile, root.TaskID, "resume", errDraftUnavailable)
}

func TestPrivateDraftResumeNeedsOriginalClaim(t *testing.T) {
	a, b, step := draftTestPair(t, true)
	id := step.TaskID
	deliverPrivateStep(t, b.Profile, a.Profile, step)
	g, err := b.privateChannel("lin")
	must(t, err)
	path := b.dispatchPath(g.latest.Header.ID, id)
	var original dispatchGrant
	must(t, readJSON(path, &original))
	r := draftTestOp(t, b.Profile, id, "save")
	b.state.ID = randomID()
	b.save(t)
	reject := func() {
		t.Helper()
		snapshot := taskHistoryDisk(t, b.Profile)
		rejectPrivateDraft(t, b.Profile, id, "resume", nil)
		if !maps.Equal(snapshot, taskHistoryDisk(t, b.Profile)) {
			t.Fatal("failed resume changed profile")
		}
	}
	for _, change := range []func(*dispatchGrant){
		func(x *dispatchGrant) { x.Run = randomID() },
		func(x *dispatchGrant) { x.Claimed = false },
		func(x *dispatchGrant) { x.Expires++ },
		func(x *dispatchGrant) { x.Expires = time.Now().Unix() - 1 },
		func(x *dispatchGrant) { x.Session = randomID() },
		func(x *dispatchGrant) { x.Brief = hash([]byte("different")) },
		func(x *dispatchGrant) { x.Task = randomID() },
	} {
		next := original
		change(&next)
		must(t, writeJSON(path, next))
		reject()
	}
	must(t, writeJSON(path, original))
	current := b.state
	for _, change := range []func(*alertState){
		func(x *alertState) { x.Dispatch = false },
		func(x *alertState) { x.Preview = "off" },
		func(x *alertState) { x.Names = "off" },
		func(x *alertState) { x.From = "someone" },
		func(x *alertState) { x.ID = original.Run },
		func(x *alertState) { x.Started = r.Created - 1 },
	} {
		b.state = current
		change(&b.state)
		b.save(t)
		reject()
	}
	b.state = current
	b.save(t)
	must(t, b.policy("lin", Both))
	reject()
	must(t, b.policy("lin", Free))
	must(t, os.Remove(filepath.Join(b.path, alertRequestFile)))
	reject()
	b.save(t)
	draftTestOp(t, b.Profile, id, "resume")
	b.state.ID = randomID()
	b.save(t)
	reject()
}

func TestPrivateDraftFailedBeginCannotResume(t *testing.T) {
	a, b, step := draftTestPair(t, true)
	id := step.TaskID
	deliverPrivateStep(t, b.Profile, a.Profile, step)
	draftTestOp(t, b.Profile, id, "save")
	must(t, a.policy("wang", Both))
	begin := privateSendTest(t, b.Profile, "lin", PrivateTaskInput{Op: "begin", TaskID: id, Text: "Proofread."})
	x, y := pipe(t, a.Profile, b.Profile, false)
	defer x.close()
	defer y.close()
	x.privateTasks, y.privateTasks = true, true
	deliver(t, y)
	must(t, a.decide(begin.Deliveries[0].ID, "deny"))
	deliver(t, y)
	b.state.ID = randomID()
	b.save(t)
	r := draftTestOp(t, b.Profile, id, "open")
	if r.TaskState != "accepted" || r.Next != "review_failed_post" {
		t.Fatal("missing failed begin")
	}
	rejectPrivateDraft(t, b.Profile, id, "resume", errDraftResume)
}

func TestPrivateDraftDoesNotReplaceFileDelivery(t *testing.T) {
	a, b, root := receiptOrderPair(t, false)
	id := root.TaskID
	receiptOrderStart(t, a, b, id)
	draftTestOp(t, b.Profile, id, "save")
	must(t, os.WriteFile(filepath.Join(b.path, "share", "revision.txt"), []byte("separate approved file"), 0600))
	file := handoffAuditRequire(t, b, "lin", PrivateTaskInput{Op: "deliver", Approved: true, TaskID: id,
		RequestID: randomID(), Files: []string{"revision.txt"}})
	if file.Delivery == nil || file.Delivery.State != "queued" {
		t.Fatal("missing file handoff")
	}
	// Even an interrupted handoff must send the owner to file status.
	// Opening the approved text needs no attachment or file-message read.
	must(t, os.Remove(b.file("sent", file.Delivery.ID)))
	before := taskHistoryDisk(t, b.Profile)
	r := draftTestOp(t, b.Profile, id, "open")
	if r.Next != "review_file_attempts" || r.RequestID != "" || !maps.Equal(before, taskHistoryDisk(t, b.Profile)) {
		t.Fatal("draft prompted a text-only completion or changed the handoff")
	}
	draftTestOp(t, b.Profile, id, "forget")
	rejectPrivateDraft(t, b.Profile, id, "save", errTaskFileMissing)
}

func TestPrivateDraftConcurrentDecisions(t *testing.T) {
	a, b, post := draftTestPair(t, true)
	id := post.TaskID
	deliverPrivateStep(t, b.Profile, a.Profile, post)
	parallel := func(op, one, two string, want error) {
		t.Helper()
		start := make(chan struct{})
		done := make(chan error, 2)
		for _, input := range []string{one, two} {
			go func() {
				<-start
				var out bytes.Buffer
				err := b.privateTaskCommand(t.Context(), []string{"@lin", "--draft", id, op, "--approved"}, strings.NewReader(input), &out)
				if (err == nil) != (out.Len() != 0) {
					err = errors.New("unexpected output")
				}
				done <- err
			}()
		}
		close(start)
		a, b := <-done, <-done
		if a == nil {
			a, b = b, a
		}
		if b != nil || !errors.Is(a, want) {
			t.Fatal("expected exactly one successful decision", op, a, b)
		}
	}
	other := strings.Replace(draftTestInput, "周五", "周六", 1)
	parallel("save", draftTestInput, other, errDraftConflict)
	b.state.ID = randomID()
	b.save(t)
	parallel("resume", "", "", errDraftResume)
	if len(names(filepath.Join(b.path, privateDraftDir))) != 1 || len(names(filepath.Join(b.path, "outbox"))) != 0 {
		t.Fatal("concurrent commands overwrote or sent a draft")
	}
}

// Run the real CLI entry point in independent processes with a temporary
// HOME and the simulated worker chat. No agent binary is installed.
func TestPrivateDraftCLI(t *testing.T) {
	if len(os.Args) >= 4 && os.Args[2] == "--" && os.Args[3] == "as" && os.Getenv("PF_TEST_PRIVATE_DRAFT_CLI") == "1" {
		os.Args = append([]string{os.Args[0]}, os.Args[3:]...)
		main()
		os.Exit(0)
	}
	a, b, step := draftTestPair(t, true)
	id := step.TaskID
	exe, err := os.Executable()
	must(t, err)
	call := func(op, expect string, approved bool) {
		t.Helper()
		args := []string{"-test.run=^TestPrivateDraftCLI$", "--", "as", "wang", "task", "@lin", "--draft", id, op}
		if op == "list" {
			args = append(args[:5], "--draft", "list")
		}
		if approved {
			args = append(args, "--approved")
		}
		cmd := exec.CommandContext(t.Context(), exe, args...)
		cmd.Env = append(os.Environ(), "PF_TEST_PRIVATE_DRAFT_CLI=1")
		if op == "save" {
			cmd.Stdin = strings.NewReader(draftTestInput)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if strings.Contains(stderr.String(), "周五") || op != "open" && strings.Contains(stdout.String(), "南门") {
			t.Fatal("unexpected draft output")
		}
		if expect == "" {
			if err == nil || stderr.Len() == 0 || stdout.Len() != 0 {
				t.Fatal("unapproved operation succeeded", op)
			}
			return
		}
		if err != nil {
			t.Fatalf("%s failed in child process: %v %s", op, err, stderr.String())
		}
		if op == "list" {
			var v privateDraftList
			must(t, json.Unmarshal(stdout.Bytes(), &v))
			if v.State != expect || v.Drafts == nil || v.State == "found" && (len(v.Drafts) != 1 || v.Drafts[0].TaskID != id) {
				t.Fatal("bad list in fresh process")
			}
			return
		}
		var r privateDraftResult
		must(t, json.Unmarshal(stdout.Bytes(), &r))
		if r.State != expect || r.Peer != "lin" || r.TaskID != id || r.Source == "" || (r.Text != "") != (op == "open") {
			t.Fatal("bad process result")
		}
	}
	call("list", "", false)
	call("list", "empty", true)
	call("save", "", false)
	call("save", "saved", true)
	b.state.ID = randomID()
	b.save(t)
	call("list", "found", true)
	call("open", "", false)
	call("open", "open", true)
	call("resume", "", true)
	deliverPrivateStep(t, b.Profile, a.Profile, step)
	call("resume", "", false)
	call("resume", "resumed", true)
	call("forget", "", false)
	call("forget", "forgotten", true)
	call("list", "empty", true)
	call("open", "", true)
}
