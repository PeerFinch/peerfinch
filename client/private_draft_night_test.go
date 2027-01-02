package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Keep the temporary home across two simulated days. The first clock's
// cleanups release both receiver and listener locks before the next lookup.
func saveEveningDraft(t *testing.T, title string, afterAcceptance time.Duration) (a, b *Profile, saved privateDraftResult) {
	t.Helper()
	useHome(t)
	synctest.Test(t, func(t *testing.T) {
		a, b = newOwned(t, "lin"), newOwned(t, "wang")
		bindTaskChat(t, a, "abcdeabc-aabb-1111-2233-0123456789ab")
		worker := bindTaskChat(t, b, testChatID)
		worker.state.Dispatch = true
		worker.save(t)
		root := privateSendTest(t, a, "wang", PrivateTaskInput{Op: "assign", Text: "Check the date."})
		deliverPrivateStep(t, a, b, root)
		g, err := b.privateChannel("lin")
		must(t, err)
		accept, err := b.acceptOn(t.Context(), g.latest.Header.ID, root.TaskID, true, nil, g)
		must(t, err)
		claim, err := b.claimOn(t.Context(), g.latest.Header.ID, root.TaskID, g)
		must(t, err)
		if !claim.Claimed {
			t.Fatal("missing evening claim")
		}
		deliverPrivateStep(t, b, a, accept)
		time.Sleep(afterAcceptance)
		saved = runTitledDraft(t, b, root.TaskID, "save", draftTitleJSON(t, title))
	})
	return a, b, saved
}

func overnightDraftChoice(t *testing.T, p *Profile, title, state string) privateDraftChoice {
	t.Helper()
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), []string{"as", p.self.Name, "task", "--draft", "list", "--approved"}, nil, &out))
	var list privateDraftList
	must(t, json.Unmarshal(out.Bytes(), &list))
	if list.State != "found" || len(list.Drafts) != 1 || list.Drafts[0].Title != title || list.Drafts[0].State != state {
		t.Fatalf("expected one titled draft in state %s", state)
	}
	return list.Drafts[0]
}

func TestPrivateDraftOvernightTitleConflict(t *testing.T) {
	const title = "周五集合"
	a, b, saved := saveEveningDraft(t, title, time.Hour)
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(time.UnixMilli(saved.Created).Add(10 * time.Hour)))
		t.Setenv("CODEX_THREAD_ID", testChatID)
		row := overnightDraftChoice(t, b, title, "saved")
		id := row.TaskID
		if row.Peer != "lin" || id != saved.TaskID || row.Created != saved.Created || row.GrantExpires != saved.GrantExpires {
			t.Fatal("lost the original task or grant overnight")
		}
		offline := runTitledDraft(t, b, id, "open", "")
		if offline.Next != "check_listener_and_permissions" || a.running() || b.running() || a.alertRunning() || b.alertRunning() {
			t.Fatal("offline lookup required or launched a receiver")
		}

		leader := bindTaskChat(t, a, "abcdeabc-aabb-1111-2233-0123456789ab")
		worker := bindTaskChat(t, b, testChatID)
		worker.state.Dispatch, worker.state.Started = true, time.Now().UnixMilli()
		worker.save(t)
		before := taskHistoryDisk(t, b)
		var out bytes.Buffer
		err := b.privateTaskCommand(t.Context(), []string{"lin", "--draft", id, "save", "--approved"},
			strings.NewReader(draftTitleJSON(t, "周六集合")), &out)
		if !errors.Is(err, errDraftConflict) || !strings.Contains(err.Error(), "Keep the original") ||
			strings.Contains(err.Error(), "forget") || out.Len() != 0 || !maps.Equal(before, taskHistoryDisk(t, b)) {
			t.Fatal("title conflict changed the original or advised removing it", err)
		}
		if overnightDraftChoice(t, b, title, "saved") != row {
			t.Fatal("title conflict changed the listed draft")
		}
		original := draftTestOp(t, b, id, "open")
		if original.Title != title || original.Next != "ask_owner_to_resume_draft" || original.RequestID != "" {
			t.Fatal("original draft no longer recoverable before begin")
		}
		resumed := draftTestOp(t, b, id, "resume")
		if resumed.Next != "review_before_begin" || resumed.GrantExpires != saved.GrantExpires {
			t.Fatal("resume skipped the start report or changed the grant")
		}
		begin := privateSendTest(t, b, "lin", PrivateTaskInput{Op: "begin", TaskID: id, Text: "Checked the date."})
		deliverPrivateStep(t, b, a, begin)
		ready := draftTestOp(t, b, id, "open")
		if ready.Title != title || ready.Next != "review_before_complete" || !validID.MatchString(ready.RequestID) {
			t.Fatal("missing original draft after start receipt")
		}
		done := privateSendTest(t, b, "lin", PrivateTaskInput{Op: "complete", TaskID: id,
			Text: ready.Text, Evidence: ready.Evidence, RequestID: ready.RequestID})
		deliverPrivateStep(t, b, a, done)
		if r := draftTestOp(t, b, id, "open"); r.ResultDelivery != "delivered" || r.RequestID != "" {
			t.Fatal("missing delivery receipt or prompted another submission")
		}
		draftTestOp(t, b, id, "forget")
		listDraftsTest(t, b, "empty", 0)
		rejectPrivateDraft(t, b, id, "open", errDraftUnavailable)
		leader.enter(t)
		s := privateStatusTest(t, a, "wang", id)
		if s.State != "completed" || s.Summary == nil || s.Summary.Text != original.Text || s.Evidence != original.Evidence {
			t.Fatal("local cleanup lost or changed the delivered result")
		}
	})
}

func TestPrivateDraftOvernightGrantExpiry(t *testing.T) {
	const title = "周五备选"
	a, b, saved := saveEveningDraft(t, title, 18*time.Hour)
	if saved.GrantExpires-saved.Created != (6*time.Hour).Milliseconds() || saved.Expires-saved.Created != (7*24*time.Hour).Milliseconds() {
		t.Fatal("expected a 24-hour grant from acceptance and seven days from first save")
	}
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(time.UnixMilli(saved.Created).Add(10 * time.Hour)))
		t.Setenv("CODEX_THREAD_ID", testChatID)
		row := overnightDraftChoice(t, b, title, "grant_expired")
		id := row.TaskID
		if id != saved.TaskID || row.Expires != saved.Expires || a.running() || b.running() {
			t.Fatal("overnight lookup changed the task, draft expiry or receiver state")
		}
		worker := bindTaskChat(t, b, testChatID)
		worker.state.Dispatch, worker.state.Started = true, time.Now().UnixMilli()
		worker.save(t)
		r := draftTestOp(t, b, id, "open")
		if r.Title != title || r.Next != "grant_expired" || r.RequestID != "" {
			t.Fatal("an expired grant should still allow reading only")
		}
		rejectPrivateDraft(t, b, id, "resume", errDraftResume)
		time.Sleep(time.Until(time.UnixMilli(saved.Expires)) - time.Millisecond)
		draftTestOp(t, b, id, "open")
		time.Sleep(time.Millisecond)
		rejectPrivateDraft(t, b, id, "open", errDraftExpired)
		if overnightDraftChoice(t, b, title, "expired").TaskID != id {
			t.Fatal("expired title no longer identifies the draft for deletion")
		}
		draftTestOp(t, b, id, "forget")
		listDraftsTest(t, b, "empty", 0)
	})
}
