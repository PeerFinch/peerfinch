package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A verified current version can carry the IDs of drafts that have yet to
// reach this member. Only the proposed revision may leave the editor.
func (f mergeFixture) visibleRevision(t *testing.T, parents ...string) GroupInput {
	t.Helper()
	h := groupHeader{Kind: "post", ID: f.room.ID, Revision: 1, Nonce: randomID(), Title: "Weekly", Parents: parents}
	id := storeThreadPost(t, f.editor, f.owner, h, "PRIVATE_existing")
	return GroupInput{Action: "prepare", Group: f.room.ID, Title: h.Title, Text: "Full revised text", Parents: []string{id}, VisibleOnly: true}
}

func TestGroupPublishVisibleToolAndCLI(t *testing.T) {
	f := newMergeFixture(t, true)
	ids := []string{randomID(), randomID()}
	slices.Sort(ids)
	in := f.visibleRevision(t, ids[1], ids[0])
	client, err := probeClient(t.Context(), f.editor)
	must(t, err)
	defer client.Close()
	before := mergeRecords(t, f.editor)
	body := `"title":"Weekly","text":"` + in.Text + `","parents":["` + in.Parents[0] + `"]`
	group := `"group":"` + in.Group + `",`
	for _, opt := range []string{
		`"visible_only":false`, `"visible_only":null`, `"visible_only":1`, `"visible_only":"true"`,
		`"VISIBLE_ONLY":true`, `"visible_only":true,"visible_only":true`, `"visible_only":false,"visible_only":true`,
		`"visible_only":true,"history_gaps":[]`, `"visible_only":true,"branch":false`, `"visible_only":true,"reply_to":""`,
	} {
		raw := body + "," + opt + "}"
		var out bytes.Buffer
		if err := f.editor.groupCommand(t.Context(), []string{"prepare", in.Group}, strings.NewReader("{"+raw), &out); err == nil || out.Len() != 0 {
			t.Fatal("invalid CLI option", opt)
		}
		rejectDraftTool(t, client, "{"+group+`"action":"prepare",`+raw)
		rejectDraftTool(t, client, "{"+group+`"action":"send","text":"do not send",`+opt+"}")
	}
	rejectDraftTool(t, client, "{"+group+`"action":"prepare","action":"send","text":"do not send","visible_only":true}`)
	rejectDraftTool(t, client, "{"+group+`"action":"history","visible_only":false}`)
	var cli, tool publicationPreview
	var out bytes.Buffer
	must(t, f.editor.groupCommand(t.Context(), []string{"prepare", in.Group}, strings.NewReader("{"+body+`,"visible_only":true}`), &out))
	must(t, json.Unmarshal(out.Bytes(), &cli))
	must(t, invoke(t.Context(), client, "group", in, &tool))
	want := []publicationGap{{ids[0], "missing"}, {ids[1], "missing"}}
	if !maps.Equal(before, mergeRecords(t, f.editor)) || !reflect.DeepEqual(cli, tool) || !tool.VisibleOnly ||
		!slices.Equal(tool.HistoryGaps, want) || tool.DiscussionSnapshots[in.Parents[0]] == "" ||
		!validHash.MatchString(tool.PublishGuard) || strings.Contains(out.String(), "PRIVATE_") {
		t.Fatal("wrong visible-only preview", cli, tool)
	}
	in.Action, in.PublishGuard = "publish", messageRef(tool.PublishGuard)
	var result GroupChange
	must(t, invoke(t.Context(), client, "group", in, &result))
	if len(result.Deliveries) != 2 || !validID.MatchString(result.PostID) {
		t.Fatal("unexpected recipients", result)
	}
	for _, d := range result.Deliveries {
		mail, ok := f.editor.verifiedMail("sent", d.ID)
		h, text, parsed := parseGroup(mail.Message.Text)
		if !ok || !parsed || d.State != "awaiting_owner" || text != in.Text || !slices.Equal(h.Parents, in.Parents) {
			t.Fatal("bad outgoing revision", d)
		}
		for _, private := range []string{"visible_only", "history_gaps", tool.PublishGuard, ids[0], ids[1], "PRIVATE_"} {
			if strings.Contains(mail.Message.Text, private) {
				t.Fatal("private preview data leaked to recipient")
			}
		}
	}
	f.reject(t, in)
}

func TestGroupPublishVisibleLinkedReplies(t *testing.T) {
	f := newMergeFixture(t, false)
	gap := randomID()
	in := f.visibleRevision(t, gap)
	for _, target := range []string{gap, in.Parents[0]} {
		for range 2 {
			value, err := f.editor.groupAction(t.Context(), in)
			must(t, err)
			approved := in
			approved.Action, approved.PublishGuard = "publish", messageRef(value.(publicationPreview).PublishGuard)
			h := groupHeader{Kind: "post", ID: f.room.ID, Revision: 1, Nonce: randomID(), ReplyTo: target}
			target = storeThreadPost(t, f.editor, f.owner, h, "A new linked comment")
			f.reject(t, approved)
		}
	}
}

func TestGroupPublishVisibleUnconfirmedReply(t *testing.T) {
	f := newMergeFixture(t, false)
	in := f.visibleRevision(t, randomID())
	reply := offerChange(t, f.editor, GroupInput{Action: "send", Group: f.room.ID, ReplyTo: in.Parents[0], Text: "Is this ready?"})
	id := reply.Deliveries[0].ID
	f.reject(t, in)
	must(t, f.editor.decide(id, "approve"))
	deliver(t, historyLink(t, f.editor, f.owner, true))
	if !f.owner.regularMessage("inbox", id) || offeredCopy(t, f.editor, reply, f.owner).State != "awaiting_receipt" {
		t.Fatal("expected an unconfirmed comment after delivery")
	}
	f.reject(t, in)
	must(t, f.editor.cancel(id))
	f.reject(t, in)
}

func TestGroupPublishVisibleDenialRequiresFreshGuard(t *testing.T) {
	f := newMergeFixture(t, false)
	in := f.visibleRevision(t, randomID())
	for range 2 {
		value, err := f.editor.groupAction(t.Context(), in)
		must(t, err)
		approved := in
		approved.Action, approved.PublishGuard = "publish", messageRef(value.(publicationPreview).PublishGuard)
		post := offerChange(t, f.editor, approved)
		must(t, f.editor.decide(post.Deliveries[0].ID, "deny"))
		f.reject(t, approved)
	}
}

func TestGroupPublishVisibleRejectsInvalidHistory(t *testing.T) {
	for _, damage := range []string{"wrong_title", "duplicate", "hidden", "no_original", "cycle"} {
		t.Run(damage, func(t *testing.T) {
			f := newMergeFixture(t, false)
			h := groupHeader{Kind: "post", ID: f.room.ID, Revision: 1, Nonce: randomID(), Title: "Weekly"}
			pin := hash(f.owner.card().Key)
			id := h.postID(pin)
			in := f.visibleRevision(t, id, randomID())
			switch damage {
			case "wrong_title":
				h.Title = "Another"
			case "duplicate":
				storeThreadPost(t, f.editor, f.owner, h, "Competing original")
			case "hidden":
				h.Revision++
			case "cycle":
				other := h
				other.Nonce, other.Parents = randomID(), []string{id}
				h.Parents = []string{other.postID(pin)}
				storeThreadPost(t, f.editor, f.owner, other, "Second")
			}
			storeThreadPost(t, f.editor, f.owner, h, "Original")
			if damage == "no_original" {
				g, err := f.editor.findGroup(f.room.ID)
				must(t, err)
				events, err := f.editor.visibleGroupEvents(g)
				must(t, err)
				e, ok := uniqueGroupPost(events, id)
				if !ok {
					t.Fatal("missing ancestor index")
				}
				must(t, os.Remove(f.editor.file("inbox", e.InboxID)))
			}
			f.reject(t, in)
		})
	}
}

func TestGroupPublishVisibleVerifyUnpublishedCopies(t *testing.T) {
	f := newMergeFixture(t, true)
	old := offerChange(t, f.editor, GroupInput{Action: "send", Group: f.room.ID, Title: "Weekly", Text: "PRIVATE_first"})
	for _, d := range old.Deliveries {
		must(t, f.editor.decide(d.ID, "deny"))
	}
	in := f.visibleRevision(t, old.PostID)
	value, err := f.editor.groupAction(t.Context(), in)
	must(t, err)
	review := value.(publicationPreview)
	if !slices.Equal(review.HistoryGaps, []publicationGap{{old.PostID, "unpublished"}}) {
		t.Fatal("wrong gap", review)
	}
	// A valid but different second copy cannot prove the same version.
	mail := offeredCopy(t, f.editor, old, f.helper)
	mail.Message.Text += " changed"
	storePageEntry(t, f.editor, "sent", mail)
	f.reject(t, in)
	in.Action, in.PublishGuard = "publish", messageRef(review.PublishGuard)
	f.reject(t, in)
}
