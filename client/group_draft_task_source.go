package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
)

// These three shared identifiers describe a link. No task text, local copy
// identifier, approval or claim about the outcome of a review is implied.
type draftTaskSource struct {
	TaskID       string `json:"task_id"`
	FirstPostID  string `json:"first_post_id"`
	FinishPostID string `json:"finish_post_id"`
}

// Never collapse competing copies before resolving a parent or a reply.
func draftPostPositions(events []groupEvent) map[string]int {
	pos := make(map[string]int, len(events))
	for i, e := range events {
		id := e.postID()
		if pos[id] != 0 {
			pos[id] = -1
		} else {
			pos[id] = i + 1
		}
	}
	return pos
}

// A separate, explicit lookup keeps normal draft and comment reads scoped
// to the selected article. A nil result means no unique source was verified.
func (p *Profile) readDraftTaskSource(ctx context.Context, g *groupState, q GroupDraftQuery) (*draftTaskSource, error) {
	if g == nil || g.privatePeer != "" || g.taskProjection != nil || q.PostID == "" || q.ListFiles || q.validate() != nil {
		return nil, errGroupDraftInput
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := p.groupReadIdentity(); err != nil {
		return nil, err
	}
	events, err := p.visibleGroupEvents(g)
	if err != nil {
		return nil, err
	}
	pos := draftPostPositions(events)
	lineage, err := draftLineage(ctx, events, pos, q)
	if err != nil {
		return nil, err
	}
	// One common ancestor can be reached by both parents of a merge. Two
	// independent first versions do not identify a unique source post.
	var first GroupMessage
	roots := 0
	var reader verifiedMailReader
	for id := range lineage {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m, err := p.readGroupMessage(events[pos[id]-1], g, nil, &reader)
		if err != nil || m.Unpublished || slices.ContainsFunc(m.Deliveries, func(d GroupDelivery) bool { return d.DeliveryUncertain }) {
			return nil, errDraftCommentsHistory
		}
		if len(m.Parents) == 0 {
			roots++
			first = m
		}
	}
	var source *draftTaskSource
	if roots == 1 && first.ReplyTo != "" {
		source = p.linkedDraftTask(ctx, g, events, pos, first)
	}
	if _, err := p.recheckGroupVisibility(g); err != nil {
		return nil, err
	}
	if err := p.groupReadIdentity(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return source, nil
}

// Require an exact first-version reply to the coordinator's accepted
// finish. Plain replies, task IDs in text and links from later edits never
// select a task. Only this one task may contribute to the status check.
func (p *Profile) linkedDraftTask(ctx context.Context, g *groupState, events []groupEvent, pos map[string]int, first GroupMessage) *draftTaskSource {
	if pos[first.PostID] <= 0 {
		return nil
	}
	return p.verifiedDraftFinish(ctx, g, events, pos, first, events[pos[first.PostID]-1].Header.Revision)
}

func (p *Profile) verifiedDraftFinish(ctx context.Context, g *groupState, events []groupEvent, pos map[string]int, first GroupMessage, revision int) *draftTaskSource {
	if pos[first.ReplyTo] <= 0 {
		return nil
	}
	finish := events[pos[first.ReplyTo]-1]
	taskID := finish.Header.ReplyTo
	if finish.Header.Task == nil || finish.Header.Task.Op != "finish" || pos[taskID] <= 0 ||
		finish.Header.Revision > revision {
		return nil
	}
	root := events[pos[taskID]-1]
	if root.Header.Task == nil || root.Header.Task.Op != "start" || !g.taskReplyBy(finish.Header, finish.Author, root) {
		return nil
	}

	// Verify the exact reply target before consulting any other task mail.
	// A projected header alone cannot select somebody else's task.
	var reader verifiedMailReader
	original := func(e groupEvent) (GroupMessage, error) {
		if err := ctx.Err(); err != nil {
			return GroupMessage{}, err
		}
		if pos[e.postID()] <= 0 || e.Header.ID != g.latest.Header.ID {
			return GroupMessage{}, errGroupState
		}
		if e.Historical {
			return p.readGroupMessage(e, g, nil, &reader)
		}
		return p.originalTaskMessage(g, e, nil)
	}
	summary, err := original(finish)
	if err != nil || summary.Unpublished || summary.Text != first.Text {
		return nil
	}

	// Reuse the task reducer, including its roster and conflicting-decision
	// checks, on verified originals. Scope this projection to a local copy.
	view := *g
	view.taskProjection = func(e groupEvent) (GroupMessage, error) {
		if e.postID() == first.ReplyTo {
			return summary, nil
		}
		return original(e)
	}
	s, err := p.taskStatusFromPosts(&view, taskID, events)
	if err != nil || s.Phase != "finished" || s.Summary == nil || s.Summary.PostID != first.ReplyTo {
		return nil
	}
	return &draftTaskSource{TaskID: taskID, FirstPostID: first.PostID, FinishPostID: first.ReplyTo}
}

var errTaskSourceInput = errors.New("use group draft GROUP_ID --task-source with JSON containing the exact title and one shared post_id")

func (p *Profile) draftTaskSourceCommand(ctx context.Context, groupID string, in io.Reader, out io.Writer) error {
	if in == nil || !validID.MatchString(groupID) {
		return errTaskSourceInput
	}
	raw, err := io.ReadAll(io.LimitReader(in, maxDraftInput+1))
	var q GroupDraftQuery
	fields := strictInputFields(raw, maxDraftInput, &q)
	if err != nil || fields == nil || !fields.only("title", "post_id") || q.PostID == "" || q.validate() != nil {
		return errTaskSourceInput
	}
	g, err := p.findGroup(groupID)
	if err != nil {
		return err
	}
	source, err := p.readDraftTaskSource(ctx, g, q)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(struct {
		GroupID string           `json:"group_id"`
		Title   string           `json:"title"`
		PostID  messageRef       `json:"post_id"`
		Source  *draftTaskSource `json:"task_source"`
		Notice  string           `json:"source_notice"`
	}{groupID, q.Title, q.PostID, source, "Only a verified first version linked to a finished task identifies a source. Null means no unique verified link here. Never infer a task from a title. Review task text only on the owner's request."})
}
