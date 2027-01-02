package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// Prepare and publish are separate operations, so an older client cannot
// turn a request for a preview into a send. The approval stays in this chat.
const maxPublishInput = MaxText*6 + 4096

var (
	errPublishInput    = errors.New("use group prepare with the exact group ID, title, full text and selected parents. Publish the same input with its publish_guard only after approval. Never fall back to send")
	errPublishAudience = errors.New("someone joined after the selected version. Share the new audience and full draft with the owner using group prepare before publishing. Nothing queued")
	errPublishChanged  = errors.New("the group, draft, linked discussion or proposed text no longer matches the preview. Nothing queued. Review the changes with the owner before preparing again")
	errPublishParents  = errors.New("check the exact title, versions and comments again. Use the one current post_id, every current post_id for a merge, or branch=true for an explicitly chosen older or parallel draft. Nothing queued")
	errPublishTask     = errors.New("a first draft with reply_to must quote the verified, finished task summary exactly. Check task status and summary.post_id. Nothing queued")
	errPublishReceiver = errors.New("refresh the existing receiver with this version before publishing. Nothing queued. Review the draft again")
)

type draftPublishState struct {
	Heads    []string
	Versions map[string]string
}

type publicationPreview struct {
	GroupID             string            `json:"group_id"`
	GroupName           string            `json:"group_name"`
	Recipients          []string          `json:"recipients"`
	Title               string            `json:"title"`
	Text                string            `json:"text"`
	Parents             []string          `json:"parents,omitempty"`
	VisibleOnly         bool              `json:"visible_only,omitempty"`
	HistoryGaps         []publicationGap  `json:"history_gaps,omitempty"`
	Branch              bool              `json:"branch,omitempty"`
	ReplyTo             string            `json:"reply_to,omitempty"`
	DiscussionSnapshots map[string]string `json:"discussion_snapshots,omitempty"`
	PublishGuard        string            `json:"publish_guard"`
	Source              string            `json:"source_notice"`
}

func parsePublication(raw []byte, in *GroupInput, tool bool) error {
	fields := strictInputFields(raw, maxPublishInput, in)
	if fields == nil {
		return errPublishInput
	}
	if tool {
		if fields["action"] == nil || fields["group"] == nil {
			return errPublishInput
		}
		delete(fields, "action")
		delete(fields, "group")
	}
	if !fields.only("title", "text", "parents", "reply_to", "branch", "visible_only", "publish_guard") ||
		fields["title"] == nil || fields["text"] == nil ||
		fields["visible_only"] != nil && !in.VisibleOnly ||
		fields["branch"] != nil && !in.Branch || fields["reply_to"] != nil && in.ReplyTo == "" ||
		in.Action != "prepare" && in.Action != "publish" {
		return errPublishInput
	}
	return in.validatePublication()
}

func (in GroupInput) validatePublication() error {
	if in.Action != "prepare" && in.Action != "publish" {
		if in.Branch || in.VisibleOnly || in.PublishGuard != "" {
			return errPublishInput
		}
		return nil
	}
	if !validID.MatchString(in.Group) || !groupLabel(in.Title) || strings.TrimSpace(in.Text) == "" || len(in.Text) > MaxText ||
		len(in.Parents) > maxGroupMembers || (in.Branch && len(in.Parents) != 1) ||
		in.VisibleOnly && (len(in.Parents) != 1 || in.Branch) ||
		in.ReplyTo != "" && (len(in.Parents) != 0 || !validID.MatchString(in.ReplyTo)) ||
		in.MergeGuard != "" || in.Action == "prepare" && in.PublishGuard != "" ||
		in.Action == "publish" && !validHash.MatchString(string(in.PublishGuard)) ||
		in.Name != "" || in.Task != nil || in.Members != nil || in.Draft != nil || in.Query != nil || in.Before != "" || in.PostID != "" || in.Thread != "" || in.Files != nil || in.Mentions != nil {
		return errPublishInput
	}
	for i, id := range in.Parents {
		if !validID.MatchString(id) || slices.Contains(in.Parents[:i], id) {
			return errPublishInput
		}
	}
	return nil
}

func (state draftPublishState) matches(in GroupInput) bool {
	if in.Branch {
		return state.Versions[in.Parents[0]] != "" && !sameMergeParents(in.Parents, state.Heads)
	}
	return sameMergeParents(in.Parents, state.Heads)
}

func (p *Profile) preparePublication(ctx context.Context, g *groupState, in GroupInput) (publicationPreview, error) {
	var empty publicationPreview
	if g == nil || g.privatePeer != "" || g.taskProjection != nil || g.status != "active" || g.latest.Header.ID != in.Group || len(g.active) < 2 {
		return empty, errPublishChanged
	}
	if err := in.validatePublication(); err != nil {
		return empty, err
	}
	h := g.latest.Header
	proposed := groupHeader{ID: h.ID, Kind: "post", Revision: h.Revision, Nonce: randomID(), Title: in.Title, ReplyTo: in.ReplyTo, Parents: in.Parents}
	if !proposed.valid(p.self.Name, hash(p.card().Key), in.Text, 0) || len(proposed.encode(in.Text)) > MaxText {
		return empty, errPublishInput
	}
	// The full set of current and superseded versions is captured by the
	// same title scan used for reading. Do not rely on one page of results.
	var state draftPublishState
	if _, err := p.readGroupDraft(ctx, g, GroupDraftQuery{Title: in.Title}, nil, &state); err != nil {
		return empty, err
	}
	if !state.matches(in) {
		return empty, errPublishParents
	}
	if in.ReplyTo != "" {
		events, err := p.visibleGroupEvents(g)
		if err != nil {
			return empty, err
		}
		first := GroupMessage{ReplyTo: in.ReplyTo, Text: in.Text}
		if p.verifiedDraftFinish(ctx, g, events, draftPostPositions(events), first, h.Revision) == nil {
			return empty, errPublishTask
		}
	}
	out := publicationPreview{GroupID: h.ID, GroupName: h.Name, Title: in.Title, Text: in.Text, Parents: in.Parents, Branch: in.Branch, ReplyTo: in.ReplyTo,
		DiscussionSnapshots: map[string]string{}, Source: "Preview only. Check any discussions reviewed against discussion_snapshots. Show this group, all recipients, chosen versions and full text. After explicit approval use publish with the same input and publish_guard once. Stop on change. Never retry via send."}
	var visible *visiblePublication
	if in.VisibleOnly {
		visible = newVisiblePublication(g, state.Versions)
	}
	for _, id := range in.Parents {
		discussion, err := p.readDraftFeedback(ctx, g, GroupDraftQuery{Title: in.Title, PostID: messageRef(id)}, true, visible)
		if err != nil {
			return empty, err
		}
		if discussion.DeliveryUncertain {
			return empty, errPublishChanged
		}
		out.DiscussionSnapshots[id] = discussion.Snapshot
	}
	if visible != nil {
		if len(visible.gaps) == 0 {
			return empty, errPublishVisible
		}
		slices.SortFunc(visible.gaps, func(a, b publicationGap) int { return strings.Compare(a.PostID, b.PostID) })
		out.VisibleOnly, out.HistoryGaps, out.Source = true, visible.gaps, visiblePublicationNotice
	}
	if err := p.checkMergeRoster(g); err != nil {
		return empty, err
	}
	for _, m := range p.groupInfo(g).Members {
		if m.Self {
			continue
		}
		if !m.CanMessage {
			return empty, errPublishChanged
		}
		out.Recipients = append(out.Recipients, m.Name)
	}
	if len(out.Recipients) != len(g.active)-1 {
		return empty, errPublishChanged
	}
	if err := p.groupReadIdentity(); err != nil {
		return empty, err
	}
	// No stored approvals, message bodies or new trust relationship. Bind the
	// current sender and membership periods as well as the complete proposal.
	raw, err := json.Marshal([]any{"peerfinch/draft-publish/v1", hash(p.card().Key), h.Revision, g.active, out, state})
	if err != nil {
		return empty, err
	}
	out.PublishGuard = hash(raw)
	return out, ctx.Err()
}

func (p *Profile) verifyPublication(ctx context.Context, g *groupState, in GroupInput) error {
	page, err := p.preparePublication(ctx, g, in)
	if err != nil || page.PublishGuard == "" || page.PublishGuard != string(in.PublishGuard) {
		return errPublishChanged
	}
	running, err := p.receiverRunning()
	if err != nil {
		return err
	}
	if running && reviewVersion(p) != version {
		return errPublishReceiver
	}
	return ctx.Err()
}
