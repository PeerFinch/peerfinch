package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Use the normal queues and authenticated receiver indexes with independent,
// temporary profiles. No connector, host adapter or network process is run.
func privateSendTest(t *testing.T, p *Profile, peer string, in PrivateTaskInput) GroupChange {
	t.Helper()
	g, err := p.privateChannel(peer)
	must(t, err)
	task, err := in.task(g.privatePeer)
	must(t, err)
	post, err := p.privatePost(t.Context(), g, task, in.RequestID)
	must(t, err)
	if post.TaskID == "" || len(post.Deliveries) != 1 || post.Deliveries[0].To != g.privatePeer {
		t.Fatal("invalid private recipient", post)
	}
	return post
}

func privateStatusTest(t *testing.T, p *Profile, peer, id string) privateTaskStatus {
	t.Helper()
	result, err := p.privateTaskAction(t.Context(), peer, PrivateTaskInput{Op: "status", TaskID: id})
	must(t, err)
	return result.(privateTaskStatus)
}

func privateChats(t *testing.T) (*taskTestChat, *taskTestChat, GroupChange) {
	t.Helper()
	useHome(t)
	a, b := newOwned(t, "lead"), newOwned(t, "worker")
	sender := bindTaskChat(t, a, "abcdeabc-aabb-1111-2233-0123456789ab")
	worker := bindTaskChat(t, b, testChatID)
	for _, c := range []*taskTestChat{sender, worker} {
		c.state.Dispatch = true
		c.save(t)
	}
	post := privateSendTest(t, a, "@worker", PrivateTaskInput{Op: "assign", Text: "Verify our private totals"})
	copyTaskEvent(t, a, b, post)
	return sender, worker, post
}

// Use a real receipt for each prerequisite. copyTaskEvent alone only
// creates a receiver-side copy and leaves the sender awaiting delivery.
func deliverPrivateStep(t *testing.T, from, to *Profile, post GroupChange) {
	t.Helper()
	recipient, err := from.get(to.self.Name)
	must(t, err)
	sender, err := to.get(from.self.Name)
	must(t, err)
	x := &transfer{p: from, peer: recipient, privateTasks: true}
	y := &transfer{p: to, peer: sender, privateTasks: true}
	defer x.close()
	defer y.close()
	x.send, y.send = y.receive, x.receive
	deliver(t, x)
	if entry, ok := from.verifiedMail("sent", post.Deliveries[0].ID); !ok || entry.State != "delivered" {
		t.Fatal("private step still unconfirmed")
	}
}

func TestPrivateTaskApprovedWorkflow(t *testing.T) {
	sender, worker, root := privateChats(t)
	lead, p, id := sender.Profile, worker.Profile, root.TaskID
	g, err := p.privateChannel("@lead")
	must(t, err)
	preview := worker.read(t, root, root)
	if len(preview.PrivateOffers) != 1 || preview.PrivateOffers[0].Peer != "lead" || preview.PrivateOffers[0].TaskID != id ||
		!slices.Equal(preview.PrivateOffers[0].Actions, []string{"accept", "decline", "clarify"}) ||
		len(preview.Executions)+len(preview.TaskOffers)+len(preview.PrivateExecutions)+len(preview.Collaboration) != 0 ||
		preview.Messages[0].Group != nil || preview.Messages[0].PrivateTask.State != "waiting_confirmation" {
		t.Fatal("bad private offer", preview)
	}
	if show, wait := p.checkTaskArrival(root.Deliveries[0].ID, Contact{lead.card(), Free}, make(map[string]*groupState)); !show || wait {
		t.Fatal("an authenticated private task was withheld")
	}
	claim := func() (any, error) {
		return p.privateTaskAction(t.Context(), "lead", PrivateTaskInput{Op: "claim", TaskID: id})
	}
	if _, err := claim(); !errors.Is(err, errTaskPermission) {
		t.Fatal("work without permission", err)
	}
	if _, err := p.claimDispatch(t.Context(), g.latest.Header.ID, id); err == nil {
		t.Fatal("group interface accepted a private claim")
	}
	clarify := privateSendTest(t, p, "lead", PrivateTaskInput{Op: "clarify", Text: "Include 2025?", TaskID: id})
	deliverPrivateStep(t, p, lead, clarify)
	if s := privateStatusTest(t, lead, "worker", id); s.State != "clarifying" || s.NextAction != "answer_question" {
		t.Fatal("question missing", s)
	}
	// Accept here without launching an external host. This still performs
	// the same two-phase claim and current listener checks as queued work.
	ctx, stop := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer stop()
	v, err := p.privateTaskAction(ctx, "@lead", PrivateTaskInput{Op: "accept", TaskID: id, Here: true})
	must(t, err)
	accepted := v.(privateTaskChange)
	if accepted.Launch != "here" || !slices.Equal(accepted.Executions, []privateExecution{{"lead", id, "claim"}}) {
		t.Fatal("acceptance did not expose the private claim", accepted)
	}
	deliverPrivateStep(t, p, lead, GroupChange{Deliveries: accepted.Deliveries})
	if s := privateStatusTest(t, lead, "worker", id); s.State != "accepted" || s.StartedAt != 0 {
		t.Fatal("acceptance counted as work", s)
	}
	if _, err := p.privateTaskAction(t.Context(), "lead", PrivateTaskInput{Op: "accept", TaskID: id, Here: true}); !errors.Is(err, errTaskPhase) {
		t.Fatal("duplicate acceptance", err)
	}
	if page := worker.read(t); len(page.Messages) != 0 || !slices.Equal(page.PrivateExecutions, accepted.Executions) || len(page.Executions) != 0 {
		t.Fatal("missing authorized claim on an empty page", page)
	}
	if _, err := p.privatePost(t.Context(), g, GroupTaskInput{Op: "begin", TaskID: id, Text: "starting"}, ""); !errors.Is(err, errTaskPermission) {
		t.Fatal("begin before claim", err)
	}
	for _, first := range []bool{true, false} {
		c, err := claim()
		must(t, err)
		if c.(map[string]any)["claimed"] != first || (c.(map[string]any)["text"] != "") != first {
			t.Fatal("incorrect claim", c)
		}
	}
	if page := worker.read(t, root); len(page.PrivateOffers)+len(page.PrivateExecutions) > 0 {
		t.Fatal("prompted again for approved work", page)
	}
	if _, err := lead.privateTaskAction(t.Context(), "worker", PrivateTaskInput{Op: "verify", TaskID: id, Text: "too early"}); !errors.Is(err, errTaskPhase) {
		t.Fatal("premature verification", err)
	}
	var posts []GroupChange
	for _, op := range []string{"begin", "progress", "complete"} {
		in := PrivateTaskInput{Op: op, TaskID: id, Text: op + " note", RequestID: randomID()}
		if op == "complete" {
			if _, err := in.task("lead"); err == nil {
				t.Fatal("missing evidence")
			}
			in.Evidence = "Checked both sums, each is 95"
		}
		post := privateSendTest(t, p, "lead", in)
		if retry := privateSendTest(t, p, "lead", in); retry.PostID != post.PostID || retry.Deliveries[0].ID != post.Deliveries[0].ID {
			t.Fatal("retry produced a second delivery")
		}
		posts = append(posts, post)
		if op != "complete" {
			deliverPrivateStep(t, p, lead, post)
			// Delay projection on the receiving side to simulate a legacy
			// out-of-order arrival while keeping real sender receipts.
			ev := groupEvent{Header: groupHeader{Kind: privateKind, ID: g.latest.Header.ID}, InboxID: post.Deliveries[0].ID}
			must(t, os.Remove(ev.path(lead)))
		}
	}
	copyTaskEvent(t, p, lead, posts[2])
	if s := privateStatusTest(t, lead, "worker", id); s.Reason != "missing_updates" || s.Next != "wait" {
		t.Fatal("acting on out-of-order messages", s)
	}
	for _, post := range posts {
		copyTaskEvent(t, p, lead, post)
	}
	if s := privateStatusTest(t, lead, "worker", id); s.State != "completed" || s.Evidence == "" || s.Summary.Text != "complete note" ||
		!slices.Equal(s.Actions, []string{"verify"}) || s.Allowed {
		t.Fatal("missing result", s)
	}
	if _, err := p.privateTaskAction(t.Context(), "lead", PrivateTaskInput{Op: "verify", TaskID: id, Text: "self"}); !errors.Is(err, errTaskPhase) {
		t.Fatal("assignee verified their own result", err)
	}
	verified := privateSendTest(t, lead, "worker", PrivateTaskInput{Op: "verify", Text: "Matched the source", TaskID: id})
	copyTaskEvent(t, lead, p, verified)
	if s := privateStatusTest(t, p, "lead", id); s.State != "verified" || s.Verification.Text != "Matched the source" || s.Evidence == "" || s.Allowed {
		t.Fatal("verification lost result or evidence", s)
	}
	if page := worker.read(t, verified); page.Messages[0].PrivateTask.State != "verified" || len(page.PrivateOffers) > 0 {
		t.Fatal("incorrect private verification preview", page)
	}
	if _, err := lead.privateTaskAction(t.Context(), "worker", PrivateTaskInput{Op: "verify", TaskID: id, Text: "again"}); !errors.Is(err, errTaskPhase) {
		t.Fatal("duplicate verification", err)
	}
}

func TestPrivateTaskIsolation(t *testing.T) {
	a, b, c := queueFriends(t)
	task := PrivateTaskInput{Op: "assign", RequestID: randomID(), Text: "Confidential totals"}
	root := privateSendTest(t, a, "wang", task)
	copyTaskEvent(t, a, b, root)
	g, err := a.privateChannel("wang")
	must(t, err)
	id := g.latest.Header.ID
	for _, p := range []*Profile{a, b, c} {
		if groups, err := p.groupStates(); err != nil || len(groups) != 0 {
			t.Fatal("leaked into group list")
		}
		if _, err := p.findGroup(id); err == nil {
			t.Fatal("group address resolved to a private pair")
		}
		if _, err := p.changeGroup(GroupInput{Action: "add", Group: id, Members: []string{"qing"}}); err == nil {
			t.Fatal("added a third participant")
		}
		if _, err := p.localTask(t.Context(), id, GroupTaskInput{Op: "status", TaskID: root.TaskID}); err == nil {
			t.Fatal("group could read private task")
		}
		if len(names(p.historyWorkDir())) > 0 || !p.queueTaskHistory(id) {
			t.Fatal("private task entered history sync")
		}
	}
	if _, err := c.privateTaskAction(t.Context(), "lin", PrivateTaskInput{Op: "status", TaskID: root.TaskID}); err == nil {
		t.Fatal("third party read pair's task")
	}
	var sent Entry
	must(t, readJSON(a.file("sent", root.Deliveries[0].ID), &sent))
	if !a.groupOffer(sent) {
		t.Fatal("authorized private post cannot be offered")
	}
	if _, err := a.queue("qing", sent.Message.Text, nil); err == nil {
		t.Fatal("ordinary send reissued a private envelope")
	}
	forward := sent
	forward.Message.To = "qing"
	forward.PeerFingerprint = hash(c.card().Key)
	if a.groupOffer(forward) {
		t.Fatal("private post passed a third-party offer check")
	}
	forward.PeerFingerprint, forward.State = hash(a.card().Key), "received"
	must(t, c.indexIncoming(forward))
	if ref, _ := c.presentGroup(forward.Message.Text, "lin", forward.PeerFingerprint, 0, 0); ref != nil {
		t.Fatal("third party accepted a forwarded event")
	}
	h, body, ok := parseGroup(sent.Message.Text)
	if !ok || !h.valid("lin", hash(a.card().Key), body, 0) {
		t.Fatal("bad envelope")
	}
	for _, alter := range []func(*groupHeader){
		func(h *groupHeader) { h.Members = g.active },
		func(h *groupHeader) { h.Revision = 2 },
		func(h *groupHeader) { h.HistorySince = 1 },
		func(h *groupHeader) { h.Mentions = []groupMember{g.active[0]} },
		func(h *groupHeader) { h.Task.Op = "start" },
	} {
		mutated := h
		meta := *h.Task
		mutated.Task = &meta
		alter(&mutated)
		if mutated.valid("lin", hash(a.card().Key), body, 0) {
			t.Fatal("mutable or shared private envelope", mutated)
		}
	}
	if len(names(filepath.Join(a.path, "outbox"))) != 1 || len(c.log("", 20, true)) != 0 {
		t.Fatal("unexpected copy")
	}
	for _, tc := range []struct {
		p    *Profile
		peer string
	}{{a, "wang"}, {b, "lin"}} {
		rows := tc.p.log(tc.peer, 20, false)
		if len(rows) != 1 || rows[0].Text != task.Text || rows[0].Group != nil || rows[0].PrivateTask.TaskID != root.TaskID {
			t.Fatal("not visible in private history", rows)
		}
	}
	// A new contact using the same name has a different private namespace.
	other, err := initProfile(t.TempDir(), "wang")
	must(t, err)
	must(t, writeJSON(a.file("contacts", "wang"), Contact{other.card(), Free}))
	if _, err := a.privateTaskAction(t.Context(), "wang", PrivateTaskInput{Op: "status", TaskID: root.TaskID}); err == nil {
		t.Fatal("new key inherited old task")
	}
}

func TestPrivateTaskTransportAndRetry(t *testing.T) {
	a, b := friends(t)
	input := PrivateTaskInput{Op: "assign", RequestID: randomID(), Text: "Check the manifest"}
	root := privateSendTest(t, a, "wang", input)
	second := privateSendTest(t, a, "@wang", input)
	if second.TaskID != root.TaskID || second.Deliveries[0].ID != root.Deliveries[0].ID {
		t.Fatal("retried assignment was duplicated")
	}
	input.Text = "changed"
	if _, err := a.privateTaskAction(t.Context(), "wang", input); !errors.Is(err, errPrivateTask) {
		t.Fatal("request ID reused for changed text", err)
	}
	x, _ := pipe(t, a, b, false)
	// A legacy peer has not negotiated private tasks.
	deliver(t, x)
	deliver(t, x)
	if rows := a.log("wang", 20, false); len(rows) != 1 || rows[0].State != "awaiting_peer_upgrade" || len(b.log("", 20, true)) != 0 {
		t.Fatal("private payload reached old client", rows)
	}
	if _, err := a.queue("wang", "ordinary message", nil); err != nil {
		t.Fatal(err)
	}
	deliver(t, x)
	if rows := b.log("lin", 20, true); len(rows) != 1 || rows[0].Text != "ordinary message" {
		t.Fatal("regular mail blocked by private upgrade", rows)
	}
	x, y := pipe(t, a, b, true)
	x.privateTasks, y.privateTasks = true, true
	deliver(t, x)
	x, y = pipe(t, a, b, false)
	x.privateTasks, y.privateTasks = true, true
	deliver(t, x)
	if len(b.log("lin", 20, true)) != 2 {
		t.Fatal("lost receipt duplicated task")
	}
	if s := privateStatusTest(t, a, "wang", root.TaskID); s.AssigneeDelivery != "delivered" || s.State != "waiting_confirmation" {
		t.Fatal("storage receipt mistaken for work", s)
	}
	if s := privateStatusTest(t, b, "lin", root.TaskID); s.Allowed || s.State != "waiting_confirmation" {
		t.Fatal("automatic acceptance", s)
	}
}

func TestPrivateTaskDeniedAndRevoked(t *testing.T) {
	for _, mode := range []string{"decline", "cancel", "block", "restart", "stop", "contact", "wrong_chat"} {
		t.Run(mode, func(t *testing.T) {
			lead, worker, root := privateChats(t)
			p, id := worker.Profile, root.TaskID
			if mode == "decline" {
				reply := privateSendTest(t, p, "lead", PrivateTaskInput{Op: "decline", TaskID: id, Text: "Cannot take this"})
				copyTaskEvent(t, p, lead.Profile, reply)
				if s := privateStatusTest(t, lead.Profile, "worker", id); s.State != "declined" || s.Reason == "" {
					t.Fatal(s)
				}
				return
			}
			g, err := p.privateChannel("lead")
			must(t, err)
			host := dispatchHost(func(_ context.Context, cue string) error {
				if strings.Contains(cue, "private totals") {
					t.Fatal("brief in host cue")
				}
				return nil
			})
			res, err := p.acceptOn(t.Context(), g.latest.Header.ID, id, false, host, g)
			must(t, err)
			if res.Launch != "queued" {
				t.Fatal(res)
			}
			switch mode {
			case "block":
				_, err = p.privateTaskAction(t.Context(), "lead", PrivateTaskInput{Op: "claim", TaskID: id})
				must(t, err)
				deliverPrivateStep(t, p, lead.Profile, res)
				blocked := privateSendTest(t, p, "lead", PrivateTaskInput{Op: "block", TaskID: id, Text: "Missing input"})
				copyTaskEvent(t, p, lead.Profile, blocked)
				if s := privateStatusTest(t, lead.Profile, "worker", id); s.State != "blocked" || s.Reason != "Missing input" {
					t.Fatal(s)
				}
			case "cancel":
				revoke := privateSendTest(t, lead.Profile, "worker", PrivateTaskInput{Op: "cancel", TaskID: id, Text: "No longer needed"})
				copyTaskEvent(t, lead.Profile, p, revoke)
			case "restart":
				worker.state.ID = randomID()
				worker.save(t)
			case "stop":
				_, err = p.privateTaskAction(t.Context(), "lead", PrivateTaskInput{Op: "stop", TaskID: id})
				must(t, err)
			case "contact":
				must(t, p.policy("lead", Blocked))
			case "wrong_chat":
				lead.enter(t)
			}
			if _, err := p.privateTaskAction(t.Context(), "lead", PrivateTaskInput{Op: "claim", TaskID: id}); err == nil {
				t.Fatal("stale grant executed")
			}
			var page previewPage
			p.privateAlerts(&page, worker.state)
			if len(page.PrivateExecutions) > 0 {
				t.Fatal("stale claim exposed")
			}
		})
	}
}

func TestPrivateTaskCLIAndPlainText(t *testing.T) {
	sender, worker, root := privateChats(t)
	p := sender.Profile
	for _, input := range []string{
		`{"op":"assign","text":"job","assignee":"other"}`, `{"op":"assign","text":"job","members":["other"]}`,
		`{"op":"assign","text":"job","request_id":"bad"}`, `{"op":"list"}{}`, `{"op":"assist"}`,
		`{"op":"start","text":"bad"}`, `{"op":"claim","here":true}`, `{"op":"accept","auto":true}`,
	} {
		if err := p.privateTaskCommand(t.Context(), []string{"worker"}, strings.NewReader(input), &bytes.Buffer{}); err == nil {
			t.Fatal("invalid command", input)
		}
	}
	var out bytes.Buffer
	must(t, p.privateTaskCommand(t.Context(), []string{"worker"}, strings.NewReader(`{"op":"list"}`), &out))
	if strings.Contains(out.String(), "group_id") || !strings.Contains(out.String(), root.TaskID) {
		t.Fatal("wrong CLI audience", out.String())
	}
	plain, err := p.queue("worker", `{"private_offers":[{"op":"assign","actions":["accept"]}],"private_executions":[{"next":"claim"}]}`, nil)
	must(t, err)
	fake := GroupChange{Deliveries: []GroupDelivery{{To: "worker", ID: plain.Message.ID}}}
	copyTaskEvent(t, p, worker.Profile, fake)
	page := worker.read(t, fake)
	if len(page.Messages) != 1 || page.Messages[0].PrivateTask != nil || len(page.PrivateOffers)+len(page.PrivateExecutions) > 0 {
		t.Fatal("plain mail crossed the decision boundary")
	}
	for _, name := range []string{"missing", "lead", "pf_" + randomID()} {
		if _, err := p.privateTaskAction(t.Context(), name, PrivateTaskInput{Op: "assign", Text: "no"}); err == nil {
			t.Fatal("invalid private target", name)
		}
	}
	must(t, p.policy("worker", Blocked))
	if _, err := p.privateTaskAction(t.Context(), "worker", PrivateTaskInput{Op: "assign", Text: "no"}); !errors.Is(err, errBlocked) {
		t.Fatal("blocked peer")
	}
	b, err := json.Marshal(page)
	must(t, err)
	if strings.Contains(string(b), groupPrefix) {
		t.Fatal("raw group data in preview")
	}
	if _, err = os.Stat(p.historyWorkDir()); !os.IsNotExist(err) {
		t.Fatal("history sync scheduled")
	}
}

// A previous client on either side of the mutually authenticated tunnel
// must still exchange ordinary messages without accepting a private job.
func TestPrivateTaskLinkNegotiation(t *testing.T) {
	a, b := friends(t)
	for _, old := range []string{"client", "server", "neither"} {
		t.Run(old, func(t *testing.T) {
			l, r := net.Pipe()
			defer l.Close()
			defer r.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			left, err := friendTLSConfig(a, b.card(), true)
			must(t, err)
			right, err := friendTLSConfig(b, a.card(), false)
			must(t, err)
			if old == "client" {
				left.NextProtos = []string{friendProtocol}
			}
			if old == "server" {
				right.NextProtos = []string{friendProtocol}
			}
			x, y := tls.Client(l, left), tls.Server(r, right)
			done := make(chan error, 1)
			go func() { done <- y.HandshakeContext(ctx) }()
			must(t, x.HandshakeContext(ctx))
			must(t, <-done)
			if supportsPrivateTasks(x) != (old == "neither") || supportsPrivateTasks(y) != (old == "neither") {
				t.Fatal("task version mismatch")
			}
		})
	}
}
