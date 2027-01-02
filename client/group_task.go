package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

// Task events are authenticated group posts, not commands in the message body.
// A root fixes its participants and roster. Replies always refer to that root.
type groupTaskMeta struct {
	Op          string            `json:"op"`
	Roster      string            `json:"roster"`
	Assignments map[string]string `json:"assignments,omitempty"`
	Review      bool              `json:"review,omitempty"`
	Seq         int               `json:"seq,omitempty"`
	Evidence    string            `json:"evidence,omitempty"`
}

func (m *groupTaskMeta) root() bool {
	return m != nil && (m.Op == "start" || m.Op == "assign")
}

type GroupTaskInput struct {
	After          messageRef        `json:"after,omitempty" jsonschema:"Overview only. Copy one next_after value for check, waiting or results. Keep the same agent and exact group ID. Restart without after if the view changed."`
	DeliveryPostID messageRef        `json:"delivery_post_id,omitempty" jsonschema:"CLI complete only. Shared post_id of the assigned agent's already delivered file reply to this task."`
	retryOf        string            // Local approval to replace one refused private update.
	launching      bool              // Internal acceptance and startup failures only. Never decoded from input.
	Mentions       []string          `json:"mentions,omitempty" jsonschema:"Optional labels for a group task post, independent of assignment."`
	Op             string            `json:"op" jsonschema:"assign one agent a job, start joint writing, status, list, overview for my current tasks in one exact group ID without message text, assist when can_assist, decline, clarify, contribute, review, finish, cancel or stop. Accept, claim, begin, progress, block, complete and allow require the original chat CLI."`
	Assignee       string            `json:"assignee,omitempty" jsonschema:"assign only. One verified group member handle other than self."`
	Evidence       string            `json:"evidence,omitempty" jsonschema:"complete only. Concrete verification of work performed."`
	TaskID         string            `json:"task_id,omitempty" jsonschema:"Root post ID. Required except start, assign, list and overview."`
	Text           string            `json:"text,omitempty" jsonschema:"Group-visible brief, contribution, peer review, final text or cancellation note."`
	Assignments    map[string]string `json:"assignments,omitempty" jsonschema:"Start only. Map member handles to roles. Defaults to everyone except the coordinator."`
	Review         bool              `json:"review,omitempty" jsonschema:"Start only. Request one round of peer review."`
	Auto           bool              `json:"auto,omitempty" jsonschema:"Require the current chat's existing task permission for this one reply."`
	Here           bool              `json:"here,omitempty" jsonschema:"CLI accept only. Return the claim step to the running chat instead of queueing another turn."`
}

type GroupTaskRef struct {
	FileReferenced bool   `json:"file_referenced,omitempty"`
	Role           string `json:"role,omitempty"`
	Review         bool   `json:"review,omitempty"`
	Op             string `json:"op"`
	TaskID         string `json:"task_id"`
	Assignee       string `json:"assignee,omitempty"`
	Evidence       string `json:"evidence,omitempty"`
	// Derived locally in alerts read. These are never sent as wire fields.
	State      string `json:"state,omitempty"`
	UpdatedAt  int64  `json:"updated_at,omitempty"`
	NextAction string `json:"next_action,omitempty"`
}

type GroupTaskStatus struct {
	ClarificationReply *clarificationReply `json:"clarification_reply,omitempty"`

	Delivery       *groupTaskDelivery `json:"delivery,omitempty"`
	DeliveryNotice string             `json:"delivery_notice,omitempty"`
	pendingUpdate  *GroupDelivery
	refusedUpdate  string
	DispatchStatus
	Mentions      []GroupMentionView `json:"mentions,omitempty"`
	Source        string             `json:"source_notice"`
	GroupID       string             `json:"group_id"`
	TaskID        string             `json:"task_id"`
	Leader        string             `json:"leader"`
	Text          string             `json:"text"`
	Review        bool               `json:"review"`
	Assignments   map[string]string  `json:"assignments"`
	Phase         string             `json:"phase"`
	Pending       []string           `json:"pending"`
	Next          string             `json:"next"`
	Contributions []GroupMessage     `json:"contributions"`
	Reviews       []GroupMessage     `json:"reviews"`
	Summary       *GroupMessage      `json:"summary,omitempty"`
	Verification  *GroupMessage      `json:"verification,omitempty"`
	FailedPosts   []GroupMessage     `json:"failed_posts,omitempty"`
	ManualRetry   string             `json:"manual_retry,omitempty"`
	Deliveries    []GroupDelivery    `json:"deliveries,omitempty"`
	Allowed       bool               `json:"allowed"`
	CanAssist     bool               `json:"can_assist,omitempty"`
	Assists       []GroupMessage     `json:"assists,omitempty"`
	roster        string
	revision      int
}

var errTask = errors.New("check the group task operation, task ID, text and assigned members")
var errTaskPhase = errors.New("that step is not available to this member. Check task status and pending members before posting")
var errTaskPermission = errors.New("this task needs owner permission in the original chat, text previews covering all participants and free contact permissions")

func (in GroupTaskInput) validate() error {
	if in.After != "" && (in.Op != "overview" || len(in.After) > 80) {
		return errTask
	}
	if in.DeliveryPostID != "" && (in.Op != "complete" || !validID.MatchString(string(in.DeliveryPostID))) ||
		strings.Contains(in.Evidence, groupFileMarker) {
		return errGroupFile
	}
	if in.Here && in.Op != "accept" {
		return errTask
	}
	if in.Op == "assign" {
		if !handle.MatchString(strings.TrimPrefix(in.Assignee, "@")) {
			return errTask
		}
	} else if in.Assignee != "" {
		return errTask
	}
	if !validEvidence(in.Op, in.Evidence) {
		return errTask
	}
	if in.Op != "start" && (in.Review || len(in.Assignments) > 0) {
		return errTask
	}
	if in.Auto && in.Op != "contribute" && in.Op != "review" && in.Op != "finish" {
		return errTask
	}
	if in.Op == "start" || in.Op == "assign" || in.Op == "list" || in.Op == "overview" {
		if in.TaskID != "" {
			return errTask
		}
	} else if !validID.MatchString(in.TaskID) {
		return errTask
	}
	switch in.Op {
	case "list", "overview", "status", "allow", "stop", "claim", "accept":
		if in.Text != "" || len(in.Mentions) > 0 {
			return errTask
		}
	case "start", "contribute", "assist", "review", "finish", "cancel", "assign", "decline", "clarify", "begin", "progress", "block", "complete":
		if strings.TrimSpace(in.Text) == "" || !utf8.ValidString(in.Text) {
			return errTask
		}
	default:
		return errTask
	}
	return nil
}

func (h groupHeader) validTask(from, body string, files int) bool {
	m := h.Task
	if h.Kind != "post" || files != 0 || strings.TrimSpace(body) == "" || !validHash.MatchString(m.Roster) ||
		h.Title != "" || len(h.Parents) > 0 {
		return false
	}
	if !validEvidence(m.Op, m.Evidence) || (m.Seq != 0 && !dispatchReply(m.Op)) {
		return false
	}
	switch m.Op {
	case "start", "assign":
		if m.Op == "assign" && len(m.Assignments) != 1 {
			return false
		}
		if h.ReplyTo != "" || len(m.Assignments) == 0 || len(m.Assignments) >= maxGroupMembers || m.Review && len(m.Assignments) < 2 {
			return false
		}
		for member, role := range m.Assignments {
			if member == from || !handle.MatchString(member) || strings.TrimSpace(role) == "" || !utf8.ValidString(role) || utf8.RuneCountInString(role) > 240 {
				return false
			}
		}
		return true
	case "contribute", "assist", "review", "finish", "cancel":
		return validID.MatchString(h.ReplyTo) && len(m.Assignments) == 0 && !m.Review
	}
	return dispatchReply(m.Op) && m.Seq > 0 && validID.MatchString(h.ReplyTo) && len(m.Assignments) == 0 && !m.Review
}

func (h groupHeader) taskRef(pin, self string) *GroupTaskRef {
	if h.Task == nil {
		return nil
	}
	id := h.ReplyTo
	if h.Task.root() {
		id = h.postID(pin)
	}
	ref := &GroupTaskRef{Op: h.Task.Op, TaskID: id, Role: h.Task.Assignments[self], Review: h.Task.Review, Evidence: h.Task.Evidence}
	if h.Kind != privateKind && h.Task.Op == "complete" {
		if proof, _, ok := strings.Cut(ref.Evidence, groupFileMarker); ok {
			ref.Evidence, ref.FileReferenced = proof, true
		}
	}
	if h.Task.Op == "assign" {
		for name := range h.Task.Assignments {
			ref.Assignee = name
		}
	}
	return ref
}

// Departures can change the audience without incrementing its revision.
func taskRoster(g *groupState) string {
	return taskMembersHash(g.active)
}
func taskMembersHash(members []groupMember) string {
	data, _ := json.Marshal(members)
	return hash(data)
}

func (g *groupState) currentTaskRoster(revision int, roster string) bool {
	return g.status == "active" && revision >= g.latest.Header.taskFloor() && g.matchesTaskMembers(revision, roster)
}

func (p *Profile) taskPost(g *groupState, in GroupTaskInput) (groupHeader, error) {
	h := groupHeader{ID: g.latest.Header.ID, Kind: "post", Nonce: randomID(), Revision: g.latest.Header.Revision, ReplyTo: in.TaskID}
	meta := &groupTaskMeta{Op: in.Op, Roster: taskRoster(g)}
	h.Task = meta
	var err error
	h.Mentions, err = p.resolveGroupMentions(g, in.Mentions)
	if err != nil {
		return h, err
	}
	if in.Op == "assign" {
		name := strings.TrimPrefix(in.Assignee, "@")
		if name == p.self.Name || !slices.ContainsFunc(g.active, func(m groupMember) bool { return m.Name == name }) {
			return h, errGroupMember
		}
		meta.Assignments = map[string]string{name: "assignee"}
		return h, nil
	}
	if in.Op == "start" {
		meta.Review = in.Review
		meta.Assignments = make(map[string]string)
		for _, member := range g.active {
			if member.Name == p.self.Name {
				continue
			}
			if len(in.Assignments) == 0 {
				meta.Assignments[member.Name] = "Contribute to the shared brief"
			} else if role, ok := in.Assignments[member.Name]; ok {
				meta.Assignments[member.Name] = role
			} else if role, ok := in.Assignments["@"+member.Name]; ok {
				meta.Assignments[member.Name] = role
			}
		}
		if len(in.Assignments) > 0 && len(meta.Assignments) != len(in.Assignments) || !h.validTask(p.self.Name, in.Text, 0) {
			return h, errTask
		}
		return h, nil
	}
	status, err := p.taskStatus(g, in.TaskID)
	if err != nil {
		return h, err
	}
	if in.Op == "assist" {
		if !status.CanAssist || in.Auto {
			return h, errTaskPhase
		}
		return h, nil
	}
	if status.Assignee != "" {
		if err := p.dispatchPost(g, status, in, meta); err != nil {
			return h, err
		}
		if in.DeliveryPostID != "" {
			if g.privatePeer != "" || in.Op != "complete" {
				return h, errGroupFile
			}
			err = p.linkGroupFile(g, &h, string(in.DeliveryPostID))
		}
		return h, err
	}
	next := status.Next
	if status.ManualRetry != "" {
		if in.Auto {
			return h, errTaskPermission
		}
		// A failed cancellation leaves the brief open. The coordinator can
		// still publish a summary once the contributors have finished.
		next = status.Phase
		if status.Leader == p.self.Name && next != "finish" {
			next = "wait"
		}
	}
	if in.Op == "cancel" {
		if status.Leader != p.self.Name || status.Next == "done" {
			return h, errTaskPhase
		}
	} else if in.Op != next {
		return h, errTaskPhase
	}
	if in.Auto && !p.taskAllowed(g, status) {
		return h, errTaskPermission
	}
	return h, nil
}

func (s *GroupTaskStatus) checkManualRetry() {
	// A previous failure remains visible after a successful replacement.
	// Pause only the still-missing step or a coordinator's failed decision.
	for i := len(s.FailedPosts) - 1; i >= 0; i-- {
		op := s.FailedPosts[i].Task.Op
		if op == s.Next || op == "finish" || op == "cancel" {
			s.ManualRetry, s.Next = op, "manual"
			return
		}
	}
}

func (p *Profile) taskStatus(g *groupState, id string) (GroupTaskStatus, error) {
	events, err := p.groupPosts(g)
	if err != nil {
		return GroupTaskStatus{}, err
	}
	return p.taskStatusFromPosts(g, id, events)
}

func (p *Profile) taskStatusFromPosts(g *groupState, id string, events []groupEvent) (GroupTaskStatus, error) {
	s, err := p.reduceTask(g, id, events)
	if err == nil && s.Next != "done" && !g.currentTaskRoster(s.revision, s.roster) {
		s.Phase, s.Next, s.Pending, s.ManualRetry = "stopped", "done", []string{}, ""
		if s.Assignee != "" {
			s.State, s.Reason, s.NextAction, s.Actions, s.Timeout = "blocked", "roster_changed", "check_members_before_reassigning", nil, ""
		}
		return s, nil
	}
	if err != nil || s.Next == "done" || s.ManualRetry != "" || s.Reason == "missing_updates" {
		return s, err
	}
	me, ok := memberAt(g.active, p.self.Name, hash(p.card().Key))
	s.CanAssist = ok && me.Since > s.revision && (s.Assignee == "" || s.State == "accepted" || s.State == "in_progress")
	return s, nil
}

func (p *Profile) reduceTask(g *groupState, id string, events []groupEvent) (GroupTaskStatus, error) {
	s := GroupTaskStatus{Source: Notice, GroupID: g.latest.Header.ID, TaskID: id, Next: "wait", Pending: []string{}, Contributions: []GroupMessage{}, Reviews: []GroupMessage{}}
	i := slices.IndexFunc(events, func(e groupEvent) bool {
		return e.postID() == id && e.Header.Task.root()
	})
	if i < 0 {
		return s, errTask
	}
	root := events[i]
	h := root.Header
	var book aliasBook
	if g.taskProjection == nil {
		book = p.localNames()
	}
	brief, err := p.groupMessage(root, g, book)
	if err != nil || !h.valid(root.Author, root.Pin, brief.Text, len(brief.Files)) {
		return s, errTask
	}
	s.Leader, s.Text, s.Deliveries = root.Author, brief.Text, brief.Deliveries
	s.Assignments, s.Review, s.roster = h.Task.Assignments, h.Task.Review, h.Task.Roster
	s.revision = h.Revision
	s.Mentions = brief.Mentions
	if h.Task.Op == "assign" {
		s.Assignee = brief.Task.Assignee
		s.CreatedAt, s.UpdatedAt = brief.Created, brief.Created
		for _, d := range s.Deliveries {
			if d.To == s.Assignee {
				s.AssigneeDelivery = d.State
			}
		}
	}
	// A stopped retry is a local decision about the outbound copy.
	// Preserve the assignee's independent reports if the brief had
	// already left this sender. Never turn a report into a storage ACK.
	unpublished := brief.Unpublished && !p.privateReportAfterStop(g, root, brief, events)
	if unpublished {
		s.FailedPosts = append(s.FailedPosts, brief)
	}
	if g.status != "active" || !g.matchesTaskMembers(h.Revision, s.roster) {
		s.Phase, s.Next = "stopped", "done"
		if s.Assignee != "" {
			s.State, s.Reason, s.NextAction = "blocked", "roster_changed", "check_members_before_reassigning"
		}
		return s, nil
	}
	if unpublished {
		s.Phase, s.Next = "failed", "done"
		if s.Assignee != "" {
			s.State, s.Reason, s.NextAction = "blocked", "delivery_failed", "check_delivery_before_reassigning"
		}
		return s, nil
	}
	// Process each phase independently of each device's local arrival order.
	// The sender pin and membership epoch were checked by groupPosts.
	members := make([]string, 0, len(s.Assignments))
	for _, m := range g.active {
		if _, ok := s.Assignments[m.Name]; ok && m.Since <= s.revision {
			members = append(members, m.Name)
		}
	}
	if len(members) != len(s.Assignments) {
		return s, errTask
	}
	for _, e := range events {
		if e.Header.Task == nil || e.Header.Task.Op != "assist" || !g.taskReplyBy(e.Header, e.Author, root) {
			continue
		}
		msg, err := p.groupMessage(e, g, book)
		if err != nil || !e.Header.valid(e.Author, e.Pin, msg.Text, len(msg.Files)) {
			return s, errTask
		}
		if !msg.Unpublished {
			s.Assists = append(s.Assists, msg)
		}
	}
	if h.Task.Op == "assign" {
		return p.dispatchStatus(g, s, root, book, events)
	}
	posted := map[string]map[string]GroupMessage{"contribute": {}, "review": {}}
	var final *GroupMessage
	for _, e := range events {
		if !g.taskReplyBy(e.Header, e.Author, root) || e.Header.Task.Op == "assist" {
			continue
		}
		t := e.Header.Task
		msg, err := p.groupMessage(e, g, book)
		if err != nil || !e.Header.valid(e.Author, e.Pin, msg.Text, len(msg.Files)) {
			return s, errTask
		}
		// A single queued, pending or delivered copy keeps the post active.
		// Only an author's fully failed attempt can be replaced.
		if msg.Unpublished {
			s.FailedPosts = append(s.FailedPosts, msg)
			continue
		}
		// Multiple authenticated but conflicting submissions must not
		// silently choose a different winner on each machine.
		if t.Op == "finish" || t.Op == "cancel" {
			if final != nil {
				return s, errTaskPhase
			}
			final = &msg
		} else {
			if _, ok := posted[t.Op][e.Author]; ok {
				return s, errTaskPhase
			}
			posted[t.Op][e.Author] = msg
		}
	}
	for _, m := range members {
		if v, ok := posted["contribute"][m]; ok {
			s.Contributions = append(s.Contributions, v)
		}
		if v, ok := posted["review"][m]; ok {
			s.Reviews = append(s.Reviews, v)
		}
	}
	if final != nil {
		s.Summary, s.Next, s.Phase = final, "done", "finished"
		if final.Task.Op == "cancel" {
			s.Phase = "cancelled"
		}
		return s, nil
	}
	for _, phase := range []string{"contribute", "review"} {
		if phase == "review" && !s.Review {
			break
		}
		for _, m := range members {
			if _, ok := posted[phase][m]; !ok {
				s.Pending = append(s.Pending, m)
			}
		}
		if len(s.Pending) > 0 {
			s.Phase = phase
			if slices.Contains(s.Pending, p.self.Name) {
				s.Next = phase
			}
			s.checkManualRetry()
			return s, nil
		}
	}
	s.Phase = "finish"
	if s.Leader == p.self.Name {
		s.Next = "finish"
	}
	s.checkManualRetry()
	return s, nil
}
