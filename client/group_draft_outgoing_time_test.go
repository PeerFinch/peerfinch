package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Decode the public CLI response independently. A superseded or unpublished
// version must explicitly say current:false.
type outgoingTimeCopy struct {
	LocalExpired bool   `json:"local_approval_expired"`
	To           string `json:"to"`
	ID           string `json:"id"`
	State        string `json:"state"`
	Uncertain    bool   `json:"delivery_uncertain"`
}

type outgoingTimeVersion struct {
	PostID      string             `json:"post_id"`
	Created     int64              `json:"created"`
	Parents     []string           `json:"parents"`
	Current     *bool              `json:"current"`
	Unpublished bool               `json:"unpublished"`
	Uncertain   bool               `json:"delivery_uncertain"`
	Deliveries  []outgoingTimeCopy `json:"deliveries"`
}

func sendOutgoingTimeDraft(t *testing.T, p *Profile, group string, parents ...string) outgoingTimeVersion {
	t.Helper()
	const filename = "PRIVATE_notes.md"
	must(t, os.WriteFile(filepath.Join(p.path, "share", filename), []byte("PRIVATE_attachment"), 0600))
	post := offerChange(t, p, GroupInput{
		Action: "send", Group: group, Title: "Issue", Parents: parents,
		Text: "PRIVATE_article", Files: []string{filename},
	})
	v := outgoingTimeVersion{PostID: post.PostID, Created: time.Now().UnixMilli(), Parents: parents, Current: new(true)}
	for _, d := range post.Deliveries {
		v.Deliveries = append(v.Deliveries, outgoingTimeCopy{To: d.To, ID: d.ID, State: d.State})
	}
	return v
}

func checkOutgoingTime(t *testing.T, p *Profile, group string, want ...outgoingTimeVersion) {
	t.Helper()
	// Each invocation reopens the named profile. No endpoint or maintenance
	// loop is running to update the saved receipts between reads.
	before := taskHistoryDisk(t, p)
	var out bytes.Buffer
	args := []string{"as", p.self.Name, "group", "draft", group, "--outgoing"}
	err := selectAgent(t.Context(), args, strings.NewReader(`{"title":"Issue"}`), &out)
	if !maps.Equal(before, taskHistoryDisk(t, p)) {
		t.Fatal("outgoing lookup changed the local profile")
	}
	must(t, err)
	for _, hidden := range []string{"PRIVATE_", `"text"`, `"files"`, `"sha256"`} {
		if bytes.Contains(out.Bytes(), []byte(hidden)) {
			t.Fatal("outgoing lookup exposed draft content or attachments", hidden)
		}
	}
	var page struct {
		State        string                `json:"state"`
		Title        string                `json:"title"`
		VersionCount *int                  `json:"version_count"`
		Versions     []outgoingTimeVersion `json:"versions"`
	}
	must(t, json.Unmarshal(out.Bytes(), &page))
	state := "found"
	if len(want) == 0 {
		state = "not_found"
	}
	if page.Title != "Issue" || page.State != state || page.VersionCount == nil || *page.VersionCount != len(want) ||
		page.Versions == nil || len(page.Versions) != len(want) {
		t.Fatalf("expected %s with %d outgoing versions, got %s", state, len(want), &out)
	}
	for _, v := range want {
		i := slices.IndexFunc(page.Versions, func(row outgoingTimeVersion) bool { return row.PostID == v.PostID })
		if i < 0 {
			t.Fatal("lost outgoing version", v.PostID)
		}
		row := page.Versions[i]
		if row.Created != v.Created || !slices.Equal(row.Parents, v.Parents) || row.Current == nil || *row.Current != *v.Current ||
			row.Unpublished != v.Unpublished || row.Uncertain != v.Uncertain || len(row.Deliveries) != len(v.Deliveries) {
			t.Fatalf("wrong version flags or links for %s at %v: %s", v.PostID, time.Now(), &out)
		}
		for _, d := range v.Deliveries {
			if !slices.Contains(row.Deliveries, d) {
				t.Fatalf("expected copy %+v at %v, got %+v", d, time.Now(), row.Deliveries)
			}
		}
	}
}

func TestGroupDraftOutgoingTimeOwnerDeadline(t *testing.T) {
	for _, kind := range []string{"first", "revision"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				useHome(t)
				a, b := newOwned(t, "lin"), newOwned(t, "wang")
				room := newGroupTest(t, a, "News", b.self.Name)
				x, _ := pipe(t, a, b, false)
				deliver(t, x)
				var older []outgoingTimeVersion
				var parents []string
				if kind == "revision" {
					root := sendOutgoingTimeDraft(t, a, room.ID)
					deliver(t, x)
					root.Deliveries[0].State = "delivered"
					root.Current = new(false)
					older, parents = []outgoingTimeVersion{root}, []string{root.PostID}
					time.Sleep(time.Hour)
				}
				must(t, a.policy(b.self.Name, Send))
				draft := sendOutgoingTimeDraft(t, a, room.ID, parents...)
				draft.Deliveries[0].State = "awaiting_owner"
				time.Sleep(24*time.Hour - time.Millisecond)
				checkOutgoingTime(t, a, room.ID, append(older, draft)...)
				time.Sleep(time.Millisecond)
				draft.Deliveries[0].State = "expired"
				draft.Unpublished, draft.Current = true, new(false)
				if kind == "revision" {
					older[0].Current = new(true)
				}
				checkOutgoingTime(t, a, room.ID, append(older, draft)...)
				id := draft.Deliveries[0].ID
				if !a.regularMessage("pending", id) || a.isCancelled(id) {
					t.Fatal("reporting expiry removed or cancelled the approval")
				}
			})
		})
	}
}

func TestGroupDraftOutgoingTimePeerReview(t *testing.T) {
	for _, review := range []string{"peer only", "owner and peer"} {
		t.Run(review, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				useHome(t)
				a, b := newOwned(t, "lin"), newOwned(t, "wang")
				room := newGroupTest(t, a, "News", b.self.Name)
				x, _ := pipe(t, a, b, false)
				deliver(t, x)
				must(t, b.policy(a.self.Name, Both))
				if review == "owner and peer" {
					must(t, a.policy(b.self.Name, Send))
				}
				draft := sendOutgoingTimeDraft(t, a, room.ID)
				id := draft.Deliveries[0].ID
				time.Sleep(23 * time.Hour)
				if review == "owner and peer" {
					must(t, a.decide(id, "approve"))
				}
				deliver(t, x)
				time.Sleep(time.Hour - time.Millisecond)
				draft.Deliveries[0].State = "awaiting_peer"
				checkOutgoingTime(t, a, room.ID, draft)
				// The peer first saw the offer an hour ago. Only a local
				// approval from the original queue time can have expired.
				time.Sleep(time.Millisecond)
				if review == "owner and peer" {
					draft.Deliveries[0].State = "expired"
					draft.Unpublished, draft.Current = true, new(false)
				}
				checkOutgoingTime(t, a, room.ID, draft)
			})
		})
	}
}

func TestGroupDraftOutgoingTimePartialDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		a, b, c := newOwned(t, "lin"), newOwned(t, "wang"), newOwned(t, "qing")
		room := newGroupTest(t, a, "News", b.self.Name, c.self.Name)
		x, _ := pipe(t, a, b, false)
		deliver(t, x)
		must(t, a.policy(c.self.Name, Send))
		draft := sendOutgoingTimeDraft(t, a, room.ID)
		time.Sleep(24*time.Hour - time.Millisecond)
		draft.Deliveries[0].State, draft.Deliveries[1].State = "queued", "awaiting_owner"
		checkOutgoingTime(t, a, room.ID, draft)
		time.Sleep(time.Millisecond)
		draft.Deliveries[1].State = "expired"
		checkOutgoingTime(t, a, room.ID, draft)
		deliver(t, x)
		draft.Deliveries[0].State = "delivered"
		checkOutgoingTime(t, a, room.ID, draft)
		// The recipient has the same title locally but has written no version.
		checkOutgoingTime(t, b, room.ID)
	})
}

func TestGroupDraftOutgoingTimeCancelledAfterLostReceipt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		a, b := newOwned(t, "lin"), newOwned(t, "wang")
		room := newGroupTest(t, a, "News", b.self.Name)
		x, _ := pipe(t, a, b, false)
		deliver(t, x)
		// A copy cancelled before its first offer can safely be ruled out.
		unsent := sendOutgoingTimeDraft(t, a, room.ID)
		must(t, a.cancel(unsent.Deliveries[0].ID))
		unsent.Deliveries[0].State = "cancelled"
		unsent.Unpublished, unsent.Current = true, new(false)
		checkOutgoingTime(t, a, room.ID, unsent)
		time.Sleep(time.Hour)
		must(t, a.policy(b.self.Name, Send))
		draft := sendOutgoingTimeDraft(t, a, room.ID)
		id := draft.Deliveries[0].ID
		time.Sleep(23 * time.Hour)
		must(t, a.decide(id, "approve"))
		x, _ = pipe(t, a, b, true)
		deliver(t, x)
		if !b.regularMessage("inbox", id) {
			t.Fatal("recipient did not save the copy before the acknowledgement was lost")
		}
		time.Sleep(time.Hour - time.Millisecond)
		draft.Deliveries[0].State = "awaiting_receipt"
		checkOutgoingTime(t, a, room.ID, unsent, draft)
		time.Sleep(time.Millisecond)
		draft.Deliveries[0].LocalExpired = true
		checkOutgoingTime(t, a, room.ID, unsent, draft)
		must(t, a.cancel(id))
		draft.Deliveries[0].LocalExpired = false
		draft.Deliveries[0].State = "cancelled"
		draft.Deliveries[0].Uncertain, draft.Uncertain = true, true
		checkOutgoingTime(t, a, room.ID, unsent, draft)
		time.Sleep(24 * time.Hour)
		checkOutgoingTime(t, a, room.ID, unsent, draft)
	})
}

func TestGroupDraftOutgoingTimeAutoWaitingOvernight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		a, b := newOwned(t, "lin"), newOwned(t, "wang")
		room := newGroupTest(t, a, "News", b.self.Name)
		x, _ := pipe(t, a, b, false)
		deliver(t, x)
		draft := sendOutgoingTimeDraft(t, a, room.ID)
		x, _ = pipe(t, a, b, true)
		deliver(t, x)
		if !b.regularMessage("inbox", draft.Deliveries[0].ID) {
			t.Fatal("copy not stored")
		}
		draft.Deliveries[0].State = "awaiting_receipt"
		checkOutgoingTime(t, a, room.ID, draft)
		time.Sleep(32 * time.Hour)
		checkOutgoingTime(t, a, room.ID, draft)
		x, _ = pipe(t, a, b, false)
		deliver(t, x)
		draft.Deliveries[0].State = "delivered"
		checkOutgoingTime(t, a, room.ID, draft)
	})
}
