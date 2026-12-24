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
}

type GroupTaskInput struct {
	Mentions    []string          `json:"mentions,omitempty" jsonschema:"Optional labels for a group task post, independent of assignment."`
	Op          string            `json:"op" jsonschema:"start, status, list, contribute, review, finish, cancel, allow or stop."`
	TaskID      string            `json:"task_id,omitempty" jsonschema:"Root post ID. Required except start and list."`
	Text        string            `json:"text,omitempty" jsonschema:"Group-visible brief, contribution, peer review, final text or cancellation note."`
	Assignments map[string]string `json:"assignments,omitempty" jsonschema:"Start only. Map member handles to roles. Defaults to everyone except the coordinator."`
	Review      bool              `json:"review,omitempty" jsonschema:"Start only. Request one round of peer review."`
	Auto        bool              `json:"auto,omitempty" jsonschema:"Require the current chat's existing task permission for this one reply."`
}

type GroupTaskRef struct {
	Role   string `json:"role,omitempty"`
	Review bool   `json:"review,omitempty"`
	Op     string `json:"op"`
	TaskID string `json:"task_id"`
}

type GroupTaskStatus struct {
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
	FailedPosts   []GroupMessage     `json:"failed_posts,omitempty"`
	ManualRetry   string             `json:"manual_retry,omitempty"`
	Deliveries    []GroupDelivery    `json:"deliveries,omitempty"`
	Allowed       bool               `json:"allowed"`
	roster        string
}

var errTask = errors.New("check the group task operation, task ID, text and assigned members")
var errTaskPhase = errors.New("that step is not available to this member. Check task status and pending members before posting")
var errTaskPermission = errors.New("this task needs current owner permission in the original chat with unfiltered text previews and free group contacts")

func (in GroupTaskInput) validate() error {
	if in.Op != "start" && (in.Review || len(in.Assignments) > 0) {
		return errTask
	}
	if in.Auto && in.Op != "contribute" && in.Op != "review" && in.Op != "finish" {
		return errTask
	}
	if in.Op == "start" || in.Op == "list" {
		if in.TaskID != "" {
			return errTask
		}
	} else if !validID.MatchString(in.TaskID) {
		return errTask
	}
	switch in.Op {
	case "list", "status", "allow", "stop":
		if in.Text != "" || len(in.Mentions) > 0 {
			return errTask
		}
	case "start", "contribute", "review", "finish", "cancel":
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
	switch m.Op {
	case "start":
		if h.ReplyTo != "" || len(m.Assignments) == 0 || len(m.Assignments) >= maxGroupMembers || m.Review && len(m.Assignments) < 2 {
			return false
		}
		for member, role := range m.Assignments {
			if member == from || !handle.MatchString(member) || strings.TrimSpace(role) == "" || !utf8.ValidString(role) || utf8.RuneCountInString(role) > 240 {
				return false
			}
		}
		return true
	case "contribute", "review", "finish", "cancel":
		return validID.MatchString(h.ReplyTo) && len(m.Assignments) == 0 && !m.Review
	}
	return false
}

func (h groupHeader) taskRef(pin, self string) *GroupTaskRef {
	if h.Task == nil {
		return nil
	}
	id := h.ReplyTo
	if h.Task.Op == "start" {
		id = h.postID(pin)
	}
	return &GroupTaskRef{Op: h.Task.Op, TaskID: id, Role: h.Task.Assignments[self], Review: h.Task.Review}
}

// Departures can change the audience without incrementing its revision.
func taskRoster(g *groupState) string {
	data, _ := json.Marshal(g.active)
	return hash(data)
}

func (g *groupState) currentTaskRoster(revision int, roster string) bool {
	return g.status == "active" && revision == g.latest.Header.Revision && roster == taskRoster(g)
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
	s := GroupTaskStatus{Source: Notice, GroupID: g.latest.Header.ID, TaskID: id, Next: "wait", Pending: []string{}, Contributions: []GroupMessage{}, Reviews: []GroupMessage{}}
	events, err := p.groupPosts(g)
	if err != nil {
		return s, err
	}
	i := slices.IndexFunc(events, func(e groupEvent) bool {
		return e.postID() == id && e.Header.Task != nil && e.Header.Task.Op == "start"
	})
	if i < 0 {
		return s, errTask
	}
	root := events[i]
	h := root.Header
	book := p.localNames()
	brief, err := p.groupMessage(root, g, book)
	if err != nil || !h.valid(root.Author, root.Pin, brief.Text, len(brief.Files)) {
		return s, errTask
	}
	s.Leader, s.Text, s.Deliveries = root.Author, brief.Text, brief.Deliveries
	s.Assignments, s.Review, s.roster = h.Task.Assignments, h.Task.Review, h.Task.Roster
	s.Mentions = brief.Mentions
	if brief.Unpublished {
		s.FailedPosts = append(s.FailedPosts, brief)
	}
	if !g.currentTaskRoster(h.Revision, s.roster) {
		s.Phase, s.Next = "stopped", "done"
		return s, nil
	}
	if brief.Unpublished {
		s.Phase, s.Next = "failed", "done"
		return s, nil
	}
	// Process each phase independently of each device's local arrival order.
	// The sender pin and membership epoch were checked by groupPosts.
	members := make([]string, 0, len(s.Assignments))
	for _, m := range g.active {
		if _, ok := s.Assignments[m.Name]; ok {
			members = append(members, m.Name)
		}
	}
	if len(members) != len(s.Assignments) {
		return s, errTask
	}
	posted := map[string]map[string]GroupMessage{"contribute": {}, "review": {}}
	var final *GroupMessage
	for _, e := range events {
		if !e.Header.taskReplyBy(e.Author, root) {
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
