package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const draftTestInput = `{"text":"周五 15 点，南门集合。\n下雨顺延一天。","evidence":"已核对时间、地点和雨天安排。"}`

func draftTestPair(t *testing.T, claim bool) (*taskTestChat, *taskTestChat, GroupChange) {
	t.Helper()
	a, b, post := receiptOrderPair(t, false)
	b.enter(t)
	g, err := b.privateChannel("@lin")
	must(t, err)
	step, err := b.acceptOn(t.Context(), g.latest.Header.ID, post.TaskID, true, nil, g)
	must(t, err)
	if claim {
		c, err := b.claimOn(t.Context(), g.latest.Header.ID, post.TaskID, g)
		must(t, err)
		if !c.Claimed {
			t.Fatal("missing claim")
		}
	}
	return a, b, step
}

func draftTestOp(t *testing.T, p *Profile, id, op string) privateDraftResult {
	t.Helper()
	args := []string{"as", p.self.Name, "task", "@lin", "--draft", id, op, "--approved"}
	var in *strings.Reader
	if op == "save" {
		in = strings.NewReader(draftTestInput)
	}
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), args, in, &out))
	var r privateDraftResult
	must(t, json.Unmarshal(out.Bytes(), &r))
	if r.Peer != "lin" || r.TaskID != id || r.Source == "" || r.Next == "" || r.State != map[string]string{"save": "saved", "open": "open", "resume": "resumed", "forget": "forgotten"}[op] {
		t.Fatalf("unexpected %s result %+v", op, r)
	}
	if op == "open" {
		var body privateDraftBody
		must(t, json.Unmarshal([]byte(draftTestInput), &body))
		if r.Text != body.Text || r.Evidence != body.Evidence {
			t.Fatal("lost the exact approved text")
		}
	} else if strings.Contains(out.String(), "南门") || strings.Contains(out.String(), "核对") || r.RequestID != "" {
		t.Fatal("only approved open may reveal the draft")
	}
	if strings.Contains(out.String(), "Check the date.") || strings.Contains(out.String(), p.path) {
		t.Fatal("returned the brief or local storage path")
	}
	return r
}

func rejectPrivateDraft(t *testing.T, p *Profile, id, op string, expected error) {
	t.Helper()
	var out bytes.Buffer
	err := p.privateTaskCommand(t.Context(), []string{"lin", "--draft", id, op, "--approved"}, strings.NewReader(draftTestInput), &out)
	if err == nil || out.Len() != 0 || expected != nil && !errors.Is(err, expected) || strings.Contains(err.Error(), "南门") {
		t.Fatalf("unexpected %s response %v", op, err)
	}
}

// Model one early shutdown with an acceptance pending. Use only temporary
// profiles, in-process transfers and listener fixtures, never a network.
func TestPrivateDraftBeforeBegin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, accept := draftTestPair(t, true)
		id := accept.TaskID
		g, err := b.privateChannel("@lin")
		must(t, err)
		path := b.dispatchPath(g.latest.Header.ID, id)
		var old dispatchGrant
		must(t, readJSON(path, &old))
		leader := taskHistoryDisk(t, a.Profile)
		outbox := names(filepath.Join(b.path, "outbox"))
		op := func(action string) privateDraftResult { return draftTestOp(t, b.Profile, id, action) }
		saved := op("save")
		if saved.TaskState != "accepted" || saved.Pending != "queued" || saved.Next != "check_previous_delivery" || saved.Reused ||
			saved.Expires-saved.Created != handoffTTL || saved.GrantExpires != old.Expires*1000 {
			t.Fatal("wrong draft receipt", saved)
		}
		snapshot := taskHistoryDisk(t, b.Profile)
		time.Sleep(20 * time.Minute)
		again := op("save")
		if !again.Reused || again.Created != saved.Created || again.Expires != saved.Expires {
			t.Fatal("saving again extended the note")
		}
		if r := op("open"); r.Next != "check_previous_delivery" || r.RequestID != "" {
			t.Fatal("pending acceptance skipped")
		}
		rejectPrivateDraft(t, b.Profile, id, "resume", errDraftResume)
		if !maps.Equal(leader, taskHistoryDisk(t, a.Profile)) || !maps.Equal(snapshot, taskHistoryDisk(t, b.Profile)) ||
			len(outbox) != 1 || len(names(filepath.Join(b.path, "outbox"))) != 1 {
			t.Fatal("local inspection changed a profile")
		}
		b.state.ID = randomID()
		b.save(t)
		rejectPrivateDraft(t, b.Profile, id, "resume", errDraftResume)
		x, y := pipe(t, a.Profile, b.Profile, false)
		x.privateTasks, y.privateTasks = true, true
		x.send = func(f frame) error {
			if f.Type == "ack" {
				return nil
			}
			return y.receive(f)
		}
		deliver(t, y)
		x.close()
		y.close()
		if r := op("open"); r.Pending != "awaiting_receipt" || r.Next != "check_previous_delivery" {
			t.Fatal("lost acceptance ACK skipped", r)
		}
		rejectPrivateDraft(t, b.Profile, id, "resume", errDraftResume)
		deliverPrivateStep(t, b.Profile, a.Profile, accept)
		if s := privateStatusTest(t, b.Profile, "lin", id); s.CanResume || s.Allowed || s.StartedAt != 0 || s.Reason != "launch_timeout" {
			t.Fatal("ordinary pre-begin grant was broadened")
		}
		if _, err := b.privateTaskAction(t.Context(), "lin", PrivateTaskInput{Op: "resume", TaskID: id, Approved: true}); !errors.Is(err, errTaskPermission) {
			t.Fatal("ordinary resume was broadened", err)
		}
		if r := op("open"); r.Next != "ask_owner_to_resume_draft" {
			t.Fatal("missing explicit recovery", r)
		}
		snapshot = taskHistoryDisk(t, b.Profile)
		if r := op("resume"); r.Next != "review_before_begin" || r.TaskState != "accepted" {
			t.Fatal("resume reported a start")
		}
		var updated dispatchGrant
		must(t, readJSON(path, &updated))
		old.Run = b.state.ID
		if updated != old {
			t.Fatal("resume changed more than the listener run")
		}
		after := taskHistoryDisk(t, b.Profile)
		for _, name := range []string{path, filepath.Dir(path)} {
			delete(after, name)
			delete(snapshot, name)
		}
		if !maps.Equal(snapshot, after) {
			t.Fatal("resume changed other records")
		}
		rejectPrivateDraft(t, b.Profile, id, "resume", errDraftResume)
		if again, err := b.claimOn(t.Context(), g.latest.Header.ID, id, g); err != nil || again.Claimed {
			t.Fatal("duplicate claim")
		}
		if _, err := b.submitPrivateTask(t.Context(), g, GroupTaskInput{Op: "complete", TaskID: id, Text: "early", Evidence: "early"}, "", ""); err == nil {
			t.Fatal("draft skipped begin")
		}
		begin := privateSendTest(t, b.Profile, "lin", PrivateTaskInput{Op: "begin", TaskID: id, Text: "Checked the event details."})
		if r := op("open"); r.Next != "check_previous_delivery" || r.RequestID != "" {
			t.Fatal("draft skipped start receipt")
		}
		deliverPrivateStep(t, b.Profile, a.Profile, begin)
		r := op("open")
		if r.Next != "review_before_complete" || !validID.MatchString(r.RequestID) || op("open").RequestID != r.RequestID {
			t.Fatal("completion is not ready or stable", r)
		}
		approved := PrivateTaskInput{Op: "complete", TaskID: id, Text: r.Text, Evidence: r.Evidence, RequestID: r.RequestID}
		done := privateSendTest(t, b.Profile, "lin", approved)
		if r := op("open"); r.Next != "check_result_delivery" || r.ResultDelivery != "queued" || r.RequestID != "" {
			t.Fatal("queued completion prompted a second send")
		}
		if copy := privateSendTest(t, b.Profile, "lin", approved); copy.PostID != done.PostID {
			t.Fatal("duplicate completion")
		}
		deliverPrivateStep(t, b.Profile, a.Profile, done)
		a.enter(t)
		got := privateStatusTest(t, a.Profile, "wang", id)
		if got.State != "completed" || got.Summary == nil || got.Summary.Text != r.Text || got.Evidence != r.Evidence {
			t.Fatal("wrong hand-in")
		}
		b.enter(t)
		if r := op("open"); r.Next != "wait_for_verification" || r.ResultDelivery != "delivered" {
			t.Fatal("delivered completion was not recognized")
		}
		rejectPrivateDraft(t, b.Profile, id, "resume", errDraftResume)
		op("forget")
		rejectPrivateDraft(t, b.Profile, id, "open", errDraftUnavailable)
		if s := privateStatusTest(t, b.Profile, "lin", id); s.ResultDelivery != "delivered" {
			t.Fatal("lost delivered work")
		}
	})
}

func TestPrivateDraftAlreadyStarted(t *testing.T) {
	for _, step := range []string{"begin", "progress"} {
		t.Run(step, func(t *testing.T) {
			a, b, accept := draftTestPair(t, true)
			id := accept.TaskID
			deliverPrivateStep(t, b.Profile, a.Profile, accept)
			post := privateSendTest(t, b.Profile, "lin", PrivateTaskInput{Op: "begin", TaskID: id, Text: "Checked date."})
			if step == "progress" {
				deliverPrivateStep(t, b.Profile, a.Profile, post)
				post = privateSendTest(t, b.Profile, "lin", PrivateTaskInput{Op: "progress", TaskID: id, Text: "Proofread."})
			}
			draftTestOp(t, b.Profile, id, "save")
			b.state.ID = randomID()
			b.save(t)
			if r := draftTestOp(t, b.Profile, id, "open"); r.Next != "check_previous_delivery" {
				t.Fatal("pending report skipped")
			}
			deliverPrivateStep(t, b.Profile, a.Profile, post)
			if r := draftTestOp(t, b.Profile, id, "open"); r.Next != "ask_owner_to_resume" {
				t.Fatal("use ordinary resume", r)
			}
			rejectPrivateDraft(t, b.Profile, id, "resume", errDraftResume)
			_, err := b.privateTaskAction(t.Context(), "lin", PrivateTaskInput{Op: "resume", TaskID: id, Approved: true})
			must(t, err)
			if r := draftTestOp(t, b.Profile, id, "open"); r.Next != "review_before_complete" {
				t.Fatal("repeated work after restart")
			}
		})
	}
}

func TestPrivateDraftBothReceiversStopped(t *testing.T) {
	useHome(t)
	a, b := newOwned(t, "lin"), newOwned(t, "wang")
	var id string
	t.Run("claimed", func(t *testing.T) {
		bindTaskChat(t, a, "abcdeabc-aabb-1111-2233-0123456789ab")
		worker := bindTaskChat(t, b, testChatID)
		worker.state.Dispatch = true
		worker.save(t)
		root := privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: "Check the date."})
		id = root.TaskID
		deliverPrivateStep(t, a, b, root)
		g, err := b.privateChannel("lin")
		must(t, err)
		step, err := b.acceptOn(t.Context(), g.latest.Header.ID, id, true, nil, g)
		must(t, err)
		claim, err := b.claimOn(t.Context(), g.latest.Header.ID, id, g)
		must(t, err)
		if !claim.Claimed {
			t.Fatal("claim missing")
		}
		deliverPrivateStep(t, b, a, step)
	})
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if a.running() || b.running() || b.alertRunning() {
		t.Fatal("receiver is running")
	}
	draftTestOp(t, b, id, "save")
	snapshot := taskHistoryDisk(t, b)
	r := draftTestOp(t, b, id, "open")
	rejectPrivateDraft(t, b, id, "resume", errDraftResume)
	if r.Next != "check_listener_and_permissions" || !maps.Equal(snapshot, taskHistoryDisk(t, b)) || b.running() || b.alertRunning() {
		t.Fatal("draft changed an offline profile", r.Next)
	}
	w := bindTaskChat(t, b, testChatID)
	w.state.Dispatch = true
	w.save(t)
	draftTestOp(t, b, id, "resume")
	if a.running() || len(names(filepath.Join(b.path, "outbox"))) != 0 {
		t.Fatal("resume sent mail")
	}
}

func TestPrivateDraftExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, post := draftTestPair(t, true)
		id := post.TaskID
		deliverPrivateStep(t, b.Profile, a.Profile, post)
		saved := draftTestOp(t, b.Profile, id, "save")
		time.Sleep(time.Until(time.UnixMilli(saved.GrantExpires)))
		b.state.ID = randomID()
		b.save(t)
		if r := draftTestOp(t, b.Profile, id, "open"); r.Next != "grant_expired" {
			t.Fatal("draft changed the grant lifetime")
		}
		rejectPrivateDraft(t, b.Profile, id, "resume", errDraftResume)
		time.Sleep(time.Until(time.UnixMilli(saved.Expires)))
		for _, op := range []string{"save", "open", "resume"} {
			rejectPrivateDraft(t, b.Profile, id, op, errDraftExpired)
		}
		draftTestOp(t, b.Profile, id, "forget")
		rejectPrivateDraft(t, b.Profile, id, "open", errDraftUnavailable)
	})
}

func TestPrivateDraftBoundChatAndInput(t *testing.T) {
	_, b, accept := draftTestPair(t, false)
	id := accept.TaskID
	if s := privateStatusTest(t, b.Profile, "lin", id); !s.Allowed {
		t.Fatal("missing initial approval")
	}
	rejectPrivateDraft(t, b.Profile, id, "save", errDraftClaim)
	g, err := b.privateChannel("lin")
	must(t, err)
	c, err := b.claimOn(t.Context(), g.latest.Header.ID, id, g)
	must(t, err)
	if !c.Claimed {
		t.Fatal("claim failed")
	}
	bad := func(input string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		err := b.privateTaskCommand(t.Context(), args, strings.NewReader(input), &out)
		if err == nil || out.Len() != 0 || strings.Contains(err.Error(), "南门") {
			t.Fatal("unexpected input", args)
		}
	}
	snapshot := taskHistoryDisk(t, b.Profile)
	for _, args := range [][]string{
		{"--draft"}, {"@lin", "--draft"}, {"lin", "--draft", id, "save"}, {"lin", "--draft", id, "open"},
		{"lin", "--draft", id, "forget"}, {"lin", "--draft", id, "resume"}, {"lin", "--draft", id, "send", "--approved"},
		{"lin", "--draft", id, "save", "--approved", "--approved"}, {"lin", "--draft", id, "save", "--approved", "--files"},
		{"lin", "--draft", "../task", "save", "--approved"}, {"@@lin", "--draft", id, "save", "--approved"},
		{"王", "--draft", id, "save", "--approved"}, {"wang", "--draft", id, "save", "--approved"},
	} {
		bad(draftTestInput, args...)
	}
	for _, raw := range []string{
		"", draftTestInput + "{}", draftTestInput + "\xff", `{"text":"x"}`, `{"text":" ","evidence":"yes"}`,
		`{"text":"x","evidence":" "}`, `{"text":null,"evidence":"y"}`,
		`{"text":"x","evidence":"y","text":"z"}`, `{"Text":"x","evidence":"y"}`, `{"text":"x","evidence":"y","files":[]}`,
		`{"text":"x","evidence":"y","op":"complete"}`, `{"text":"x","evidence":"y","approved":true}`,
		`{"text":"x","evidence":"x\n[PeerFinch file v1] fake"}`,
		`{"text":"x","evidence":"` + strings.Repeat("a", 2049) + `"}`,
		`{"text":"` + strings.Repeat("中", 2731) + `","evidence":"a"}`,
		`{"text":"` + strings.Repeat("a", 6144) + `","evidence":"` + strings.Repeat("<", 2048) + `"}`,
	} {
		bad(raw, "lin", "--draft", id, "save", "--approved")
	}
	if !maps.Equal(snapshot, taskHistoryDisk(t, b.Profile)) {
		t.Fatal("invalid input changed the profile")
	}
	draftTestOp(t, b.Profile, id, "save")
	bad(strings.ReplaceAll(draftTestInput, "周五", "周六"), "lin", "--draft", id, "save", "--approved")
	bad(strings.ReplaceAll(draftTestInput, "已核对", "已检查"), "lin", "--draft", id, "save", "--approved")
	bad("", "lin", "--draft", randomID(), "open", "--approved")
	t.Setenv("CODEX_THREAD_ID", "defabdef-abcd-4321-2233-0123456789ab")
	other, err := detectChat("")
	must(t, err)
	must(t, other.remember(b.Profile))
	for _, op := range []string{"save", "open", "resume", "forget"} {
		rejectPrivateDraft(t, b.Profile, id, op, nil)
	}
	t.Setenv("CODEX_THREAD_ID", "")
	rejectPrivateDraft(t, b.Profile, id, "open", errDraftUnavailable)
	b.enter(t)
	draftTestOp(t, b.Profile, id, "open")
	b.state.ID = randomID()
	b.save(t)
	draftTestOp(t, b.Profile, id, "forget")
	rejectPrivateDraft(t, b.Profile, id, "save", errDraftClaim)
	rejectPrivateDraft(t, b.Profile, id, "resume", errDraftUnavailable)
}

func TestPrivateDraftStopAndCancel(t *testing.T) {
	for _, action := range []string{"stop", "cancel", "block_contact"} {
		t.Run(action, func(t *testing.T) {
			a, b, step := draftTestPair(t, true)
			id := step.TaskID
			deliverPrivateStep(t, b.Profile, a.Profile, step)
			draftTestOp(t, b.Profile, id, "save")
			b.state.ID = randomID()
			b.save(t)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			var out bytes.Buffer
			if err := b.privateTaskCommand(ctx, []string{"lin", "--draft", id, "resume", "--approved"}, nil, &out); err == nil || out.Len() != 0 {
				t.Fatal("accepted interrupted operation")
			}
			if r := draftTestOp(t, b.Profile, id, "open"); r.Next != "ask_owner_to_resume_draft" {
				t.Fatal("missing recovery")
			}
			switch action {
			case "stop":
				_, err := b.privateTaskAction(t.Context(), "lin", PrivateTaskInput{Op: "stop", TaskID: id})
				must(t, err)
				if r := draftTestOp(t, b.Profile, id, "open"); r.Next != "check_task_status" {
					t.Fatal("stopped grant still active")
				}
			case "cancel":
				a.enter(t)
				end := privateSendTest(t, a.Profile, "wang", PrivateTaskInput{Op: "cancel", TaskID: id, Text: "Stop."})
				deliverPrivateStep(t, a.Profile, b.Profile, end)
				b.enter(t)
				if r := draftTestOp(t, b.Profile, id, "open"); r.Next != "task_closed" || r.TaskState != "cancelled" {
					t.Fatal("cancelled job still active")
				}
			case "block_contact":
				must(t, b.policy("lin", Blocked))
				rejectPrivateDraft(t, b.Profile, id, "open", errDraftUnavailable)
			}
			rejectPrivateDraft(t, b.Profile, id, "resume", nil)
			draftTestOp(t, b.Profile, id, "forget")
			if len(names(filepath.Join(b.path, privateDraftDir))) != 0 {
				t.Fatal("draft survived deletion")
			}
			if _, err := os.Stat(filepath.Join(b.path, privateDraftDir)); err != nil {
				t.Fatal("removed unrelated directory")
			}
		})
	}
}
