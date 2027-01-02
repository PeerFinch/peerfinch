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

// Exercise the CLI selection path. No stdin, no task briefs or draft fields
// in the JSON, and no writes to the profile, including an empty profile.
func listDraftsTest(t *testing.T, p *Profile, state string, count int) []privateDraftChoice {
	t.Helper()
	before := taskHistoryDisk(t, p)
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), []string{"as", p.self.Name, "task", "--draft", "list", "--approved"}, nil, &out))
	if !maps.Equal(before, taskHistoryDisk(t, p)) {
		t.Fatal("list changed the profile")
	}
	var v privateDraftList
	must(t, json.Unmarshal(out.Bytes(), &v))
	if v.State != state || v.Drafts == nil || len(v.Drafts) != count || !strings.Contains(v.Source, "Ask which draft") {
		t.Fatalf("bad list state %s, count=%d", v.State, len(v.Drafts))
	}
	var top historyFields
	var rows []historyFields
	must(t, json.Unmarshal(out.Bytes(), &top))
	must(t, json.Unmarshal(top["drafts"], &rows))
	if len(top) != 3 || !top.only("state", "drafts", "source_notice") {
		t.Fatal("unexpected draft list field")
	}
	for i, row := range rows {
		if len(row) != 6 || !row.only("peer", "task_id", "created_at", "expires_at", "grant_expires_at", "state") {
			t.Fatal("unexpected choice fields")
		}
		item := v.Drafts[i]
		if item.Created <= 0 || item.Expires-item.Created != handoffTTL || item.GrantExpires <= item.Created || item.State == "" ||
			!handle.MatchString(item.Peer) || !validID.MatchString(item.TaskID) {
			t.Fatal("invalid draft metadata")
		}
	}
	for _, value := range []string{"周五", "南门", "已核对", "Check the date.", "NO_EXPORT", p.path, hash(p.card().Key)} {
		if strings.Contains(out.String(), value) {
			t.Fatal("list disclosed more than draft metadata")
		}
	}
	return v.Drafts
}

func TestPrivateDraftListApprovalAndScope(t *testing.T) {
	chat := identityChat(t)
	p := newOwned(t, "wang")
	must(t, chat.saveIdentity(p))
	listDraftsTest(t, p, "empty", 0)
	reject := func(args ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := p.privateTaskCommand(t.Context(), args, nil, &out); err == nil || out.Len() != 0 {
			t.Fatal("unexpected list response", args)
		}
	}
	for _, args := range [][]string{
		{"--draft"}, {"--draft", "list"}, {"--draft", "--approved", "list"}, {"--draft", "list", "--approved", "--approved"},
		{"--draft", "list", "--approved", "--text"}, {"lin", "--draft", "list", "--approved"}, {"--draft", "open", "--approved"},
	} {
		reject(args...)
	}
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	reject("--draft", "list", "--approved")
	if _, err := os.Lstat(filepath.Join(p.path, privateDraftDir)); !os.IsNotExist(err) {
		t.Fatal("empty list created an index")
	}
}

func TestPrivateDraftListOriginalChatOnly(t *testing.T) {
	a, b, step := draftTestPair(t, true)
	id := step.TaskID
	save := draftTestOp(t, b.Profile, id, "save")
	one := listDraftsTest(t, b.Profile, "found", 1)[0]
	if one.Peer != "lin" || one.TaskID != id || one.Created != save.Created || one.Expires != save.Expires ||
		one.GrantExpires != save.GrantExpires || one.State != "saved" {
		t.Fatal("wrong original entry")
	}
	a.enter(t)
	listDraftsTest(t, a.Profile, "empty", 0)
	var out bytes.Buffer
	if err := b.privateTaskCommand(t.Context(), []string{"--draft", "list", "--approved"}, nil, &out); err == nil || out.Len() != 0 {
		t.Fatal("another agent read the assignee's choices")
	}
	t.Setenv("CODEX_THREAD_ID", "defabdef-abcd-4321-2233-0123456789ab")
	other, err := detectChat("")
	must(t, err)
	must(t, other.remember(b.Profile))
	listDraftsTest(t, b.Profile, "empty", 0)
	b.enter(t)
	// Replace only temporary fixture bytes. List must not open or parse the
	// body or original mail, even when these records are unavailable.
	key := b.draftKey(b.state.Session, "lin", id)
	note := b.file(privateDraftDir, key)
	original, err := os.ReadFile(note)
	must(t, err)
	must(t, os.WriteFile(note, []byte("NO_EXPORT incomplete body"), 0600))
	sent := b.file("sent", step.Deliveries[0].ID)
	event, err := os.ReadFile(sent)
	must(t, err)
	must(t, os.WriteFile(sent, []byte("NO_EXPORT incomplete mail"), 0600))
	if got := listDraftsTest(t, b.Profile, "found", 1)[0]; got != one {
		t.Fatal("list consulted a message body")
	}
	rejectPrivateDraft(t, b.Profile, id, "open", errDraftUnavailable)
	must(t, os.WriteFile(note, original, 0600))
	must(t, os.WriteFile(sent, event, 0600))
	draftTestOp(t, b.Profile, id, "open")
}

func TestPrivateDraftListMultiplePeersAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, b, step := draftTestPair(t, true)
		id := step.TaskID
		first := draftTestOp(t, b.Profile, id, "save")
		_ = newOwned(t, "unrelated")
		sender := newOwned(t, "mei")
		time.Sleep(3 * time.Minute)
		root := privateSendTest(t, sender, "wang", PrivateTaskInput{Op: "assign", Text: "NO_EXPORT second brief"})
		deliverPrivateStep(t, sender, b.Profile, root)
		g, err := b.privateChannel("@mei")
		must(t, err)
		_, err = b.acceptOn(t.Context(), g.latest.Header.ID, root.TaskID, true, nil, g)
		must(t, err)
		c, err := b.claimOn(t.Context(), g.latest.Header.ID, root.TaskID, g)
		must(t, err)
		if !c.Claimed {
			t.Fatal("missing second claim")
		}
		run := func(op string) {
			t.Helper()
			var out bytes.Buffer
			must(t, b.privateTaskCommand(t.Context(), []string{"@mei", "--draft", root.TaskID, op, "--approved"}, strings.NewReader(draftTestInput), &out))
		}
		run("save")
		rows := listDraftsTest(t, b.Profile, "multiple_matches", 2)
		if rows[0].Peer != "mei" || rows[0].TaskID != root.TaskID || rows[1].Peer != "lin" || rows[1].TaskID != id ||
			rows[0].Created <= rows[1].Created || rows[0].State != "saved" || rows[1].State != "saved" {
			t.Fatal("wrong draft selection")
		}
		_, err = b.privateTaskAction(t.Context(), "mei", PrivateTaskInput{Op: "stop", TaskID: root.TaskID})
		must(t, err)
		if listDraftsTest(t, b.Profile, "multiple_matches", 2)[0].State != "no_current_grant" {
			t.Fatal("stopped grant listed as current")
		}
		must(t, b.policy("mei", Blocked))
		if listDraftsTest(t, b.Profile, "multiple_matches", 2)[0].State != "unavailable" {
			t.Fatal("blocked contact still available")
		}
		run("forget")
		time.Sleep(time.Until(time.UnixMilli(first.GrantExpires)))
		if r := listDraftsTest(t, b.Profile, "found", 1)[0]; r.State != "grant_expired" || r.TaskID != id {
			t.Fatal("grant expiry hidden")
		}
		time.Sleep(time.Until(time.UnixMilli(first.Expires)))
		if listDraftsTest(t, b.Profile, "found", 1)[0].State != "expired" {
			t.Fatal("draft expiry hidden")
		}
		draftTestOp(t, b.Profile, id, "forget")
		listDraftsTest(t, b.Profile, "empty", 0)
	})
}

func TestPrivateDraftListIndexIntegrity(t *testing.T) {
	_, b, step := draftTestPair(t, true)
	id := step.TaskID
	saved := draftTestOp(t, b.Profile, id, "save")
	key := b.draftKey(b.state.Session, "lin", id)
	file := filepath.Join(b.privateDraftIndexDir(b.state.Session), key+".json")
	var entry privateDraftIndexEntry
	must(t, laterLoad(file, 2048, &entry))
	entry.Peer = "other"
	must(t, writeJSON(file, entry))
	before := taskHistoryDisk(t, b.Profile)
	var out bytes.Buffer
	if err := b.privateDraftCommandForListTest(t.Context(), &out); !errors.Is(err, errDraftList) || out.Len() != 0 || !maps.Equal(before, taskHistoryDisk(t, b.Profile)) {
		t.Fatal("unverified index returned a row or changed the profile")
	}
	// An older unindexed note stays available by exact ID. Only an explicit
	// save of the same content can add metadata, without extending access.
	must(t, os.Remove(file))
	listDraftsTest(t, b.Profile, "empty", 0)
	draftTestOp(t, b.Profile, id, "open")
	if r := draftTestOp(t, b.Profile, id, "save"); !r.Reused || r.Expires != saved.Expires {
		t.Fatal("changed original draft")
	}
	listDraftsTest(t, b.Profile, "found", 1)
	must(t, os.Remove(b.file(privateDraftDir, key)))
	listDraftsTest(t, b.Profile, "empty", 0)
}

func (p *Profile) privateDraftCommandForListTest(ctx context.Context, out *bytes.Buffer) error {
	return p.privateTaskCommand(ctx, []string{"--draft", "list", "--approved"}, nil, out)
}

func TestPrivateDraftListParallelSaveAndForget(t *testing.T) {
	_, b, step := draftTestPair(t, true)
	id := step.TaskID
	draftTestOp(t, b.Profile, id, "save")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	if err := b.privateDraftCommandForListTest(ctx, &out); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatal("cancelled list returned output")
	}
	start := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		<-start
		for range 12 {
			for _, op := range []string{"forget", "save"} {
				var out bytes.Buffer
				if err := b.privateTaskCommand(t.Context(), []string{"lin", "--draft", id, op, "--approved"}, strings.NewReader(draftTestInput), &out); err != nil {
					done <- err
					return
				}
			}
		}
		done <- nil
	}()
	close(start)
	for range 24 {
		var raw bytes.Buffer
		must(t, b.privateDraftCommandForListTest(t.Context(), &raw))
		var list privateDraftList
		must(t, json.Unmarshal(raw.Bytes(), &list))
		if !(list.State == "empty" && len(list.Drafts) == 0 || list.State == "found" && len(list.Drafts) == 1 && list.Drafts[0].TaskID == id) {
			t.Fatal("partial draft index")
		}
	}
	must(t, <-done)
	listDraftsTest(t, b.Profile, "found", 1)
}
