package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The endpoint locks stand in for live local receivers. No host, process or
// network transport is used. The receiving agent may have no chat at all.
func quietInboxAgents(t *testing.T) (*Profile, *Profile, *os.File) {
	t.Helper()
	a, b := localReviewers(t)
	entryHost(t, entryA)
	must(t, a.rememberHere(t.Context(), io.Discard))
	var asking *os.File
	for _, p := range []*Profile{a, b} {
		lock, err := p.endpointLock()
		must(t, err)
		t.Cleanup(func() { lock.Close() })
		t.Cleanup(p.markVersion())
		if p == a {
			asking = lock
		}
	}
	return a, b, asking
}

func inboxQuestionCLI(t *testing.T, want string) questionReadiness {
	t.Helper()
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), []string{"ready", "--inbox-for", "@editor"}, nil, &out))
	var r questionReadiness
	d := json.NewDecoder(bytes.NewReader(out.Bytes()))
	d.DisallowUnknownFields()
	must(t, d.Decode(&r))
	if d.Decode(new(any)) != io.EOF || r.Self != "builder" || r.Peer != "editor" || r.To != "@editor" ||
		r.State != want || r.Reason == "" || r.Notice == "" || r.SelfPin != "" || r.PeerPin != "" || r.Pair != "" {
		t.Fatalf("unexpected inbox check, want %s, got %s", want, out.String())
	}
	for _, private := range []string{entryA, entryB, "session", "codex", "claude", "unrelated", "queue_unconfirmed", `"pair":`, `"peer_pin":`, `"self_pin":`} {
		if strings.Contains(out.String(), private) {
			t.Fatalf("inbox check included %q", private)
		}
	}
	ordinary := want
	if want == "inbox" {
		ordinary = "manual"
		if r.Next != "confirm_inbox_question" || r.Reason != "manual_pickup" || !validID.MatchString(r.InboxPair) {
			t.Fatal("no explicit inbox selection", r)
		}
		for _, term := range []string{"local agent", "inbox", "Any chat", "authorized", "text preview", "owner"} {
			if !strings.Contains(r.Notice, term) {
				t.Fatalf("missing scope notice about %q", term)
			}
		}
	} else if r.Next != "stop" || r.InboxPair != "" || strings.Contains(out.String(), `"inbox_pair"`) {
		t.Fatal("offered another route", r)
	}
	old := readyQuestionCLI(t, ordinary)
	if old.Reason != r.Reason || old.InboxPair != "" || old.State == "manual" && old.Next != "ask_in_peer_chat" {
		t.Fatal("changed ordinary question readiness", old)
	}
	if strings.Contains(old.Notice, "ready --inbox-for @editor") != (want == "inbox") {
		t.Fatal("inbox hint and current eligibility disagree", old.Notice)
	}
	return r
}

func inboxQuestionBody(pair string) string {
	return `{"inbox_pair":"` + pair + `","text":"Should we ship Monday?","wait_for_reply":1}`
}

func refuseInboxQuestion(t *testing.T, a *Profile, selection questionReadiness) {
	t.Helper()
	var out bytes.Buffer
	err := a.askHere(t.Context(), []string{selection.To, "--inbox", "--approved"}, strings.NewReader(inboxQuestionBody(selection.InboxPair)), &out)
	if !errors.Is(err, errAskInboxUnavailable) || out.Len() != 0 {
		t.Fatal("stale selection accepted", err)
	}
	noQuestionQueued(t, a)
	if len(names(filepath.Join(a.path, questionFolder))) != 0 {
		t.Fatal("a refused question left a marker")
	}
}

func TestInboxQuestionReadOnly(t *testing.T) {
	a, b, _ := quietInboxAgents(t)
	owner := &Profile{path: a.owner}
	// Disconnected, unrelated chat and inbox records cannot select a chat,
	// supply credentials or force a scan of the other agent's mail.
	must(t, os.WriteFile(b.file("inbox", randomID()), []byte("unrelated"), 0600))
	must(t, os.WriteFile(filepath.Join(a.owner, ".chat-"+hash(nil)+".json"), []byte("unrelated"), 0600))
	before := taskHistoryDisk(t, owner)
	first := inboxQuestionCLI(t, "inbox")
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), []string{"as", "builder", "ready", "--inbox-for", "@editor"}, nil, &out))
	var named questionReadiness
	must(t, json.Unmarshal(out.Bytes(), &named))
	if first != named || !maps.Equal(before, taskHistoryDisk(t, owner)) {
		t.Fatal("inbox inspection changed state or identity")
	}
	for _, session := range []string{entryB, testChatID} {
		entryHost(t, session)
		must(t, b.rememberHere(t.Context(), io.Discard))
	}
	entryHost(t, entryA)
	if again := inboxQuestionCLI(t, "inbox"); again != first {
		t.Fatal("inbox selection depended on the receiving agent's chat count")
	}
	// Do not treat a partially stopped observer or a wake subscription as
	// proof there is no other notification route.
	for _, file := range []string{alertLockFile, ".alerts-control.lock", ".contacts.lock"} {
		lock, err := b.profileLock(file)
		must(t, err)
		inboxQuestionCLI(t, "manual")
		refuseInboxQuestion(t, a, first)
		must(t, lock.Close())
	}
	must(t, writeJSON(b.file("", "wake"), wakeBinding{}))
	inboxQuestionCLI(t, "manual")
	refuseInboxQuestion(t, a, first)
	must(t, os.Remove(b.file("", "wake")))
	must(t, writeJSON(filepath.Join(b.path, alertRequestFile), randomID()))
	inboxQuestionCLI(t, "restore")
	refuseInboxQuestion(t, a, first)
}

func TestInboxQuestionListenerScope(t *testing.T) {
	a, b := readyQuestionChats(t)
	automatic := readyQuestionCLI(t, "ready")
	inboxQuestionCLI(t, "ready")
	b.state.Preview = "off"
	b.save(t)
	before := taskHistoryDisk(t, &Profile{path: a.owner})
	notice := inboxQuestionCLI(t, "inbox")
	if !maps.Equal(before, taskHistoryDisk(t, &Profile{path: a.owner})) || notice.InboxPair == automatic.Pair {
		t.Fatal("notice-only inspection wrote state or reused a preview pair")
	}
	initial := b.state
	for _, tc := range []struct {
		name, state string
		edit        func(*alertState)
	}{
		{"matched_filter", "inbox", func(s *alertState) { s.From, s.Pin = "builder", hash(a.card().Key) }},
		{"codex_notice", "inbox", func(s *alertState) { s.Result = "queued" }},
		{"claude_notice", "inbox", func(s *alertState) { s.Host, s.Result = "claude", "posted" }},
		{"filter", "manual", func(s *alertState) { s.From, s.Pin = "unrelated", hash(nil) }},
		{"names_off", "manual", func(s *alertState) { s.Names = "off" }},
		{"preview", "ready", func(s *alertState) { s.Preview = "text" }},
		{"implicit", "manual", func(s *alertState) { s.Preview = "" }},
		{"unknown", "manual", func(s *alertState) { s.Preview = "unknown" }},
		{"stream", "manual", func(s *alertState) { s.Host = "stream" }},
		{"next", "manual", func(s *alertState) { s.Host = "next" }},
		{"wrong_filter", "blocked", func(s *alertState) { s.From, s.Pin = "builder", hash(nil) }},
		{"missing_binding", "blocked", func(s *alertState) { s.Session = hash(nil) }},
		{"unknown_host", "blocked", func(s *alertState) { s.Host = "other" }},
		{"old_listener", "restore", func(s *alertState) { s.Version = "0.1.0" }},
		{"stale_receiver", "restore", func(s *alertState) { s.ManagedRun = randomID() }},
		{"started", "manual", func(s *alertState) { s.Started = 0 }},
		{"future", "manual", func(s *alertState) { s.Started = time.Now().Add(time.Hour).UnixMilli() }},
		{"rate", "manual", func(s *alertState) { s.RateLimitedUntil = time.Now().Add(time.Hour).UnixMilli() }},
		{"retry", "manual", func(s *alertState) { s.RetryAt = 1 }},
		{"uncertain", "manual", func(s *alertState) { s.Result = "queue_unconfirmed" }},
		{"deferred", "manual", func(s *alertState) { s.Result = "waiting_for_codex" }},
		{"wrong_result", "manual", func(s *alertState) { s.Result = "posted" }},
		{"preview_queue", "manual", func(s *alertState) { s.Arrivals, s.Recent = 1, []string{randomID()} }},
		{"preview_page", "manual", func(s *alertState) { s.Paged = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.state = initial
			tc.edit(&b.state)
			b.save(t)
			r := inboxQuestionCLI(t, tc.state)
			if r.InboxPair != notice.InboxPair {
				refuseInboxQuestion(t, a, notice)
			}
		})
	}
	b.state = initial
	b.state.ID = randomID()
	b.save(t)
	if next := inboxQuestionCLI(t, "inbox"); next.InboxPair == notice.InboxPair {
		t.Fatal("changed notice subscription reused old selection")
	}
	refuseInboxQuestion(t, a, notice)
	must(t, os.Remove(filepath.Join(b.path, alertRequestFile)))
	inboxQuestionCLI(t, "manual")
}

func TestInboxQuestionStrict(t *testing.T) {
	a, b := readyQuestionChats(t)
	auto := readyQuestionCLI(t, "ready")
	b.state.Preview = "off"
	b.save(t)
	selection := inboxQuestionCLI(t, "inbox")
	pair := selection.InboxPair
	body := inboxQuestionBody(pair)
	reject := func(raw string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		err := selectAgent(ctx, args, strings.NewReader(raw), &out)
		if err == nil || out.Len() != 0 || strings.Contains(err.Error(), "Monday") || strings.Contains(err.Error(), pair) {
			t.Fatalf("expected private refusal for %v, got %v", args, err)
		}
		noQuestionQueued(t, a)
	}
	ask := []string{"as", "builder", "ask", "@editor", "--inbox", "--approved"}
	for _, extra := range []string{
		`"inbox_pair":"` + pair + `"`, `"pair":"` + auto.Pair + `"`, `"text":"second"`, `"Text":"second"`,
		`"wait_for_reply":1`, `"follow_up_to":"` + randomID() + `"`, `"reply_to":"` + randomID() + `"`, `"files":[]`,
		`"files":null`, `"reply_once":true`, `"to":"@editor"`, `"approved":true`,
	} {
		reject(strings.TrimSuffix(body, "}")+","+extra+"}", ask...)
	}
	for _, value := range []string{"0", "2", "60", "1.0", "1e0", "true", "null", `"1"`} {
		reject(strings.Replace(body, ":1}", ":"+value+"}", 1), ask...)
	}
	for _, raw := range []string{
		"", "null", "[]", "{}", body + body, body + " garbage", strings.Replace(body, `,"wait_for_reply":1`, "", 1),
		strings.Replace(body, "inbox_pair", "pair", 1), strings.Replace(body, "inbox_pair", "Inbox_Pair", 1),
		strings.Replace(body, pair, "", 1), strings.Replace(body, pair, auto.Pair, 1),
		strings.Replace(body, "Should we ship Monday?", " ", 1), strings.Replace(body, "Should", groupPrefix, 1),
		strings.Replace(body, "Should", strings.Repeat("x", MaxText+1), 1), strings.Replace(body, "Should", "\xff", 1),
	} {
		reject(raw, ask...)
	}
	for _, args := range []string{
		"as builder ask @editor --inbox", "as builder ask @editor --approved", "as builder ask editor --inbox --approved",
		"as builder ask @editor --approved --inbox", "as builder ask @editor --inbox --approved --approved",
		"as editor ask @builder --inbox --approved", "as builder ask @builder --inbox --approved",
		"ready --inbox-for", "ready --inbox-for editor", "ready --inbox-for @me", "ready --inbox-for @builder",
		"ready --inbox-for @unknown", "ready --inbox-for @editor --for @editor",
	} {
		reject(body, strings.Fields(args)...)
	}
	b.state.Preview = "text"
	b.save(t)
	reject(body, ask...)
	reject(inboxQuestionBody(auto.Pair), ask...)
	reject(strings.Replace(body, "inbox_pair", "pair", 1), "as", "builder", "ask", "@editor", "--approved")
	must(t, a.pin(cloudCard(t, "friend"), Free))
	owner, err := loadOwner(a.owner)
	must(t, err)
	owner.Remote = append(owner.Remote, cloudCard(t, "remote"))
	must(t, owner.save(a.owner))
	for _, target := range []string{"@friend", "@remote"} {
		reject("", "ready", "--inbox-for", target)
		reject(body, "as", "builder", "ask", target, "--inbox", "--approved")
	}
	for _, session := range []string{"", testChatID, entryB} {
		entryHost(t, session)
		reject("", "as", "builder", "ready", "--inbox-for", "@editor")
		reject(body, ask...)
	}
}

// Recheck after each point at which another chat can change the selection.
// The lock test uses a second CLI profile and a real OS lock, with no sleeps
// to arrange the competition between goroutines.
func TestInboxQuestionLockedRecheck(t *testing.T) {
	for _, change := range []string{"policy", "receiver", "listener", "chat", "cancel"} {
		t.Run(change, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b, receiver := quietInboxAgents(t)
				sel := inboxQuestionCLI(t, "inbox")
				held, err := a.tryLockOutbox()
				must(t, err)
				var out bytes.Buffer
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				go func() {
					done <- selectAgent(ctx, []string{"as", sel.Self, "ask", sel.To, "--inbox", "--approved"}, strings.NewReader(inboxQuestionBody(sel.InboxPair)), &out)
				}()
				synctest.Wait()
				select {
				case err := <-done:
					held()
					t.Fatal("did not wait for the outbox lock", err)
				default:
				}
				switch change {
				case "policy":
					must(t, b.policy(sel.Self, Send))
				case "receiver":
					must(t, receiver.Close())
				case "listener":
					must(t, writeJSON(filepath.Join(b.path, alertRequestFile), randomID()))
				case "chat":
					entryHost(t, testChatID)
					must(t, a.rememberHere(t.Context(), io.Discard))
				case "cancel":
					cancel()
				}
				held()
				err = <-done
				if out.Len() != 0 || change == "cancel" && !errors.Is(err, context.Canceled) ||
					change != "cancel" && !errors.Is(err, errAskInboxUnavailable) {
					t.Fatal("changed selection escaped locked recheck", err)
				}
				noQuestionQueued(t, a)
			})
		})
	}
}

func TestInboxQuestionConsentAndContact(t *testing.T) {
	a, b, _ := quietInboxAgents(t)
	old := inboxQuestionCLI(t, "inbox")
	for _, side := range [][2]*Profile{{a, b}, {b, a}} {
		for _, policy := range []string{Send, Both, Blocked} {
			must(t, side[0].policy(side[1].self.Name, policy))
			inboxQuestionCLI(t, "blocked")
			refuseInboxQuestion(t, a, old)
			must(t, side[0].policy(side[1].self.Name, Free))
		}
	}
	for _, side := range []*Profile{a, b} {
		must(t, writeJSON(filepath.Join(side.path, connectorFile), "0.1.0/groups-7"))
		want := "blocked"
		if side == b {
			want = "restore"
		}
		inboxQuestionCLI(t, want)
		refuseInboxQuestion(t, a, old)
		must(t, writeJSON(filepath.Join(side.path, connectorFile), connectorMarker))
	}
	body := askHereRead{strings.NewReader(inboxQuestionBody(old.InboxPair)), func() {
		entryHost(t, testChatID)
		must(t, a.rememberHere(t.Context(), io.Discard))
	}}
	var out bytes.Buffer
	err := a.askHere(t.Context(), []string{old.To, "--inbox", "--approved"}, body, &out)
	if !errors.Is(err, errAskInboxUnavailable) || out.Len() != 0 || inboxQuestionCLI(t, "inbox").InboxPair == old.InboxPair {
		t.Fatal("same sender in another chat reused the old selection")
	}
	noQuestionQueued(t, a)
	entryHost(t, entryA)
	owner, err := loadOwner(a.owner)
	must(t, err)
	owner.ID = randomID()
	must(t, owner.save(a.owner))
	fresh := inboxQuestionCLI(t, "inbox")
	if fresh.InboxPair == old.InboxPair {
		t.Fatal("another account reused the old selection")
	}
	refuseInboxQuestion(t, a, old)
	replacement, err := initProfile(t.TempDir(), "editor")
	must(t, err)
	must(t, writeJSON(filepath.Join(b.path, "identity.json"), replacement.self))
	owner.Local[1] = replacement.card()
	must(t, owner.save(a.owner))
	// The explicit free override above still pins the previous contact.
	inboxQuestionCLI(t, "blocked")
	refuseInboxQuestion(t, a, fresh)
	must(t, os.Remove(a.file("personal", "editor")))
	if inboxQuestionCLI(t, "inbox").InboxPair == fresh.InboxPair {
		t.Fatal("another recipient key reused the old selection")
	}
	refuseInboxQuestion(t, a, fresh)
}

func TestInboxQuestionAccountLease(t *testing.T) {
	a, b, _ := quietInboxAgents(t)
	local := inboxQuestionCLI(t, "inbox")
	owner, err := loadOwner(a.owner)
	must(t, err)
	s := deviceSession{Local: owner.ID, Device: randomID(), UID: randomID(), Secret: hash(nil), Origin: "http://127.0.0.1:1"}
	dir, err := s.snapshot(a.owner, owner, serverDirectory{
		UID: s.UID, Device: s.Device, Agents: []onlineMember{{a.card(), s.Device, true}, {b.card(), s.Device, true}},
		Roster: &directoryRoster{Devices: []directoryDevice{{s.Device, "Desk"}}},
	}, time.Now().Add(-2*time.Second))
	must(t, err)
	must(t, writeJSON(filepath.Join(a.owner, credentialPath), s))
	path := filepath.Join(a.owner, directoryPath)
	must(t, writeJSON(path, dir))
	data := reviewBytes(t, path)
	sel := inboxQuestionCLI(t, "inbox")
	if sel.InboxPair == local.InboxPair {
		t.Fatal("new account session reused an earlier selection")
	}
	refuseInboxQuestion(t, a, local)
	dir.Synced = time.Now().UnixMilli()
	must(t, writeJSON(path, dir))
	if refreshed := inboxQuestionCLI(t, "inbox"); refreshed.InboxPair != sel.InboxPair {
		t.Fatal("lease renewal changed the selected agents")
	}
	for _, edit := range []func(*cloudDirectory){
		func(d *cloudDirectory) { d.Synced = time.Now().Add(-2 * cloudLease).UnixMilli() },
		func(d *cloudDirectory) { d.Conflicts = []string{"editor"} },
		func(d *cloudDirectory) { d.Roster.Active[1].Enabled = false },
		func(d *cloudDirectory) { d.Enrolled = d.Enrolled[:1] },
		func(d *cloudDirectory) { d.Roster.Active[1].Device = randomID() },
	} {
		var changed cloudDirectory
		must(t, json.Unmarshal(data, &changed))
		edit(&changed)
		must(t, writeJSON(path, changed))
		before := reviewBytes(t, path)
		if r := inboxQuestionCLI(t, "blocked"); r.Reason != "account_unverified" {
			t.Fatal("unverified directory", r)
		}
		refuseInboxQuestion(t, a, sel)
		if !bytes.Equal(before, reviewBytes(t, path)) {
			t.Fatal("refreshed the account directory")
		}
	}
}

// The real queued record, local transfer, pickup code, exact history lookup
// and answer path all share one ordinary message ID. Only the transport
// connection and the passage of time are simulated.
func TestInboxQuestionDelivery(t *testing.T) {
	for _, mode := range []string{"quiet", "notice", "fast_reply", "sender_stopped"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				var a, b *Profile
				var receiver *os.File
				if mode == "notice" {
					var listener *taskTestChat
					a, listener = readyQuestionChats(t)
					listener.state.Preview = "off"
					listener.save(t)
					b = listener.Profile
				} else {
					a, b, receiver = quietInboxAgents(t)
					entryHost(t, entryB)
					must(t, b.rememberHere(ctx, io.Discard))
					entryHost(t, entryA)
				}
				sel := inboxQuestionCLI(t, "inbox")
				ca, err := a.get(sel.Peer)
				must(t, err)
				cb, err := b.get(sel.Self)
				must(t, err)
				features := linkFeatures{replies: true}
				x := features.stream(a, ca, "local", nil)
				y := features.stream(b, cb, "local", nil)
				x.send, y.send = y.receive, x.receive
				before := taskHistoryDisk(t, b)
				var out bytes.Buffer
				done := make(chan error, 1)
				go func() {
					done <- selectAgent(ctx, []string{"as", sel.Self, "ask", sel.To, "--inbox", "--approved"}, strings.NewReader(inboxQuestionBody(sel.InboxPair)), &out)
				}()
				synctest.Wait()
				queued := names(filepath.Join(a.path, "outbox"))
				if len(queued) != 1 || !maps.Equal(before, taskHistoryDisk(t, b)) {
					t.Fatal("expected one queued question with an untouched receiving profile")
				}
				id := queued[0]
				q, ok := a.verifiedMail("sent", id)
				if !ok || q.State != "queued" || q.PeerFingerprint != hash(b.card().Key) || !a.ordinaryFollowText(q) ||
					q.Message.ReplyTo != "" || q.Message.Text != "Should we ship Monday?" {
					t.Fatal("wrong question or recipient")
				}
				var result SendOutput
				if mode == "sender_stopped" {
					must(t, receiver.Close())
					time.Sleep(2 * time.Second)
					if a.running() {
						t.Fatal("inbox send started a replacement receiver")
					}
					must(t, <-done)
					must(t, json.Unmarshal(out.Bytes(), &result))
					if result.State != "queued" || result.ID != id || result.ReplyWait == nil ||
						result.ReplyWait.State != "delivery_unconfirmed" || result.ReplyWait.Pickup != nil {
						t.Fatal("missing receipt or premature pickup")
					}
					return
				}
				deliver(t, &x)
				noQuestionQueued(t, b)
				if _, err := os.Stat(filepath.Join(b.path, ".alerts-seen.json")); !os.IsNotExist(err) {
					t.Fatal("inbox delivery consumed a preview")
				}
				if mode == "fast_reply" {
					answer, err := b.queueDirect(ctx, sel.Self, "", "Ship Tuesday.", nil, id)
					must(t, err)
					deliver(t, &y)
					must(t, <-done)
					must(t, json.Unmarshal(out.Bytes(), &result))
					w := result.ReplyWait
					if w == nil || w.State != "received" || w.Pickup != nil || w.Reply == nil || w.Reply.ID != answer.Message.ID || w.Reply.ReplyTo != id {
						t.Fatal("missed a prompt linked answer")
					}
					return
				}
				must(t, <-done)
				must(t, json.Unmarshal(out.Bytes(), &result))
				w := result.ReplyWait
				if result.State != "delivered" || result.ID != id || result.To != sel.Peer || result.Route != "local" ||
					w == nil || w.State != "timeout" || w.Reply != nil || w.Pickup == nil || w.Pickup.From != sel.Self || w.Pickup.To != sel.Peer ||
					strings.Contains(out.String(), sel.InboxPair) || strings.Contains(out.String(), "Monday") {
					t.Fatal("lost the ordinary receipt or exposed question data", out.String())
				}
				entryHost(t, testChatID)
				if _, err := b.readPickup(ctx, "@builder", w.Pickup.Code); err == nil {
					t.Fatal("an unbound receiving chat could open the pickup")
				}
				entryHost(t, entryB)
				h, err := b.readPickup(ctx, "@builder", w.Pickup.Code)
				must(t, err)
				byID, err := b.readQuestionID(ctx, "@builder", id)
				must(t, err)
				if h.Question == nil || h.Question.State != "open" || h.Question.AnswerRef == "" || len(h.Messages) != 1 ||
					h.Messages[0].ID != id || h.Messages[0].Text != q.Message.Text || byID.Question == nil || *byID.Question != *h.Question {
					t.Fatal("pickup and incoming ID selected different questions")
				}
				in := SendInput{To: "@builder", Text: "Ship Tuesday.", ReplyTo: messageRef(h.Question.AnswerRef)}
				reply, err := tryOnce(ctx, b, in)
				must(t, err)
				if reply.Message.ReplyTo != id {
					t.Fatal("answer missing original parent")
				}
				if _, err = tryOnce(ctx, b, in); !errors.Is(err, errOnceAnswered) {
					t.Fatal("accepted a duplicate answer", err)
				}
				deliver(t, &y)
				closed, err := b.readPickup(ctx, "@builder", w.Pickup.Code)
				must(t, err)
				if closed.Question.State != "answered" || closed.Question.AnswerRef != "" || len(closed.Messages) != 0 {
					t.Fatal("pickup reopened a completed question")
				}
				entryHost(t, entryA)
				page, err := a.repliesPage(ctx, sel.Peer, id, "")
				must(t, err)
				found, err := a.findMail(ctx, []byte(`{"peer":"@editor","terms":["Monday"],"text":"sent"}`))
				must(t, err)
				activity, err := a.followUp(ctx, followInput{Peer: "@editor", Questions: true})
				must(t, err)
				if page.Pickup != nil || len(page.Messages) != 1 || page.Messages[0].ID != reply.Message.ID ||
					len(found.Messages) != 1 || found.Messages[0].ID != id || found.Messages[0].LatestReplyID != reply.Message.ID ||
					len(activity.Questions) != 1 || activity.Questions[0].SentID != id || activity.Questions[0].LinkedReplies != 1 {
					t.Fatal("linked reply could not be recovered from the original question")
				}
			})
		})
	}
}

// A successful notice leaves counters and timestamps, without creating a
// text preview. A new approved question remains possible in the same run.
func TestInboxQuestionNoticeAgain(t *testing.T) {
	for _, host := range []string{"codex", "claude"} {
		t.Run(host, func(t *testing.T) {
			a, b, _ := quietInboxAgents(t)
			quiet := inboxQuestionCLI(t, "inbox")
			entryHost(t, entryB)
			if host == "claude" {
				t.Setenv("CODEX_THREAD_ID", "")
				t.Setenv("CLAUDE_CODE_SESSION_ID", entryB)
			}
			target, err := localChat(true)
			must(t, err)
			must(t, target.remember(b))
			listener, err := b.profileLock(alertLockFile)
			must(t, err)
			defer listener.Close()
			s := alertState{ID: randomID(), Host: host, Session: target.digest(), Names: "on", Preview: "off",
				Lang: "en", Version: version, Started: time.Now().UnixMilli(), Result: "ready"}
			must(t, writeJSON(filepath.Join(b.path, alertRequestFile), s.ID))
			must(t, writeJSON(filepath.Join(b.path, alertStateFile), s))
			entryHost(t, entryA)
			refuseInboxQuestion(t, a, quiet)
			before := inboxQuestionCLI(t, "inbox")
			send := func(r questionReadiness, text string) string {
				t.Helper()
				entry, err := a.queueHere(t.Context(), r.Peer, hereQuestion{InboxPair: r.InboxPair, Text: text, Wait: 1})
				must(t, err)
				ca, err := a.get(r.Peer)
				must(t, err)
				cb, err := b.get(r.Self)
				must(t, err)
				x, y := &transfer{p: a, peer: ca, via: "local", replies: true}, &transfer{p: b, peer: cb, via: "local", replies: true}
				x.send, y.send = y.receive, x.receive
				deliver(t, x)
				return entry.Message.ID
			}
			first := send(before, "Is Monday possible?")
			s.Attempts, s.Notices, s.LastAttempt, s.LastSuccess = 1, 1, time.Now().UnixMilli(), time.Now().UnixMilli()
			s.Result = "queued"
			if host == "claude" {
				s.Result = "posted"
			}
			must(t, writeJSON(filepath.Join(b.path, alertStateFile), s))
			after := inboxQuestionCLI(t, "inbox")
			if after.InboxPair != before.InboxPair {
				t.Fatal("notice activity changed the local inbox selection")
			}
			second := send(after, "What about Tuesday?")
			if first == second || len(names(filepath.Join(b.path, "inbox"))) != 2 || !b.resumeExact(alertStateFile, s) {
				t.Fatal("lost a question or changed the notice subscription")
			}
			noQuestionQueued(t, b)
		})
	}
}
