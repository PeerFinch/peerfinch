package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func runFollow(t *testing.T, p *Profile, args ...string) followResult {
	t.Helper()
	var buf bytes.Buffer
	must(t, selectAgent(t.Context(), append([]string{"as", p.self.Name, "follow-up"}, args...), nil, &buf))
	if strings.Contains(buf.String(), "NO_EXPORT") || strings.Contains(buf.String(), p.path) {
		t.Fatal("progress query leaked contents or filenames")
	}
	var result followResult
	must(t, json.Unmarshal(buf.Bytes(), &result))
	if result.Checks == nil || result.Contacts == nil || result.Deliveries == nil || result.Tasks == nil || result.Source == "" || result.Self != p.self.Name {
		t.Fatal("missing results", result)
	}
	return result
}

func TestFollowUpDirectoryAfterShutdown(t *testing.T) {
	chat := identityChat(t)
	a, local := newOwned(t, "lead"), newOwned(t, "localdesk")
	must(t, chat.saveIdentity(a))
	if page := runFollow(t, a); page.DirectoryUnverified || strings.Contains(page.Source, "directory unverified") || page.Totals != (followTotals{}) {
		t.Fatal("no device link should mean a local-only account", page)
	}
	remote, err := initProfile(t.TempDir(), "remotedesk")
	must(t, err)
	d := readyRemoteDirectory(t, a, remote.card(), nil)
	id := followPost(t, a, remote, 10, 11, "", func(e *Entry) { e.Route = "direct" })
	offer := Pending{ID: randomID(), Peer: remote.self.Name, Digest: hash([]byte("NO_EXPORT offer")), Direction: "in", FirstSeen: time.Now().UnixMilli()}
	must(t, writeJSON(a.file("pending", offer.ID), offer))
	task := privateSendTest(t, a, "remotedesk", PrivateTaskInput{Op: "assign", Text: "NO_EXPORT remote"})
	if page := runFollow(t, a); page.DirectoryUnverified || page.Totals != (followTotals{Contacts: 1, Tasks: 1, Received: 1, IncomingApprovals: 1}) {
		t.Fatal("missing activity with a current directory", page)
	}

	// Reopen with the same bound chat and a lease that expired overnight.
	d.Synced = time.Now().Add(-15 * time.Hour).UnixMilli()
	must(t, writeJSON(filepath.Join(a.owner, directoryPath), d))
	reopened, err := namedProfile("lead")
	must(t, err)
	client, err := probeClient(t.Context(), reopened)
	must(t, err)
	defer client.Close()
	check := func(count int) {
		t.Helper()
		before := taskHistoryDisk(t, reopened)
		page := runFollow(t, reopened)
		var tool followResult
		must(t, invoke(t.Context(), client, "follow_up", map[string]any{}, &tool))
		if !reflect.DeepEqual(tool, page) || !reflect.DeepEqual(before, taskHistoryDisk(t, reopened)) {
			t.Fatal("CLI and MCP disagree or the lookup changed saved work")
		}
		if !page.DirectoryUnverified || !strings.Contains(page.Source, "Account directory unverified") ||
			page.Running == nil || *page.Running || !strings.Contains(page.Source, "Local receiver stopped") ||
			page.Totals != (followTotals{Contacts: count, Tasks: count, Received: count}) {
			t.Fatal("incomplete totals without the directory and receiver notices", page)
		}
		raw, err := json.Marshal(page)
		must(t, err)
		for _, value := range []string{"remotedesk", "同名", id, offer.ID, task.TaskID, task.Deliveries[0].ID} {
			if bytes.Contains(raw, []byte(value)) {
				t.Fatal("included activity from an unverified contact")
			}
		}
	}
	check(0)
	// A missing directory on a linked device has the same coverage gap.
	must(t, os.Remove(filepath.Join(a.owner, directoryPath)))
	followPost(t, a, local, 12, 13, "")
	privateSendTest(t, a, "localdesk", PrivateTaskInput{Op: "assign", Text: "NO_EXPORT local"})
	check(1)
	var out bytes.Buffer
	if err := reopened.followCommand(t.Context(), []string{"@remotedesk"}, &out); err == nil || out.Len() != 0 {
		t.Fatal("missing peer widened the query")
	}
	d.Synced = time.Now().UnixMilli()
	must(t, writeJSON(filepath.Join(a.owner, directoryPath), d))
	if page := runFollow(t, reopened); page.DirectoryUnverified || strings.Contains(page.Source, "directory unverified") ||
		page.Totals != (followTotals{Contacts: 2, Tasks: 2, Received: 2, IncomingApprovals: 1}) {
		t.Fatal("directory recovery did not restore saved work", page)
	}
}

func TestFollowUpDirectoryChange(t *testing.T) {
	chat := identityChat(t)
	a := newOwned(t, "lead")
	newOwned(t, "localdesk")
	must(t, chat.saveIdentity(a))
	// The directory has no matching work. Its availability alone must
	// invalidate a continuation, even when every task stays identical.
	d := readyRemoteDirectory(t, a, cloudCard(t, "remotedesk"), nil)
	for range followPageSize + 1 {
		privateSendTest(t, a, "localdesk", PrivateTaskInput{Op: "assign", Text: "NO_EXPORT local"})
	}
	first := runFollow(t, a)
	if first.NextAfter == "" || first.DirectoryUnverified {
		t.Fatal("expected a complete directory and a second page")
	}
	for _, expire := range []bool{true, false} {
		changed := false
		ctx := &receiptArrivalContext{Context: t.Context(), remaining: 2, arrive: func() {
			changed = true
			d.Synced = time.Now().UnixMilli()
			if expire {
				d.Synced -= cloudLease.Milliseconds() + 1
			}
			must(t, writeJSON(filepath.Join(a.owner, directoryPath), d))
		}}
		if v, err := a.followUp(ctx, followInput{}); !changed || !errors.Is(err, errFollowCursor) || !reflect.DeepEqual(v, followResult{}) {
			t.Fatal("mixed directory snapshots during a read", v, err)
		}
		if v, err := a.followUp(t.Context(), followInput{After: messageRef(first.NextAfter)}); !errors.Is(err, errFollowCursor) || !reflect.DeepEqual(v, followResult{}) {
			t.Fatal("returned an old page after directory coverage changed", v, err)
		}
		fresh := runFollow(t, a)
		if fresh.DirectoryUnverified != expire || fresh.NextAfter == first.NextAfter || fresh.Totals != first.Totals {
			t.Fatal("directory state did not change independently of local totals")
		}
		lock, err := a.endpointLock()
		must(t, err)
		last := runFollow(t, a, "--after", fresh.NextAfter)
		must(t, lock.Close())
		if last.Running == nil || !*last.Running || last.DirectoryUnverified != expire || len(last.Tasks) != 1 || last.NextAfter != "" {
			t.Fatal("lost coverage or continuation after a receiver restart", last)
		}
		first = fresh
	}
}

func TestFollowUpAfterClosingBothChats(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	ownName(t, b, "支付复核")
	ctx := t.Context()
	sha := hash([]byte("unshared revision"))
	first := f.ask(t, "NO_EXPORT First", sha)
	reply, err := b.writeCheck(ctx, f.code, "reply", first.Message.ID, checkInput{Text: "NO_EXPORT Result", Verdict: "block", SHA256: sha})
	must(t, err)
	deliver(t, f.y)
	second := f.ask(t, "NO_EXPORT Second", sha)
	for i := range 52 {
		_, err = b.queue(a.self.Name, fmt.Sprintf("NO_EXPORT %d", i), nil)
		must(t, err)
		deliver(t, f.y)
	}
	p, err := namedProfile(a.self.Name)
	must(t, err)
	got := runFollow(t, p)
	if got.Totals.Checks != 2 || got.Totals.Received != 52 || got.Totals.Sent != 0 || got.Totals.Deliveries != 0 || got.NextAfter != "" || got.Contacts[0].DisplayName != "支付复核" {
		t.Fatal(got)
	}
	for _, r := range got.Checks {
		if r.Role != "asker" || r.Delivery != "delivered" || r.Peer != b.self.Name {
			t.Fatal(r)
		}
		switch r.ID {
		case first.Message.ID:
			if r.Reply != reply.Message.ID || r.State != "answered" || r.Next != "check_result" {
				t.Fatal(r)
			}
		case second.Message.ID:
			if r.Reply != "" || r.State != "pending" || r.Next != "wait" {
				t.Fatal(r)
			}
		default:
			t.Fatal(r)
		}
	}
	reviewer := runFollow(t, b, "@"+a.self.Name)
	for _, r := range reviewer.Checks {
		if r.Role != "reviewer" || r.ID == second.Message.ID && r.Next != "review_scope" {
			t.Fatal(r)
		}
	}
	c, err := probeClient(ctx, p)
	must(t, err)
	defer c.Close()
	var remote followResult
	must(t, invoke(ctx, c, "follow_up", map[string]any{"peer": "支付复核"}, &remote))
	if !reflect.DeepEqual(got, remote) {
		t.Fatal("CLI and MCP disagree", remote)
	}
	if strings.Contains(fmt.Sprint(got), sha) {
		t.Fatal("version label outside check")
	}
	must(t, p.policy(b.self.Name, Blocked))
	if x := runFollow(t, p); x.Totals != (followTotals{}) {
		t.Fatal("blocked activity returned", x)
	}
	if _, err := p.followUp(ctx, followInput{Peer: messageRef("@" + b.self.Name)}); !errors.Is(err, errBlocked) {
		t.Fatal(err)
	}
}

func TestFollowUpApprovalsAndRecovery(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	must(t, b.policy(a.self.Name, Both))
	must(t, os.WriteFile(filepath.Join(a.path, "share", "NO_EXPORT.txt"), []byte("NO_EXPORT"), 0600))
	file, err := a.queue(b.self.Name, "NO_EXPORT invoice", []string{"NO_EXPORT.txt"})
	must(t, err)
	deliver(t, f.x)
	bFirst := runFollow(t, b)
	if bFirst.Totals.IncomingApprovals != 1 || len(bFirst.Deliveries) != 0 || bFirst.Totals.Received != 0 || strings.Contains(fmt.Sprint(bFirst), file.Message.ID) {
		t.Fatal("an offered digest is not a received attachment", bFirst)
	}
	aFirst := runFollow(t, a)
	if aFirst.Totals.Sent != 0 || aFirst.Totals.Unconfirmed != 1 || aFirst.Deliveries[0].State != "awaiting_peer" {
		t.Fatal(aFirst)
	}
	must(t, b.decide(file.Message.ID, "approve"))
	deliver(t, f.x)
	if got := runFollow(t, b); got.Totals.IncomingApprovals != 0 || got.Totals.Received != 1 || got.Deliveries[0].Direction != "incoming" {
		t.Fatal(got)
	}
	must(t, a.policy(b.self.Name, Send))
	draft, err := a.queue(b.self.Name, "NO_EXPORT draft", nil)
	must(t, err)
	got := runFollow(t, a)
	if got.Totals.Sent != 1 || got.Totals.Unconfirmed != 1 || got.Contacts[0].LastSent != file.Message.ID {
		t.Fatal("draft recorded as sent", got)
	}
	found := false
	for _, v := range got.Deliveries {
		if v.ID == draft.Message.ID && v.Next == "review_approval" {
			found = true
		}
	}
	if !found {
		t.Fatal(got)
	}
	must(t, a.decide(draft.Message.ID, "deny"))
	if x := runFollow(t, a); x.Totals.Sent != 1 || x.Totals.Stopped != 1 || x.Totals.Unconfirmed != 0 {
		t.Fatal(x)
	}
	must(t, a.policy(b.self.Name, Free))
	stopped, err := a.queue(b.self.Name, "NO_EXPORT interrupted", nil)
	must(t, err)
	must(t, os.Remove(a.file("outbox", stopped.Message.ID)))
	got = runFollow(t, a)
	if got.Totals.Stopped != 2 || got.Totals.Unconfirmed != 0 {
		t.Fatal(got)
	}
}

func TestFollowUpFileYesterdayReplyToday(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	var first string
	for i := range 25 {
		id := fmt.Sprintf("%032x", i+1)
		if i == 0 {
			first = id
		}
		storePageEntry(t, a, "sent", Entry{State: "delivered", PeerFingerprint: hash(b.card().Key), Message: Message{ID: id, From: a.self.Name, To: b.self.Name, Created: int64(100 + i), Text: "NO_EXPORT", Files: []Attachment{{Name: "NO_EXPORT.md", Bytes: []byte("NO_EXPORT")}}}})
	}
	post := func(when int64, reply string) string {
		return storePageEntry(t, a, "inbox", Entry{State: "received", PeerFingerprint: hash(b.card().Key), ReceivedAt: when, Message: Message{ID: randomID(), From: b.self.Name, To: a.self.Name, Created: 1, Text: "NO_EXPORT", ReplyTo: reply}})
	}
	post(201, first)
	last := post(202, first)
	post(203, "")
	full := runFollow(t, a)
	v := full.Deliveries[0]
	if v.ID != first || v.LastReply != last || v.LinkedReplies != 2 || v.Updated != 202 || v.Earlier || full.Totals.Sent != 25 {
		t.Fatal(v)
	}
	today := runFollow(t, a, "--since", "200")
	if len(today.Deliveries) != 1 || !today.Deliveries[0].Earlier || today.Deliveries[0].LastReply != last || today.Totals.Sent != 0 || today.Totals.Received != 3 {
		t.Fatal(today)
	}
	seen := map[string]bool{}
	count := 0
	for page := full; ; page = runFollow(t, a, "--after", page.NextAfter) {
		count++
		if page.Totals != full.Totals || len(page.Deliveries) > followPageSize || len(page.Deliveries) == 0 {
			t.Fatal("lost page")
		}
		for _, row := range page.Deliveries {
			if seen[row.ID] {
				t.Fatal("duplicate")
			}
			seen[row.ID] = true
		}
		if page.NextAfter == "" {
			break
		}
	}
	if count != 3 || len(seen) != 25 {
		t.Fatal(count, len(seen))
	}
	post(204, "")
	if _, err := a.followUp(t.Context(), followInput{After: messageRef(full.NextAfter)}); !errors.Is(err, errFollowCursor) {
		t.Fatal("shortened the list during paging", err)
	}
}

func TestFollowUpScopeAndOptions(t *testing.T) {
	host := identityChat(t)
	a, b, c := newOwned(t, "builder"), newOwned(t, "review"), newOwned(t, "another")
	ctx := t.Context()
	ownName(t, b, "复核")
	ownName(t, c, "复核")
	root := privateSendTest(t, b, "@builder", PrivateTaskInput{Op: "assign", Text: "NO_EXPORT Assignment"})
	copyTaskEvent(t, b, a, root)
	if _, err := a.followUp(ctx, followInput{}); !errors.Is(err, errFollowIdentity) {
		t.Fatal(err)
	}
	must(t, host.saveIdentity(a))
	if _, err := b.followUp(ctx, followInput{}); !errors.Is(err, errChatConflict) {
		t.Fatal(err)
	}
	if _, err := b.receivedPage("builder", "", false); !errors.Is(err, errChatConflict) {
		t.Fatal(err)
	}
	if _, err := b.receivedHistory("builder", randomID()); !errors.Is(err, errChatConflict) {
		t.Fatal(err)
	}
	if _, err := a.followUp(ctx, followInput{Peer: "复核"}); !errors.Is(err, errAmbiguous) {
		t.Fatal(err)
	}
	got := runFollow(t, a, "@review")
	if got.Totals.Tasks != 1 || got.Tasks[0].Next != "review_assignment" || got.Tasks[0].ID != root.TaskID || got.Totals.Received != 0 || got.Contacts[0].DisplayName != "复核" {
		t.Fatal(got)
	}
	if runFollow(t, a, "@another").Totals != (followTotals{}) {
		t.Fatal("task leaked")
	}
	for _, args := range [][]string{{""}, {"--since"}, {"--since", "0"}, {"--since", "-1"}, {"--since", "1", "--since", "1"}, {"--after", ""}, {"--after", "invalid"}, {"--after", "1.abc"}, {"--wrong"}, {"@review", "@another"}} {
		var buf bytes.Buffer
		if err := a.followCommand(ctx, args, &buf); err == nil || buf.Len() != 0 {
			t.Fatal("broadened query", args)
		}
	}
	session, err := probeClient(ctx, a)
	must(t, err)
	defer session.Close()
	for _, args := range []map[string]any{{"peer": ""}, {"peer": nil}, {"since": 0}, {"since": -1}, {"since": nil}, {"since": true}, {"since": time.Now().Add(time.Hour).UnixMilli()}, {"after": ""}, {"after": nil}, {"after": "no"}, {"limit": 1}, {"wake": true}, {"received": true}, {"group_names": nil}, {"group_names": "true"}, {"Group_Names": true}} {
		if invoke(ctx, session, "follow_up", args, new(followResult)) == nil {
			t.Fatal("accepted", args)
		}
	}
	dead, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := a.followUp(dead, followInput{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
