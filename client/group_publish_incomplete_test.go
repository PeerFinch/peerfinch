package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// Decode the public response independently of the server's preview type.
type incompletePreviewCLI struct {
	DiscussionSnapshots map[string]string `json:"discussion_snapshots"`
	GroupID             string            `json:"group_id"`
	GroupName           string            `json:"group_name"`
	Recipients          []string          `json:"recipients"`
	Title               string            `json:"title"`
	Text                string            `json:"text"`
	Parents             []string          `json:"parents"`
	PublishGuard        string            `json:"publish_guard"`
	VisibleOnly         bool              `json:"visible_only"`
	HistoryGaps         []struct {
		PostID string `json:"post_id"`
		Reason string `json:"reason"`
	} `json:"history_gaps"`
}

// Only in-memory transfers connect these temporary agents. All proposals use
// the CLI's JSON contract. The test never fabricates mail or edits its index.
type incompleteGroupCLI struct {
	t             *testing.T
	room          GroupChange
	a, b, c       *Profile
	first, second GroupChange
}

const (
	incompleteTitle    = "Bulletin"
	incompleteOriginal = "Original private wording"
	incompleteRevision = "Revised wording for the whole group."
	incompleteNext     = "The deadline is Thursday."
)

func (f *incompleteGroupCLI) call(p *Profile, input, result any, action string, args ...string) error {
	t := f.t
	t.Helper()
	raw, err := json.Marshal(input)
	must(t, err)
	var out bytes.Buffer
	cmd := append([]string{action, f.room.ID}, args...)
	if err := p.groupCommand(t.Context(), cmd, bytes.NewReader(raw), &out); err != nil {
		if out.Len() != 0 {
			t.Fatal("failed command returned partial output", cmd)
		}
		return err
	}
	if action == "prepare" && bytes.Contains(raw, []byte(`"visible_only":true`)) &&
		bytes.Contains(out.Bytes(), []byte(incompleteOriginal)) {
		t.Fatal("visible-only preview included the unshared original")
	}
	must(t, json.Unmarshal(out.Bytes(), result))
	return nil
}

func (f *incompleteGroupCLI) recipients(author *Profile) []*Profile {
	var peers []*Profile
	for _, p := range []*Profile{f.a, f.b, f.c} {
		if p != nil && p != author {
			peers = append(peers, p)
		}
	}
	return peers
}

func (f *incompleteGroupCLI) deliver(author *Profile, change GroupChange) {
	t := f.t
	t.Helper()
	peers := f.recipients(author)
	if len(change.Deliveries) != len(peers) {
		t.Fatal("wrong audience", change.Deliveries)
	}
	for i, d := range change.Deliveries {
		peer := peers[i]
		if d.To != peer.self.Name || !validID.MatchString(d.ID) || d.State != "awaiting_owner" {
			t.Fatal("missing independent review", d)
		}
		syncTaskCopies(t, author, peer)
		if peer.regularMessage("inbox", d.ID) {
			t.Fatal("delivered without owner approval", d.To)
		}
		must(t, author.decide(d.ID, "approve"))
		syncTaskCopies(t, author, peer)
		if !peer.regularMessage("inbox", d.ID) || offeredCopy(t, author, change, peer).State != "delivered" {
			t.Fatal("missing stored copy or receipt", d.To)
		}
	}
}

func (f *incompleteGroupCLI) reject(p *Profile, action string, body map[string]any) {
	t := f.t
	t.Helper()
	before := mergeRecords(t, p)
	if err := f.call(p, body, new(any), action); err == nil {
		t.Fatal("unexpected success", action, body)
	}
	if !maps.Equal(before, mergeRecords(t, p)) {
		t.Fatal("rejection changed mail, review or outbox", action)
	}
}

func incompleteProposal(text string, parents ...string) map[string]any {
	body := map[string]any{"title": incompleteTitle, "text": text}
	if len(parents) > 0 {
		body["parents"] = parents
	}
	return body
}

func (f *incompleteGroupCLI) preview(p *Profile, body map[string]any, gap string) incompletePreviewCLI {
	f.t.Helper()
	var gaps map[string]string
	if gap != "" {
		gaps = map[string]string{f.first.PostID: gap}
	}
	return f.previewGaps(p, body, gaps)
}

func (f *incompleteGroupCLI) previewGaps(p *Profile, body map[string]any, expected map[string]string) incompletePreviewCLI {
	t := f.t
	t.Helper()
	before := taskHistoryDisk(t, p)
	var review incompletePreviewCLI
	must(t, f.call(p, body, &review, "prepare"))
	if !maps.Equal(before, taskHistoryDisk(t, p)) {
		t.Fatal("preview changed profile", p.self.Name)
	}
	parents, _ := body["parents"].([]string)
	peers := f.recipients(p)
	if review.GroupID != f.room.ID || review.GroupName != f.room.Name || review.Title != body["title"] ||
		review.Text != body["text"] || !slices.Equal(review.Parents, parents) || len(review.Recipients) != len(peers) ||
		!validHash.MatchString(review.PublishGuard) || review.VisibleOnly != (len(expected) > 0) {
		t.Fatal("unexpected proposal", p.self.Name, review)
	}
	for i, peer := range peers {
		if review.Recipients[i] != peer.self.Name {
			t.Fatal("wrong recipients", review.Recipients)
		}
	}
	if len(expected) == 0 && len(review.DiscussionSnapshots) != len(parents) {
		t.Fatal("unexpected ordinary preview", review)
	}
	got := make(map[string]string)
	for _, gap := range review.HistoryGaps {
		got[gap.PostID] = gap.Reason
	}
	if len(review.HistoryGaps) != len(expected) || !maps.Equal(got, expected) {
		t.Fatalf("%s got gaps %v, expected %v", p.self.Name, review.HistoryGaps, expected)
	}
	return review
}

func (f *incompleteGroupCLI) publish(p *Profile, body map[string]any, review incompletePreviewCLI) GroupChange {
	t := f.t
	t.Helper()
	approved := maps.Clone(body)
	approved["publish_guard"] = review.PublishGuard
	var post GroupChange
	must(t, f.call(p, approved, &post, "publish"))
	if !validID.MatchString(post.PostID) || len(post.Deliveries) != len(review.Recipients) {
		t.Fatal("missing publication", post)
	}
	for i, d := range post.Deliveries {
		if d.To != review.Recipients[i] || !validID.MatchString(d.ID) || d.State != "awaiting_owner" {
			t.Fatal("missing per-copy approval", d)
		}
	}
	return post
}

func (f *incompleteGroupCLI) addMember() {
	t := f.t
	t.Helper()
	f.c = newOwned(t, "qing")
	for _, p := range []*Profile{f.a, f.b} {
		must(t, p.policy(f.c.self.Name, Send))
		must(t, f.c.policy(p.self.Name, Send))
	}
	var add GroupChange
	must(t, f.call(f.a, nil, &add, "add", f.c.self.Name))
	f.deliver(f.a, add)
	syncTaskCopies(t, f.b, f.c)
}

func newIncompleteBaseCLI(t *testing.T) *incompleteGroupCLI {
	t.Helper()
	useHome(t)
	f := &incompleteGroupCLI{t: t, a: newOwned(t, "lin"), b: newOwned(t, "wang")}
	f.room = newGroupTest(t, f.a, "News", f.b.self.Name)
	syncTaskCopies(t, f.a, f.b)
	must(t, f.a.policy(f.b.self.Name, Send))
	must(t, f.b.policy(f.a.self.Name, Send))
	root := incompleteProposal(incompleteOriginal)
	f.first = f.publish(f.a, root, f.preview(f.a, root, ""))
	return f
}

func newIncompleteGroupCLI(t *testing.T, joined bool) *incompleteGroupCLI {
	t.Helper()
	f := newIncompleteBaseCLI(t)
	if joined {
		f.deliver(f.a, f.first)
		f.addMember()
	}
	time.Sleep(time.Hour)
	edit := incompleteProposal(incompleteRevision, f.first.PostID)
	f.second = f.publish(f.a, edit, f.preview(f.a, edit, ""))
	f.deliver(f.a, f.second)
	return f
}

// The owner has explicitly reviewed this proposal. Only V3 may be queued.
// The recipient sees the ordinary version envelope with a single V2 parent.
func (f *incompleteGroupCLI) finish(p *Profile, body map[string]any, review incompletePreviewCLI) {
	t := f.t
	t.Helper()
	count := func(who *Profile, folder string) int {
		return len(names(filepath.Join(who.path, folder)))
	}
	before := map[*Profile]int{}
	for _, peer := range f.recipients(p) {
		before[peer] = count(peer, "inbox")
	}
	sent := count(p, "sent")
	third := f.publish(p, body, review)
	f.deliver(p, third)
	replay := maps.Clone(body)
	replay["publish_guard"] = review.PublishGuard
	f.reject(p, "publish", replay)
	if count(p, "sent") != sent+len(before) {
		t.Fatal("queued more than one new copy per recipient")
	}
	for peer, inbox := range before {
		if count(peer, "inbox") != inbox+1 {
			t.Fatal("unexpected delivery beyond V3", peer.self.Name)
		}
		var page GroupHistory
		must(t, f.call(peer, nil, &page, "history", third.PostID))
		if len(page.Messages) != 1 {
			t.Fatal("missing exact V3", peer.self.Name)
		}
		m := page.Messages[0]
		if m.PostID != third.PostID || m.From != p.self.Name || m.Text != incompleteNext ||
			m.Title != incompleteTitle || !slices.Equal(m.Parents, []string{f.second.PostID}) ||
			len(m.Files) != 0 || m.ReplyTo != "" || !slices.Equal(page.Heads[incompleteTitle], []string{third.PostID}) {
			t.Fatal("wrong delivered revision", m)
		}
	}
	// Reconnect to the original author after the new revision. Neither
	// accepting V3 nor recovering this connection should replay V1.
	withoutRoot := f.b
	if f.c != nil {
		withoutRoot = f.c
	}
	syncTaskCopies(t, f.a, withoutRoot)
	first := map[string]any{"title": incompleteTitle, "post_id": f.first.PostID}
	if err := f.call(withoutRoot, first, new(GroupDraftResult), "draft"); !errors.Is(err, errDraftVersion) {
		t.Fatal("an earlier draft became visible after V3", withoutRoot.self.Name, err)
	}
	t.Logf("%s delivered V3 to %v after explicit approval, no earlier copy sent", p.self.Name, review.Recipients)
}

func (f *incompleteGroupCLI) comment(author *Profile, target string) GroupChange {
	t := f.t
	t.Helper()
	note := map[string]any{"reply_to": target, "text": "Please move the deadline to Thursday."}
	var post GroupChange
	must(t, f.call(author, note, &post, "send"))
	f.deliver(author, post)
	return post
}

func TestGroupPublishIncomplete(t *testing.T) {
	for _, scenario := range []string{"deny_first", "expire_first", "join_after_first"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newIncompleteGroupCLI(t, scenario == "join_after_first")
				firstID := f.first.Deliveries[0].ID
				var comment GroupChange
				var editor *Profile
				var firstState string
				switch scenario {
				case "deny_first":
					must(t, f.a.decide(firstID, "deny"))
					firstState, editor = "cancelled", f.a
				case "expire_first":
					time.Sleep(23 * time.Hour)
					firstState, editor = "expired", f.b
				case "join_after_first":
					comment = f.comment(f.c, f.second.PostID)
					firstState, editor = "delivered", f.c
				}
				syncTaskCopies(t, f.a, f.b)
				if f.b.regularMessage("inbox", firstID) != (f.c != nil) {
					t.Fatal("unexpected first-version delivery")
				}
				out := readOutgoingDraftCLI(t, f.a, f.room.ID, incompleteTitle, "")
				if len(out.Versions) != 2 || out.Versions[0].PostID != f.second.PostID || !out.Versions[0].Current ||
					out.Versions[0].Unpublished || len(out.Versions[0].Deliveries) != len(f.second.Deliveries) ||
					out.Versions[1].PostID != f.first.PostID || out.Versions[1].Current || out.Versions[1].Unpublished != (f.c == nil) ||
					len(out.Versions[1].Deliveries) != 1 || out.Versions[1].Deliveries[0].State != firstState {
					t.Fatal("unexpected outgoing versions", out)
				}
				for i, d := range out.Versions[0].Deliveries {
					if d.ID != f.second.Deliveries[i].ID || d.To != f.second.Deliveries[i].To || d.State != "delivered" {
						t.Fatal("unexpected revision receipt", d)
					}
				}
				t.Logf("V1=%s, V2=current and delivered to %d", firstState, len(f.second.Deliveries))
				body := incompleteProposal(incompleteNext, f.second.PostID)
				visible := maps.Clone(body)
				visible["visible_only"] = true
				var chosen incompletePreviewCLI
				for _, p := range append([]*Profile{f.a}, f.recipients(f.a)...) {
					complete := f.c != nil && p != f.c
					wantCount := 1
					if complete {
						wantCount = 2
					}
					before := taskHistoryDisk(t, p)
					var page GroupDraftResult
					must(t, f.call(p, map[string]any{"title": incompleteTitle}, &page, "draft"))
					if page.State != "single" || page.HeadCount != 1 || len(page.Versions) != 1 ||
						page.Versions[0].PostID != f.second.PostID || !page.Versions[0].Current ||
						!slices.Equal(page.Versions[0].Parents, []string{f.first.PostID}) || page.VersionCount != wantCount {
						t.Fatal("unexpected current version", p.self.Name, page)
					}
					q := map[string]any{"title": incompleteTitle, "post_id": f.first.PostID}
					rootErr := f.call(p, q, new(GroupDraftResult), "draft")
					q["post_id"] = f.second.PostID
					var discussion draftCommentsPage
					reviewErr := f.call(p, q, &discussion, "draft", "--discussion")
					if complete {
						must(t, rootErr)
						must(t, reviewErr)
						next := f.preview(p, body, "")
						if discussion.VersionCount != 2 || len(discussion.Comments) != 1 ||
							discussion.Comments[0].PostID != comment.PostID || discussion.Comments[0].From != f.c.self.Name ||
							discussion.Comments[0].ReplyTo != f.second.PostID || next.DiscussionSnapshots[f.second.PostID] != discussion.Snapshot {
							t.Fatal("missing verified discussion or preview", p.self.Name)
						}
						f.reject(p, "prepare", visible)
					} else {
						err := f.call(p, body, new(incompletePreviewCLI), "prepare")
						if !errors.Is(rootErr, errDraftVersion) || !errors.Is(reviewErr, errDraftCommentsHistory) || !errors.Is(err, errDraftCommentsHistory) {
							t.Fatalf("%s V1=%v discussion=%v prepare=%v", p.self.Name, rootErr, reviewErr, err)
						}
						reason := "missing"
						if p == f.a {
							reason = "unpublished"
						}
						next := f.preview(p, visible, reason)
						if p == editor {
							chosen = next
						}
						t.Logf("%s requires explicit visible_only with V1=%s", p.self.Name, reason)
					}
					if !maps.Equal(before, taskHistoryDisk(t, p)) {
						t.Fatal("read or preview changed the profile", p.self.Name)
					}
				}
				f.finish(editor, visible, chosen)
			})
		})
	}
}

func TestGroupPublishIncompleteChanged(t *testing.T) {
	for _, scenario := range []string{"late_parent", "new_comment", "comment_on_missing_parent", "new_revision", "new_member", "parallel"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newIncompleteGroupCLI(t, false)
				body := incompleteProposal(incompleteNext, f.second.PostID)
				visible := maps.Clone(body)
				visible["visible_only"] = true
				review := f.preview(f.b, visible, "missing")
				approved := maps.Clone(visible)
				approved["publish_guard"] = review.PublishGuard
				switch scenario {
				case "late_parent":
					f.deliver(f.a, f.first)
				case "new_comment":
					f.comment(f.a, f.second.PostID)
				case "comment_on_missing_parent":
					f.comment(f.a, f.first.PostID)
				case "new_member":
					f.addMember()
				case "new_revision":
					edit := incompleteProposal("A different revision.", f.second.PostID)
					f.deliver(f.a, f.publish(f.a, edit, f.preview(f.a, edit, "")))
				case "parallel":
					branch := incompleteProposal("A parallel edit.", f.first.PostID)
					branch["branch"] = true
					other := f.publish(f.a, branch, f.preview(f.a, branch, ""))
					f.deliver(f.a, other)
					var page GroupDraftResult
					must(t, f.call(f.b, map[string]any{"title": incompleteTitle}, &page, "draft"))
					if page.State != "parallel" || page.HeadCount != 2 {
						t.Fatal("missing parallel versions", page)
					}
					merge := incompleteProposal(incompleteNext, f.second.PostID, other.PostID)
					merge["visible_only"] = true
					f.reject(f.b, "prepare", merge)
					selected := maps.Clone(visible)
					selected["branch"] = true
					f.reject(f.b, "prepare", selected)
				}
				f.reject(f.b, "publish", approved)
				switch scenario {
				case "late_parent":
					f.reject(f.b, "prepare", visible)
					f.preview(f.b, body, "")
				case "new_comment", "comment_on_missing_parent", "new_member":
					next := f.preview(f.b, visible, "missing")
					if next.PublishGuard == review.PublishGuard {
						t.Fatal("reused stale guard after", scenario)
					}
				default:
					f.reject(f.b, "prepare", visible)
				}
			})
		})
	}
}

func TestGroupPublishIncompleteRequiresApproval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newIncompleteGroupCLI(t, false)
		fresh := map[string]any{"title": "New issue", "text": incompleteNext, "visible_only": true}
		f.reject(f.b, "prepare", fresh)
		body := incompleteProposal(incompleteNext, f.second.PostID)
		visible := maps.Clone(body)
		visible["visible_only"] = true
		review := f.preview(f.b, visible, "missing")
		f.reject(f.b, "publish", visible)
		body["publish_guard"] = review.PublishGuard
		f.reject(f.b, "publish", body)
		changed := maps.Clone(visible)
		changed["publish_guard"] = review.PublishGuard
		changed["text"] = "Different wording."
		f.reject(f.b, "publish", changed)
		changed["text"] = incompleteNext
		changed["publish_guard"] = hash([]byte("not reviewed"))
		f.reject(f.b, "publish", changed)
		visible["branch"] = true
		f.reject(f.b, "prepare", visible)
	})
}

// B has confirmed storage. An outstanding second copy still matters when
// the local sender selects this version as the parent of the next draft.
func TestGroupPublishIncompletePendingParent(t *testing.T) {
	for _, state := range []string{"awaiting_owner", "queued", "awaiting_peer", "awaiting_receipt", "cancelled_after_lost_ack"} {
		t.Run(state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newIncompleteBaseCLI(t)
				f.addMember()
				time.Sleep(time.Hour)
				edit := incompleteProposal(incompleteRevision, f.first.PostID)
				f.second = f.publish(f.a, edit, f.preview(f.a, edit, ""))
				must(t, f.a.decide(f.first.Deliveries[0].ID, "deny"))
				must(t, f.a.decide(f.second.Deliveries[0].ID, "approve"))
				syncTaskCopies(t, f.a, f.b)
				id := f.second.Deliveries[1].ID
				if state != "awaiting_owner" {
					must(t, f.a.decide(id, "approve"))
				}
				want := state
				switch state {
				case "awaiting_peer":
					must(t, f.c.policy(f.a.self.Name, Both))
					deliver(t, historyLink(t, f.a, f.c, false))
				case "awaiting_receipt", "cancelled_after_lost_ack":
					deliver(t, historyLink(t, f.a, f.c, true))
					if !f.c.regularMessage("inbox", id) {
						t.Fatal("missing stored copy after lost acknowledgment")
					}
					if state == "cancelled_after_lost_ack" {
						must(t, f.a.cancelByOwner(t.Context(), id))
						want = "cancelled"
					}
				}
				out := readOutgoingDraftCLI(t, f.a, f.room.ID, incompleteTitle, "")
				if len(out.Versions) != 2 || out.Versions[0].PostID != f.second.PostID || !out.Versions[0].Current ||
					!out.Versions[1].Unpublished || len(out.Versions[0].Deliveries) != 2 ||
					out.Versions[0].Deliveries[0].State != "delivered" || out.Versions[0].Deliveries[1].State != want ||
					out.Versions[0].DeliveryUncertain != (state == "cancelled_after_lost_ack") {
					t.Fatal("wrong parent state", out)
				}
				body := incompleteProposal(incompleteNext, f.second.PostID)
				body["visible_only"] = true
				f.reject(f.a, "prepare", body)
				if state == "cancelled_after_lost_ack" {
					return
				}
				if state == "awaiting_owner" {
					must(t, f.a.decide(id, "approve"))
				}
				if state == "awaiting_peer" {
					must(t, f.c.decide(id, "approve"))
				}
				syncTaskCopies(t, f.a, f.c)
				if offeredCopy(t, f.a, f.second, f.c).State != "delivered" {
					t.Fatal("still missing C receipt")
				}
				f.preview(f.a, body, "unpublished")
			})
		})
	}
}

// B has the left edit, the merge and its successor. V1 and the right edit
// are still held at A. The missing right edit also descends from V1.
func TestGroupPublishIncompleteMergedHistory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newIncompleteGroupCLI(t, false)
		branch := incompleteProposal("A different deadline.", f.first.PostID)
		branch["branch"] = true
		right := f.publish(f.a, branch, f.preview(f.a, branch, ""))
		merge := incompleteProposal("Combined deadline.", f.second.PostID, right.PostID)
		merged := f.publish(f.a, merge, f.preview(f.a, merge, ""))
		f.deliver(f.a, merged)
		edit := incompleteProposal("A revision after the merge.", merged.PostID)
		head := f.publish(f.a, edit, f.preview(f.a, edit, ""))
		f.deliver(f.a, head)
		body := incompleteProposal(incompleteNext, head.PostID)
		f.reject(f.b, "prepare", body)
		body["visible_only"] = true
		old := f.previewGaps(f.b, body, map[string]string{f.first.PostID: "missing", right.PostID: "missing"})
		f.deliver(f.a, right)
		stale := maps.Clone(body)
		stale["publish_guard"] = old.PublishGuard
		f.reject(f.b, "publish", stale)
		fresh := f.preview(f.b, body, "missing")
		if fresh.PublishGuard == old.PublishGuard {
			t.Fatal("unchanged guard when one branch arrived")
		}
		f.deliver(f.a, f.first)
		stale["publish_guard"] = fresh.PublishGuard
		f.reject(f.b, "publish", stale)
		f.reject(f.b, "prepare", body)
		delete(body, "visible_only")
		f.preview(f.b, body, "")
	})
}
