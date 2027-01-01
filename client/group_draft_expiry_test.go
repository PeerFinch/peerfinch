package main

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestGroupDraftApprovalExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := friends(t)
		room := newGroupTest(t, a, "News", b.self.Name)
		x, _ := pipe(t, a, b, false)
		deliver(t, x)
		root := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "Published"})
		deliver(t, x)
		if offeredCopy(t, a, root, b).State != "delivered" {
			t.Fatal("the parent must have reached the other editor")
		}
		must(t, a.policy(b.self.Name, Send))
		edit := offerChange(t, a, GroupInput{
			Action: "send", Group: room.ID, Title: "Issue", Text: "Revision", Parents: []string{root.PostID},
		})
		id := edit.Deliveries[0].ID
		g, err := a.findGroup(room.ID)
		must(t, err)

		// No receiver is running to update the saved receipt. Each read must
		// use the approval deadline without cancelling the pending request.
		check := func(state, head string, count int) {
			t.Helper()
			expired := state == "expired"
			page, err := a.groupDraft(t.Context(), g, GroupDraftQuery{Title: "Issue"})
			must(t, err)
			if page.State != "single" || page.HeadCount != 1 || page.VersionCount != count ||
				len(page.Versions) != 1 || page.Versions[0].PostID != head || !page.Versions[0].Current {
				t.Errorf("expected %s as the only current version at %s, got %d versions and %v", head, state, page.VersionCount, page.Versions)
			}
			// Reading the parent alone checks the revision's off-page receipt.
			for _, post := range []string{edit.PostID, root.PostID} {
				h, err := a.groupHistory(g, post)
				must(t, err)
				if len(h.Messages) != 1 || h.Messages[0].PostID != post {
					t.Fatal("history did not return the selected post", post)
				}
				if !slices.Equal(h.Heads["Issue"], []string{head}) {
					t.Errorf("history lost the current version at %s for %s: %v", state, post, h.Heads)
				}
				if post == edit.PostID {
					row := h.Messages[0]
					if row.Unpublished != expired || row.Text != "Revision" || len(row.Deliveries) != 1 || row.Deliveries[0].State != state {
						t.Errorf("wrong revision receipt at %s: %+v", state, row)
					}
				}
			}
			rows, err := pendingRows(a, time.Now())
			must(t, err)
			if len(rows) != 1 || rows[0].ID != id || rows[0].Review == nil {
				t.Fatal("missing pending review", id)
			}
			r := rows[0]
			if r.Expired != expired || r.Closed != expired || r.Review.State != state {
				t.Errorf("expected %s, got pending expired=%t closed=%t review=%s", state, r.Expired, r.Closed, r.Review.State)
			}
		}
		time.Sleep(24*time.Hour - time.Millisecond)
		check("awaiting_owner", edit.PostID, 2)
		time.Sleep(time.Millisecond)
		check("expired", root.PostID, 1)
		q := GroupDraftQuery{Title: "Issue", PostID: messageRef(edit.PostID)}
		if page, err := a.groupDraft(t.Context(), g, q); !errors.Is(err, errDraftVersion) || len(page.Versions) != 0 {
			t.Error("the expired revision was available by post ID", err)
		}
		if a.checkReferences(g, groupHeader{Title: q.Title, Parents: []string{edit.PostID}}) == nil {
			t.Error("the expired revision was accepted as a parent")
		}
		if !a.regularMessage("pending", id) || a.isCancelled(id) {
			t.Error("lookup removed or cancelled the pending request")
		}
		if a.decide(id, "approve") == nil {
			t.Error("approval succeeded at the deadline")
		}
	})
}

func TestGroupDraftExpiryWithAnotherCopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, c := queueFriends(t)
		room := newGroupTest(t, a, "News", b.self.Name, c.self.Name)
		x, _ := pipe(t, a, b, false)
		deliver(t, x)
		must(t, a.policy(c.self.Name, Send))
		post := offerChange(t, a, GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "Article"})
		g, err := a.findGroup(room.ID)
		must(t, err)
		time.Sleep(24 * time.Hour)
		for _, state := range []string{"queued", "delivered"} {
			if state == "delivered" {
				deliver(t, x)
			}
			h, err := a.groupHistory(g, post.PostID)
			must(t, err)
			if len(h.Messages) != 1 {
				t.Fatal("missing draft history")
			}
			row := h.Messages[0]
			if row.Unpublished || len(row.Deliveries) != 2 || row.Deliveries[0].State != state ||
				row.Deliveries[1].State != "expired" || !slices.Equal(h.Heads["Issue"], []string{post.PostID}) {
				t.Errorf("wrong receipts with one %s copy: %+v", state, row)
			}
			page, err := a.groupDraft(t.Context(), g, GroupDraftQuery{Title: "Issue"})
			must(t, err)
			if page.State != "single" || page.VersionCount != 1 || len(page.Versions) != 1 || page.Versions[0].PostID != post.PostID {
				t.Errorf("one expired approval hid a %s copy: %+v", state, page)
			}
		}
	})
}

func TestGroupDraftApprovalAfterOffer(t *testing.T) {
	checkGroupDraftAfterOffer(t, false)
}

func TestGroupDraftCommentAfterOffer(t *testing.T) {
	checkGroupDraftAfterOffer(t, true)
}

func checkGroupDraftAfterOffer(t *testing.T, reply bool) {
	for _, tc := range []struct {
		name        string
		ownerReview bool
		before      string
		after       string
	}{
		{"both approvals", true, "awaiting_peer", "expired"},
		{"peer approval only", false, "awaiting_peer", "awaiting_peer"},
		{"lost receipt", true, "awaiting_receipt", "awaiting_receipt"},
		{"delivered", true, "delivered", "delivered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := friends(t)
				room := newGroupTest(t, a, "News", b.self.Name)
				x, _ := pipe(t, a, b, false)
				deliver(t, x)
				payload := GroupInput{Action: "send", Group: room.ID, Title: "Issue", Text: "Article"}
				if reply {
					draft := offerChange(t, a, payload)
					deliver(t, x)
					payload = GroupInput{Action: "send", Group: room.ID, ReplyTo: draft.PostID, Text: "Check the date."}
				}
				if tc.ownerReview {
					must(t, a.policy(b.self.Name, Send))
				}
				if tc.before == "awaiting_peer" {
					must(t, b.policy(a.self.Name, Both))
				}
				post := offerChange(t, a, payload)
				id := post.Deliveries[0].ID
				// The first offer is 23 hours after the post. A peer who
				// requires approval still has time when the sender's window ends.
				time.Sleep(23 * time.Hour)
				if tc.ownerReview {
					must(t, a.decide(id, "approve"))
				}
				x, _ = pipe(t, a, b, tc.before == "awaiting_receipt")
				deliver(t, x)
				g, err := a.findGroup(room.ID)
				must(t, err)
				check := func(state string) {
					t.Helper()
					expired := state == "expired"
					h, err := a.groupHistory(g, post.PostID)
					must(t, err)
					if len(h.Messages) != 1 || h.Messages[0].Unpublished != (expired && !reply) ||
						len(h.Messages[0].Deliveries) != 1 || h.Messages[0].Deliveries[0].State != state {
						t.Errorf("expected %s in history, got %v", state, h.Messages)
					}
					if reply {
						q := GroupDraftQuery{Title: "Issue", PostID: messageRef(payload.ReplyTo)}
						for _, discussion := range []bool{false, true} {
							notes, err := a.draftFeedback(t.Context(), g, q, discussion)
							must(t, err)
							if expired {
								if notes.CommentCount != 0 || len(notes.Comments) != 0 {
									t.Error("counted an expired reply", state)
								}
							} else if notes.CommentCount != 1 || len(notes.Comments) != 1 || notes.Comments[0].PostID != post.PostID {
								t.Error("lost an eligible draft reply", state)
							}
						}
						return
					}
					page, err := a.groupDraft(t.Context(), g, GroupDraftQuery{Title: "Issue"})
					must(t, err)
					if expired {
						if page.State != "not_found" || page.VersionCount != 0 || len(page.Versions) != 0 {
							t.Error("expired approval left a draft current", page)
						}
					} else if page.State != "single" || len(page.Versions) != 1 || page.Versions[0].PostID != post.PostID {
						t.Error("lost an active draft", page)
					}
				}
				time.Sleep(time.Hour - time.Millisecond)
				check(tc.before)
				time.Sleep(time.Millisecond)
				check(tc.after)
				if tc.before == "awaiting_peer" {
					must(t, b.decide(id, "approve"))
					deliver(t, x)
				}
				wantReceived := tc.after != "expired"
				if b.regularMessage("inbox", id) != wantReceived {
					t.Error("the projected approval deadline disagreed with actual delivery")
				}
			})
		})
	}
}

func TestGroupDraftCommentApprovalExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b, c := queueFriends(t)
		room := newGroupTest(t, a, "News", b.self.Name, c.self.Name)
		post := func(in GroupInput) GroupChange {
			t.Helper()
			in.Action, in.Group = "send", room.ID
			return offerChange(t, a, in)
		}
		x, _ := pipe(t, a, b, false)
		deliver(t, x)
		root := post(GroupInput{Title: "Issue", Text: "Original"})
		deliver(t, x)
		must(t, a.policy(c.self.Name, Send))
		shared := post(GroupInput{ReplyTo: root.PostID, Text: "Review the schedule?"})
		deliver(t, x)
		if offeredCopy(t, a, shared, b).State != "delivered" {
			t.Fatal("one copy must reach the reviewer")
		}
		must(t, a.policy(b.self.Name, Send))
		unsent := post(GroupInput{ReplyTo: root.PostID, Text: "Review costs instead?"})
		post(GroupInput{ReplyTo: shared.PostID, Text: "Any updates?"})
		g, err := a.findGroup(room.ID)
		must(t, err)
		q := GroupDraftQuery{Title: "Issue", PostID: messageRef(root.PostID)}
		time.Sleep(24*time.Hour - time.Millisecond)
		before, err := a.draftFeedback(t.Context(), g, q, true)
		must(t, err)
		if before.CommentCount != 3 {
			t.Fatal("missing pending local review", before.CommentCount)
		}
		time.Sleep(time.Millisecond)
		for _, discussion := range []bool{false, true} {
			after, err := a.draftFeedback(t.Context(), g, q, discussion)
			must(t, err)
			if after.CommentCount != 1 || len(after.Comments) != 1 || after.Comments[0].PostID != shared.PostID {
				t.Errorf("discussion=%t: want only the partly delivered request, got %d comments", discussion, after.CommentCount)
			}
			if discussion && after.Snapshot == before.Snapshot {
				t.Error("expiry did not invalidate the discussion snapshot")
			}
		}
		h, err := a.groupHistory(g, unsent.PostID)
		must(t, err)
		if len(h.Messages) != 1 || len(h.Messages[0].Deliveries) != 2 {
			t.Fatal("lost local receipt history")
		}
		for _, d := range h.Messages[0].Deliveries {
			if d.State != "expired" || !a.regularMessage("pending", d.ID) || a.isCancelled(d.ID) {
				t.Errorf("read should report expired without cancelling, got %s", d.State)
			}
		}
	})
}
