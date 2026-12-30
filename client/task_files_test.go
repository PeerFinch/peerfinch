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
	"time"
)

func approvedBrief(pair handoffAuditPair) PrivateTaskInput {
	return PrivateTaskInput{Op: "deliver", TaskID: pair.task, RequestID: randomID(), Files: []string{"brief.md"}, Approved: true}
}

func TestPrivateFileExactInput(t *testing.T) {
	pair := handoffAuditStart(t)
	w := pair.worker
	in := approvedBrief(pair)
	g, err := w.privateChannel("wang")
	must(t, err)
	payload, err := json.Marshal(in)
	must(t, err)
	valid := string(payload)
	edit := func(a, b string) string {
		t.Helper()
		if !strings.Contains(valid, a) {
			t.Fatal("no target", a)
		}
		return strings.Replace(valid, a, b, 1)
	}
	cases := []string{
		valid + "{}", valid + " true", valid[:len(valid)-1], strings.Repeat(" ", MaxText*6+4097) + valid,
		edit(`"approved":true`, `"approved":false,"approved":true`),
		edit(`"approved":true`, `"Approved":true`),
		edit(`"approved":true`, `"approved":null`),
		edit(`"approved":true`, `"approved":"true"`),
		edit(`"brief.md"`, `null`), edit(`"brief.md"`, `"brief.md","brief.md"`),
		edit(`"brief.md"`, `"sub/brief.md"`), edit(`"brief.md"`, `"../brief.md"`),
		edit(`"brief.md"`, `"x\u202E.md"`), edit(`"brief.md"`, `"D:\\brief.md"`),
		edit(in.TaskID, ""), edit(in.TaskID, randomID()), edit(in.RequestID, ""), edit(in.RequestID, "NOT_AN_ID"),
	}
	for _, extra := range []string{`"here":false`, `"delivery_id":""`, `"policy":"free"`, `"text":""`, `"op":"deliver"`, `"evidence":""`, `"peer":"wang"`} {
		cases = append(cases, valid[:len(valid)-1]+","+extra+"}")
	}
	for _, op := range []string{"list", "status", "claim", "stop", "verify", "assign", "cancel", "complete"} {
		cases = append(cases, edit(`"deliver"`, `"`+op+`"`))
	}
	for i, s := range cases {
		var buf bytes.Buffer
		if w.privateTaskCommand(t.Context(), []string{"@wang"}, strings.NewReader(s), &buf) == nil || buf.Len() != 0 {
			t.Fatal("accepted ambiguous input", i)
		}
	}
	if held, err := w.fileReservation(g, in.RequestID); err != nil || held != "" || len(names(filepath.Join(w.path, "outbox"))) != 0 {
		t.Fatal("invalid input staged a file")
	}
	// A valid command can still use the same request after every failure.
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var out bytes.Buffer
	must(t, w.privateTaskCommand(ctx, []string{"@wang"}, bytes.NewReader(payload), &out))
	var result taskFileResult
	must(t, json.Unmarshal(out.Bytes(), &result))
	if result.Reused || result.Delivery == nil || result.Delivery.State != "queued" || result.TaskID != in.TaskID || result.Delivery.Files[0].Name != "brief.md" || strings.Contains(out.String(), w.path) {
		t.Fatal("bad receipt")
	}
}

func TestPrivateFileClaimAndStorage(t *testing.T) {
	pair := handoffAuditStart(t)
	w := pair.worker
	in := approvedBrief(pair)
	g, err := w.privateChannel("wang")
	must(t, err)
	grantPath := w.dispatchPath(g.latest.Header.ID, in.TaskID)
	var orig dispatchGrant
	must(t, readJSON(grantPath, &orig))
	refuse := func(in PrivateTaskInput) {
		t.Helper()
		if _, err := w.privateTaskAction(t.Context(), "wang", in); err == nil {
			t.Fatal("unexpected permission")
		}
		if id, err := w.fileReservation(g, in.RequestID); err != nil || id != "" || len(names(filepath.Join(w.path, "outbox"))) != 0 {
			t.Fatal("file leaked after refusal")
		}
	}
	for _, change := range []func(*dispatchGrant){
		func(g *dispatchGrant) { g.Expires = time.Now().Unix() - 1 },
		func(g *dispatchGrant) { g.Claimed = false },
		func(g *dispatchGrant) { g.Brief = hash([]byte("other task")) },
		func(g *dispatchGrant) { g.Peer = "another" },
		func(g *dispatchGrant) { g.Session = randomID() },
	} {
		grant := orig
		change(&grant)
		must(t, writeJSON(grantPath, grant))
		refuse(in)
	}
	must(t, writeJSON(grantPath, orig))
	must(t, w.policy("wang", Both))
	refuse(in)
	must(t, w.policy("wang", Free))
	link := filepath.Join(w.path, "share", "reference")
	if os.Symlink(filepath.Join(w.path, "share", "brief.md"), link) == nil {
		bad := in
		bad.Files = []string{"reference"}
		refuse(bad)
	}
	must(t, os.Truncate(filepath.Join(w.path, "share", "brief.md"), MaxFileBytes+7))
	refuse(in)
	setSpace(t, w.Profile, 1)
	r, used, err := w.stageTaskFiles(t.Context(), g, in)
	must(t, err)
	if used || len(r.Files) != 1 || r.Files[0].Size != MaxFileBytes+7 {
		t.Fatal("streaming handoff", r)
	}
	must(t, os.Remove(filepath.Join(w.path, "share", "brief.md")))
	again, reused, err := w.stageTaskFiles(t.Context(), g, in)
	must(t, err)
	if !reused || r.ID != again.ID || r.Files[0] != again.Files[0] || len(names(filepath.Join(w.path, "outbox"))) != 1 {
		t.Fatal("failed to reuse streamed snapshot")
	}
}

func TestPrivateFileConcurrentRetries(t *testing.T) {
	pair := handoffAuditStart(t)
	w := pair.worker
	g, err := w.privateChannel("wang")
	must(t, err)
	in := approvedBrief(pair)
	type outcome struct {
		v   any
		err error
	}
	const count = 8
	results := make(chan outcome, count)
	start := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for range count {
		go func() {
			<-start
			r, err := w.privateTaskAction(ctx, "wang", in)
			results <- outcome{r, err}
		}()
	}
	close(start)
	var id string
	newCount := 0
	for range count {
		res := <-results
		must(t, res.err)
		r := res.v.(taskFileResult)
		if !r.Reused {
			newCount++
		}
		if id != "" && id != r.Delivery.ID {
			t.Fatal("different IDs for one request")
		}
		id = r.Delivery.ID
	}
	held, err := w.fileReservation(g, in.RequestID)
	must(t, err)
	if newCount != 1 || held != id || len(names(filepath.Join(w.path, "outbox"))) != 1 {
		t.Fatal("repeated handoff", newCount, held, id)
	}
}

func TestPrivateFileReservationNeverResends(t *testing.T) {
	pair := handoffAuditStart(t)
	w := pair.worker
	g, err := w.privateChannel("wang")
	must(t, err)
	in := approvedBrief(pair)
	path := w.fileReservationPath(g, in.RequestID, in.TaskID)
	for _, held := range []string{"", randomID(), "../other"} {
		must(t, writeJSON(path, held))
		if _, err := w.privateTaskAction(t.Context(), "wang", in); !errors.Is(err, errTaskFileRetry) {
			t.Fatal("missing or malformed record", err)
		}
	}
	if len(names(filepath.Join(w.path, "outbox"))) != 0 {
		t.Fatal("restaged a reserved file")
	}
	must(t, os.Remove(path))
	must(t, w.privateTaskCommand(t.Context(), []string{"wang"}, strings.NewReader(`{"op":"stop","task_id":"`+pair.task+`"}`), io.Discard))
	if _, err := w.privateTaskAction(t.Context(), "wang", in); !errors.Is(err, errTaskPermission) {
		t.Fatal("stop left permission", err)
	}
}

func TestPrivateFileExactSenderFilter(t *testing.T) {
	leader, w, post := privateChats(t)
	w.enter(t)
	g, err := w.privateChannel("lead")
	must(t, err)
	id := post.TaskID
	s, err := w.checkedPrivateTask(t.Context(), g, id)
	must(t, err)
	pin := hash(leader.card().Key)
	for _, f := range []struct{ sender, pin string }{{"lead", ""}, {"", pin}, {"worker", hash(w.card().Key)}, {"lead", hash(w.card().Key)}, {"other", pin}} {
		w.state.From, w.state.Pin = f.sender, f.pin
		w.save(t)
		if _, ok := w.taskChat(g, s); ok {
			t.Fatal("unexpected task access", f)
		}
	}
	w.state.From, w.state.Pin = "lead", pin
	w.save(t)
	r, err := w.acceptOn(t.Context(), g.latest.Header.ID, id, true, nil, g)
	must(t, err)
	if r.Launch != "here" {
		t.Fatal("sender-specific private assignment blocked", r)
	}
	claim, err := w.claimOn(t.Context(), g.latest.Header.ID, id, g)
	must(t, err)
	if !claim.Claimed {
		t.Fatal("not claimed")
	}
	deliverPrivateStep(t, w.Profile, leader.Profile, r)
	privateSendTest(t, w.Profile, "lead", PrivateTaskInput{Op: "begin", TaskID: id, Text: "Starting"})
	must(t, os.WriteFile(filepath.Join(w.path, "share", "check.txt"), []byte("inspection"), 0600))
	in := PrivateTaskInput{Op: "deliver", TaskID: id, Files: []string{"check.txt"}, Approved: true, RequestID: randomID()}
	w.state.Pin = hash(w.card().Key)
	w.save(t)
	if _, err := w.privateTaskAction(t.Context(), "lead", in); !errors.Is(err, errTaskPermission) {
		t.Fatal("wrong filter can deliver", err)
	}
	w.state.Pin = pin
	w.save(t)
	sent, used, err := w.stageTaskFiles(t.Context(), g, in)
	must(t, err)
	if used || sent.Files[0].Name != "check.txt" {
		t.Fatal("wrong document")
	}
}

func TestPrivateFileCLILookup(t *testing.T) {
	_, w, post := privateChats(t)
	w.enter(t)
	cmd := func(args ...string) (History, error) {
		var out bytes.Buffer
		var h History
		err := w.liveProfileCommand(t.Context(), args, strings.NewReader(""), &out)
		if err != nil {
			if out.Len() > 0 {
				t.Fatal("failed lookup returned data")
			}
			return h, err
		}
		return h, json.Unmarshal(out.Bytes(), &h)
	}
	h, err := cmd("history", "@lead", "--tasks")
	must(t, err)
	if h.Tasks == nil || len(*h.Tasks) != 1 || (*h.Tasks)[0].TaskID != post.TaskID || h.Task != nil || len(h.Messages) != 0 {
		t.Fatal(h)
	}
	h, err = cmd("history", "lead", "--task", post.TaskID)
	must(t, err)
	if h.Tasks != nil || h.Task == nil || h.Task.Text != "Verify our private totals" || h.Task.Delivery != nil || len(h.Messages) != 0 {
		t.Fatal(h)
	}
	for _, args := range [][]string{
		{"history", "lead", "--task"}, {"history", "lead", "--tasks", ""}, {"history", "lead", "--task", ""},
		{"history", "lead", "--task", post.TaskID, "x"}, {"history", "lead", "--tasks", randomID()},
		{"history", "lead", "--tasks", post.TaskID, ""}, {"inbox", "lead", "--tasks"}, {"inbox", "lead", "--task", post.TaskID},
	} {
		if _, err := cmd(args...); err == nil {
			t.Fatal("bad filters accepted", args)
		}
	}
}

func TestPrivateFileAlertsDescribeWork(t *testing.T) {
	pair := handoffAuditStart(t)
	leader, w := pair.leader, pair.worker
	_, complete := handoffAuditInputs(t, pair)
	x, _ := handoffAuditLink(t, pair, false)
	deliver(t, x)
	leader.enter(t)
	file := GroupChange{Deliveries: []GroupDelivery{{To: "wang", ID: complete.DeliveryID}}}
	page := leader.read(t, file)
	if len(page.Messages) != 1 || len(page.PrivateOffers)+len(page.PrivateExecutions) != 0 {
		t.Fatal("not a plain file notification", page)
	}
	a := page.Messages[0]
	if a.From != "lin" || a.DisplayName == "" || a.TaskFile == nil || a.TaskFile.TaskID != pair.task || len(a.Filenames) != 1 || a.Filenames[0] != "brief.md" ||
		a.Text != "" || a.ReplyRef != "" || a.ReplyPolicy != "" || a.PrivateTask != nil || a.Group != nil {
		t.Fatal("unexpected file cue", a)
	}
	hidden, _, err := leader.previewPage(alertOptions{Names: "off", Preview: "text", Mode: "on"}, []string{complete.DeliveryID}, true)
	must(t, err)
	if len(hidden.Messages) != 1 || hidden.Messages[0].Text != "" || hidden.Messages[0].From != "" || hidden.Messages[0].TaskFile != nil {
		t.Fatal("anonymous alert identified the job", hidden)
	}
	result := handoffAuditRequire(t, w, "@wang", complete)
	deliver(t, x)
	page = leader.read(t, GroupChange{Deliveries: result.Deliveries})
	if len(page.Messages) != 1 || page.Messages[0].PrivateTask == nil || page.Messages[0].PrivateTask.Evidence != complete.Evidence || page.Messages[0].Text != complete.Text {
		t.Fatal("incorrect completion evidence", page)
	}
	for _, p := range []struct{ self, other *taskTestChat }{{leader, w}, {w, leader}} {
		p.self.enter(t)
		status := privateStatusTest(t, p.self.Profile, p.other.self.Name, pair.task)
		if status.Evidence != complete.Evidence || status.Summary.Task.Evidence != complete.Evidence || status.Delivery.ID != complete.DeliveryID {
			t.Fatal("human evidence lost")
		}
		data, err := json.Marshal(status)
		must(t, err)
		if bytes.Contains(data, []byte(deliveryMarker)) {
			t.Fatal("file protocol exposed to owner")
		}
	}
	for _, s := range []string{"The PeerFinch delivery was checked.", deliveryMarker + "test", "Note\n" + deliveryMarker + randomID() + " short"} {
		if previewEvidence(s) != s {
			t.Fatal("a note was edited", s)
		}
	}
}

func TestPrivateFileResumeAfterListenerRestart(t *testing.T) {
	pair := handoffAuditStart(t)
	w := pair.worker
	_, complete := handoffAuditInputs(t, pair)
	x, _ := handoffAuditLink(t, pair, false)
	deliver(t, x)
	g, err := w.privateChannel("wang")
	must(t, err)
	grantPath := w.dispatchPath(g.latest.Header.ID, pair.task)
	var old dispatchGrant
	must(t, readJSON(grantPath, &old))
	state := w.state
	w.state.ID = randomID()
	w.save(t)
	v := privateStatusTest(t, w.Profile, "wang", pair.task)
	if !v.CanResume || v.Allowed || len(v.FileAttempts) != 1 || v.FileAttempts[0].ID != complete.DeliveryID || v.FileAttempts[0].State != "delivered" {
		t.Fatal("missing recovery", v)
	}
	in := PrivateTaskInput{Op: "resume", TaskID: pair.task, Approved: true}
	refuse := func(in PrivateTaskInput) {
		t.Helper()
		if _, err := w.privateTaskAction(t.Context(), "wang", in); err == nil {
			t.Fatal("unexpected recovery", in.Op)
		}
	}
	refuse(complete)
	refuse(PrivateTaskInput{Op: "resume", TaskID: pair.task})
	other := in
	other.DeliveryID = complete.DeliveryID
	refuse(other)
	for _, args := range []string{`"files":[]`, `"request_id":""`, `"here":false`, `"approved":false`} {
		data := `{"op":"resume","task_id":"` + pair.task + `","approved":true,` + args + `}`
		if err := w.privateTaskCommand(t.Context(), []string{"wang"}, strings.NewReader(data), io.Discard); err == nil {
			t.Fatal("extra or duplicate field", args)
		}
	}
	pair.leader.enter(t)
	refuse(in)
	w.enter(t)
	for _, change := range []func(*dispatchGrant){
		func(g *dispatchGrant) { g.Session = randomID() }, func(g *dispatchGrant) { g.Claimed = false },
		func(g *dispatchGrant) { g.Expires = time.Now().Unix() - 1 }, func(g *dispatchGrant) { g.Run = "" },
		func(g *dispatchGrant) { g.Roster = randomID() }, func(g *dispatchGrant) { g.Brief = hash([]byte("replaced")) },
	} {
		invalid := old
		change(&invalid)
		must(t, writeJSON(grantPath, invalid))
		refuse(in)
	}
	must(t, writeJSON(grantPath, old))
	raw, err := json.Marshal(in)
	must(t, err)
	var out bytes.Buffer
	must(t, w.privateTaskCommand(t.Context(), []string{"@wang"}, bytes.NewReader(raw), &out))
	if !strings.Contains(out.String(), `"resumed":true`) {
		t.Fatal("resume", out.String())
	}
	var now dispatchGrant
	must(t, readJSON(grantPath, &now))
	if old.Run != state.ID {
		t.Fatal("invalid fixture")
	}
	old.Run = w.state.ID
	if now != old || len(names(filepath.Join(w.path, "outbox"))) != 0 {
		t.Fatal("replayed work or altered the original permission")
	}
	refuse(in)
	refuse(PrivateTaskInput{Op: "claim", TaskID: pair.task})
	v = privateStatusTest(t, w.Profile, "wang", pair.task)
	if v.CanResume || !v.Allowed {
		t.Fatal("resume state", v)
	}
	posted := handoffAuditRequire(t, w, "wang", complete)
	if len(posted.Deliveries) != 1 {
		t.Fatal("lost handoff")
	}
	deliver(t, x)
	pair.leader.enter(t)
	done := privateStatusTest(t, pair.leader.Profile, "lin", pair.task)
	if done.State != "completed" || done.Delivery == nil || done.Delivery.ID != complete.DeliveryID || done.Evidence != complete.Evidence {
		t.Fatal("missing completion", done)
	}
	w.enter(t)
	w.state.ID = randomID()
	w.save(t)
	refuse(in)
}

func TestPrivateFileResumeRequiresExistingGrant(t *testing.T) {
	pair := handoffAuditStart(t)
	w := pair.worker
	w.state.ID = randomID()
	w.save(t)
	_, err := w.privateTaskAction(t.Context(), "wang", PrivateTaskInput{Op: "stop", TaskID: pair.task})
	must(t, err)
	if s := privateStatusTest(t, w.Profile, "wang", pair.task); s.CanResume || s.Allowed {
		t.Fatal("restore a stopped task", s)
	}
	if _, err := w.privateTaskAction(t.Context(), "wang", PrivateTaskInput{Op: "resume", TaskID: pair.task, Approved: true}); err == nil {
		t.Fatal("re-created approval")
	}
}
