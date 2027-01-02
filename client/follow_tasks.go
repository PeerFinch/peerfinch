package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A role and a possible next step are not a grant to act. Never embed a
// task listing: even its reason or the participant's role can be free text.
type followTask struct {
	Pending            []string            `json:"pending,omitempty"`
	ClarificationReply *clarificationReply `json:"clarification_reply,omitempty"`
	LastReport         *followTaskReport   `json:"last_report,omitempty"`

	Kind      string `json:"kind"`
	Role      string `json:"role"`
	ID        string `json:"id"`
	Peer      string `json:"peer,omitempty"`
	GroupID   string `json:"group_id,omitempty"`
	GroupName string `json:"group_name,omitempty"`
	State     string `json:"state"`
	Next      string `json:"next"`
	Updated   int64  `json:"updated"`
}

var errFollowTask = errors.New("could not verify this agent's local task records")

func followDirExists(path string) (bool, error) {
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil || !st.IsDir() || !privateAccountDir(st) {
		return false, errFollowTask
	}
	return true, nil
}

// Check the private profile before any of the follow-up readers run.
// getFor may open a per-handle policy directly, including local overrides
// for an account member whose defaults would otherwise allow access.
func (p *Profile) checkFollowFolders() error {
	if checkMemberPath(p.path) != nil {
		return errMembership
	}
	if p.owner != "" {
		if st, err := os.Lstat(filepath.Join(p.owner, directoryPath)); !os.IsNotExist(err) && (err != nil || !st.Mode().IsRegular()) {
			return errMembership
		}
	}
	for _, name := range []string{"inbox", "sent", "outbox", "pending", "decisions", "cancelled", "contacts", "directory", "personal", "private-tasks", "groups"} {
		path := filepath.Join(p.path, name)
		ok, err := followDirExists(path)
		if err != nil || !ok && (name == "inbox" || name == "sent") {
			return errMembership
		}
		if !ok || name != "contacts" && name != "directory" && name != "personal" {
			continue
		}
		files, err := os.ReadDir(path)
		if err != nil {
			return errMembership
		}
		for _, f := range files {
			if strings.HasSuffix(f.Name(), ".json") && !f.Type().IsRegular() {
				return errMembership
			}
		}
	}
	return nil
}

// Enumerate only this profile's local indexes. Reconstruct private channel
// IDs from current verified contacts, never by guessing a peer from a post.
func (p *Profile) followTasks(ctx context.Context, peer string) ([]followTask, error) {
	return p.followWork(ctx, peer, nil, nil)
}

func (p *Profile) followWork(ctx context.Context, peer string, v *followResult, changes *followMemberships) ([]followTask, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.owner == "" || peer != "" && (!handle.MatchString(peer) || peer == p.self.Name) {
		return nil, errBlocked
	}
	groups, err := followDirExists(filepath.Join(p.path, "groups"))
	if err != nil {
		return nil, err
	}
	private, err := followDirExists(filepath.Join(p.path, "private-tasks"))
	if err != nil {
		return nil, err
	}
	if !groups && !private {
		return nil, nil
	}
	a, err := p.members()
	if err != nil {
		return nil, errMembership
	}
	var channels []*groupState
	if groups {
		channels, err = p.groupStates()
		if err != nil {
			return nil, errFollowTask
		}
	}
	if private {
		var candidates []Contact
		if peer == "" {
			candidates = p.contactsFor(a)
		} else if c, err := p.getFor(a, peer); err == nil {
			candidates = []Contact{c}
		}
		for _, c := range candidates {
			if c.Policy == Blocked {
				continue
			}
			g, err := p.privatePair(c.Name, hash(c.Key))
			if err != nil {
				return nil, errFollowTask
			}
			exists, err := followDirExists(p.privateDir(g.latest.Header.ID))
			if err != nil {
				return nil, err
			}
			if exists {
				channels = append(channels, g)
			}
		}
	}
	var rows []followTask
	var used []*groupState
	for _, g := range channels {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !p.followTaskAccess(a, g, peer) || changes.pending(p, g) {
			continue
		}
		before := 0
		if v != nil {
			before = len(v.GroupPosts)
		}
		items, err := p.followTaskChannel(ctx, *g, peer, v, false)
		if err != nil {
			return nil, err
		}
		if len(items) > 0 || v != nil && len(v.GroupPosts) > before {
			used = append(used, g)
			rows = append(rows, items...)
		}
	}
	// The contact may have been removed, re-keyed or blocked during replay.
	if len(used) > 0 {
		if changes != nil && slices.ContainsFunc(used, func(g *groupState) bool { return g.privatePeer == "" }) {
			if err := changes.refresh(ctx, p); err != nil {
				return nil, err
			}
		}
		a, err = p.members()
		if err != nil {
			return nil, errMembership
		}
		for _, g := range used {
			if !p.followTaskAccess(a, g, peer) || changes.pending(p, g) {
				return nil, errFollowTask
			}
			if g.privatePeer == "" {
				fresh, err := p.loadGroup(g.latest.Header.ID)
				if err != nil || fresh == nil || fresh.status != "active" || fresh.latest.Header.Revision != g.latest.Header.Revision || fresh.latest.Header.Name != g.latest.Header.Name || !slices.Equal(fresh.active, g.active) {
					return nil, errFollowTask
				}
				if changes != nil && changes.names != nil {
					changes.names[g.latest.Header.ID] = g.latest.Header.Name
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if v != nil && slices.ContainsFunc(rows, func(r followTask) bool {
		return r.Updated >= v.Since && (r.LastReport != nil || r.State == "accepted" || r.State == "in_progress")
	}) {
		v.Source += followTaskReportNotice
		if slices.ContainsFunc(rows, func(r followTask) bool { return r.Updated >= v.Since && r.Next == "ask_owner_to_resume" }) {
			v.Source += followTaskResumeNotice
		}
	}
	return rows, nil
}

func (p *Profile) followTaskAccess(a ownerAccount, g *groupState, peer string) bool {
	if g.status != "active" {
		return false
	}
	match := peer == ""
	for _, m := range g.active {
		if m.Name == p.self.Name {
			continue
		}
		if m.Name == peer {
			match = true
		}
		c, err := p.getFor(a, m.Name)
		if err != nil || c.Policy == Blocked || hash(c.Key) != m.Pin {
			return false
		}
	}
	return match
}

func (p *Profile) followTaskChannel(ctx context.Context, g groupState, peer string, v *followResult, overview bool) ([]followTask, error) {
	id := g.latest.Header.ID
	dir := p.groupDir(id)
	if g.privatePeer != "" {
		dir = p.privateDir(id)
	}
	if ok, err := followDirExists(filepath.Join(dir, "posts")); !ok {
		return nil, err
	}
	events, err := p.visibleGroupEvents(&g)
	if err != nil {
		return nil, errFollowTask
	}
	checkedRoster := g.privatePeer != ""
	if v != nil && !checkedRoster {
		before := len(v.GroupPosts)
		if err := p.followGroupActivity(ctx, &g, peer, events, v); err != nil {
			return nil, err
		}
		// The index is only a pointer. Validate the current roster against
		// its original receipt before returning any group activity.
		if len(v.GroupPosts) > before {
			if _, err := p.followTaskMessage(&g, g.latest); err != nil {
				return nil, err
			}
			checkedRoster = true
		}
	}
	posts, repeated := firstGroupPosts(events)
	// Partition before reducing. A busy channel should not cost one complete
	// replay of all unrelated posts for every assignment.
	threads := make(map[string][]groupEvent)
	replies := make(map[string][]groupEvent)
	for _, e := range posts {
		if e.Historical || e.Header.Task == nil {
			continue
		}
		key := e.Header.ReplyTo
		if e.Header.Task.root() {
			key = e.postID()
		} else if g.privatePeer == "" && e.Header.Task.Op == "clarify" {
			replies[e.postID()] = nil
		}
		threads[key] = append(threads[key], e)
	}
	// Preserve arrival order even if a reply arrived before the question.
	// Keep unrelated conversation out of the task index.
	if len(replies) != 0 {
		for _, e := range posts {
			if _, ok := replies[e.Header.ReplyTo]; ok && !e.Historical && e.Header.Task == nil {
				replies[e.Header.ReplyTo] = append(replies[e.Header.ReplyTo], e)
			}
		}
	}
	var rows []followTask
	for _, root := range posts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h := root.Header
		if root.Historical || !h.Task.root() || !g.currentTaskRoster(h.Revision, h.Task.Roster) {
			continue
		}
		row := followTask{ID: root.postID(), Kind: "group_task", GroupID: id, Peer: root.Author, Role: "contributor"}
		if g.privatePeer != "" {
			row.Kind, row.GroupID = "private_task", ""
		}
		if root.Author == p.self.Name {
			if peer != "" && h.Task.Assignments[peer] == "" {
				continue
			}
			row.Peer, row.Role = peer, "leader"
			if len(h.Task.Assignments) == 1 {
				for member := range h.Task.Assignments {
					row.Peer = member
				}
			}
		} else {
			if h.Task.Assignments[p.self.Name] == "" || peer != "" && root.Author != peer {
				continue
			}
			if h.Task.Op == "assign" {
				row.Role = "assignee"
			}
		}
		if !checkedRoster {
			if _, err := p.followTaskMessage(&g, g.latest); err != nil {
				return nil, err
			}
			checkedRoster = true
		}
		// g is a local copy. The ordinary task reducer keeps its authorization,
		// sequence and retry rules, but never resolves a participant's alias here.
		approval := false
		var reports map[string]followTaskReport
		if row.Role == "leader" && h.Task.Op == "assign" {
			reports = make(map[string]followTaskReport)
		}
		g.taskProjection = func(e groupEvent) (GroupMessage, error) {
			if err := ctx.Err(); err != nil {
				return GroupMessage{}, err
			}
			// Private status rejects ambiguous originals. Ordinary group
			// history can keep a repeated post, but cannot attest its time.
			if repeated[e.postID()] {
				if g.privatePeer != "" {
					return GroupMessage{}, errFollowTask
				}
				reports = nil
			}
			row.Updated = max(row.Updated, e.At)
			msg, err := p.projectTaskMessage(&g, e, nil, reports, false)
			// The shared envelope also has observer copies. Only an outgoing
			// copy to the counterpart (or an assigned coauthor) is relevant.
			for _, d := range msg.Deliveries {
				if d.State == "awaiting_owner" && (d.To == row.Peer || row.Peer == "" && h.Task.Assignments[d.To] != "") {
					approval = true
				}
			}
			return msg, err
		}
		s, err := p.taskStatusFromPosts(&g, row.ID, threads[row.ID])
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, errFollowTask
		}
		if s.State == "clarifying" && s.LastUpdate != nil {
			p.noteClarificationReply(&g, &s, replies[s.LastUpdate.PostID])
			row.ClarificationReply = s.ClarificationReply
			row.Updated = max(row.Updated, s.UpdatedAt)
		}
		if row.followStatus(s) {
			row.LastReport = lastTaskReport(s, reports)
			// Only the leader's exact-group overview includes pending
			// coauthors or status hints for an overdue confirmation/start.
			if overview && row.Kind == "group_task" && row.Role == "leader" {
				if s.Assignee == "" {
					row.Pending = s.Pending
				} else if row.Next == "wait" && s.Timeout != "" && (s.NextAction == "check_confirmation" || s.NextAction == "check_launch") {
					row.Next = s.NextAction
				}
			}
			if approval && s.ManualRetry == "" && row.Next != "wait_for_missing_updates" {
				row.Next = "review_approval"
			} else if row.Role == "assignee" && (row.Next == "check_launch" || row.Next == "report_progress_or_result") {
				row.Next = p.followDispatchNext(&g, s, row.Next)
			}
			rows = append(rows, row)
		}
	}
	return rows, nil
}

// An awaiting_owner label can survive an approval or an interrupted
// write. Only the matching, live outgoing request is actionable here.
func (p *Profile) followTaskApproval(e Entry) bool {
	m := e.Message
	var q Pending
	if !p.regularMessage("pending", m.ID) || readJSON(p.file("pending", m.ID), &q) != nil ||
		q.ID != m.ID || q.Direction != "out" || q.Peer != m.To || q.Digest != e.Digest || p.checkQueueState(e) != "" {
		return false
	}
	age := time.Since(time.UnixMilli(q.FirstSeen))
	_, err := os.Lstat(p.file("decisions", m.ID))
	return age >= 0 && age < 24*time.Hour && os.IsNotExist(err) && !p.isCancelled(m.ID)
}

// Only stored outbound states can substantiate an outgoing task event
// or a file receipt. In particular a missing state is not a pending send.
func taskSentState(state string) bool {
	switch state {
	case "delivered", "refused", "cancelled", "queued", "awaiting_owner", "awaiting_peer",
		"awaiting_receipt", "awaiting_peer_upgrade", "awaiting_storage", "awaiting_relay",
		"awaiting_relay_permission", "awaiting_relay_retry", "awaiting_relay_update", "awaiting_top_up":
		return true
	}
	return false
}

// Match each header to its original authenticated message, including every
// local recipient's own copy. Never take delivery or names from the index.
func (p *Profile) followTaskMessage(g *groupState, e groupEvent) (GroupMessage, error) {
	return p.originalTaskMessage(g, e, nil)
}

// A task detail keeps the names, route and exact pending state. The
// read-only follow-up projection deliberately excludes those fields.
func (p *Profile) originalTaskMessage(g *groupState, e groupEvent, detail *aliasBook) (GroupMessage, error) {
	return p.projectTaskMessage(g, e, detail, nil, detail != nil)
}

// Private receipts need the exact queue state even when aliases and routes
// are omitted. The broader follow-up view keeps its coarser projection.
func (p *Profile) projectTaskMessage(g *groupState, e groupEvent, detail *aliasBook, reports map[string]followTaskReport, exactDelivery bool) (GroupMessage, error) {
	h := e.Header
	var row GroupMessage
	if e.At <= 0 || e.Historical || !validID.MatchString(h.Nonce) {
		return row, errFollowTask
	}
	match := func(mail Entry, from, to, pin string) bool {
		m := mail.Message
		_, body, ok := strings.Cut(m.Text, "\n")
		if !ok || mail.Historical || m.From != from || m.To != to || mail.PeerFingerprint != pin || m.Check != nil || m.ReplyTo != "" || len(m.Files) != 0 ||
			h.encode(body) != m.Text || !h.valid(e.Author, e.Pin, body, 0) || row.ID != "" && body != row.Text {
			return false
		}
		row.ID, row.Text = m.ID, body
		return true
	}
	if e.InboxID != "" {
		mail, ok := p.verifiedMail("inbox", e.InboxID)
		if !ok || mail.State != "received" || mail.ReceivedAt != e.At || len(e.Deliveries) > 0 || !match(mail, e.Author, p.self.Name, e.Pin) {
			return row, errFollowTask
		}
		if reports != nil && h.Task != nil && dispatchReply(h.Task.Op) {
			// Capture both clocks from this exact verified copy. Created on
			// GroupMessage is the local event time, not the sender's clock.
			reports[e.InboxID] = followTaskReport{Op: h.Task.Op, SentAt: max(0, mail.Message.Created), ReceivedAt: mail.ReceivedAt}
		}
	} else {
		if e.Author != p.self.Name || e.Pin != hash(p.card().Key) {
			return row, errFollowTask
		}
		row.Unpublished = true
		for _, m := range g.active {
			if m.Name == p.self.Name || m.Since > h.Revision {
				continue
			}
			i := slices.IndexFunc(e.Deliveries, func(d GroupDelivery) bool { return d.To == m.Name })
			if i < 0 {
				return row, errFollowTask
			}
			id := e.Deliveries[i].ID
			mail, ok := p.verifiedMail("sent", id)
			if !ok || !taskSentState(mail.State) || !match(mail, p.self.Name, m.Name, m.Pin) {
				return row, errFollowTask
			}
			if mail.State == "awaiting_owner" {
				if st, err := os.Lstat(p.file("decisions", id)); !os.IsNotExist(err) && (err != nil || !st.Mode().IsRegular()) {
					return row, errFollowTask
				}
			}
			state := p.deliveryState(mail)
			if !groupDeliveryFailed(state) {
				row.Unpublished = false
				if !exactDelivery && state != "delivered" && !(state == "awaiting_owner" && h.Task != nil && p.followTaskApproval(mail)) {
					state = "unconfirmed"
				}
			}
			d := GroupDelivery{To: m.Name, ID: id, State: state}
			if detail != nil {
				d.Route = mail.Route
				d.DisplayName = p.peerNames(*detail, m.Name, m.Pin).DisplayName
			}
			row.Deliveries = append(row.Deliveries, d)
		}
		if row.ID == "" || h.Task != nil && len(row.Deliveries) != len(e.Deliveries) {
			return row, errFollowTask
		}
	}
	row.PostID, row.From, row.Created, row.ReplyTo = e.postID(), e.Author, e.At, h.ReplyTo
	row.Task = h.taskRef(e.Pin, p.self.Name)
	if detail != nil {
		if e.InboxID == "" {
			row.DisplayName = p.selfAlias()
		} else {
			row.DisplayName = p.peerNames(*detail, e.Author, e.Pin).DisplayName
		}
	}
	return row, nil
}

func (r *followTask) followStatus(s GroupTaskStatus) bool {
	r.State, r.Next = s.State, "wait"
	leader := r.Role == "leader"
	// A reply may have reached a bystander while its copy to the leader
	// is still queued or has failed. Never treat it as a confirmed handoff.
	// A verified reply can arrive before the question's own receipt.
	// Show the answer without changing the original delivery record.
	answered := s.State == "clarifying" && s.ClarificationReply != nil && s.ClarificationReply.State == "received"
	if r.Role == "assignee" && !answered {
		for _, reply := range []*GroupMessage{s.LastUpdate, s.Summary} {
			if reply != nil && slices.ContainsFunc(reply.Deliveries, func(d GroupDelivery) bool { return d.To == r.Peer && d.State != "delivered" }) {
				r.Next = "check_delivery"
				return true
			}
		}
	}
	if s.Assignee == "" {
		r.State = s.Phase
		switch s.Phase {
		case "contribute", "review", "finish":
			if s.Next == s.Phase {
				r.Next = s.Next
			}
		case "failed":
			r.Next = "check_delivery"
		default:
			return false
		}
	} else {
		switch s.State {
		case "waiting_confirmation":
			if !leader {
				r.Next = "review_assignment"
			} else if s.AssigneeDelivery != "delivered" {
				r.Next = "check_delivery"
			}
		case "clarifying":
			if s.ClarificationReply != nil {
				r.Next = s.NextAction
			} else if leader {
				r.Next = "answer_question"
			}
		case "accepted":
			if !leader {
				r.Next = "check_launch"
			}
		case "in_progress":
			if !leader {
				r.Next = "report_progress_or_result"
			}
		case "declined", "blocked":
			if !leader {
				return false
			}
			r.Next = "review_reason"
			if s.Seq == 0 && groupDeliveryFailed(s.AssigneeDelivery) {
				r.Next = "check_delivery"
			}
		case "completed":
			if leader {
				r.Next = "review_result"
			} else if r.Kind != "private_task" {
				return false
			}
		default:
			return false
		}
	}
	if s.NextAction == "wait_for_missing_updates" {
		r.Next = "wait_for_missing_updates"
	} else if s.ManualRetry != "" || s.pendingUpdate != nil {
		r.Next = "check_delivery"
	}
	return true
}
