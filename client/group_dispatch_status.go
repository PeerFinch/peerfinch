package main

import "time"

// DispatchStatus describes one assignee's verified updates. AssigneeDelivery is
// the leader's local receipt for the brief and never establishes acceptance.
type DispatchStatus struct {
	State            string        `json:"state,omitempty"`
	Assignee         string        `json:"assignee,omitempty"`
	AssigneeDelivery string        `json:"assignee_delivery,omitempty"`
	CreatedAt        int64         `json:"created_at,omitempty"`
	UpdatedAt        int64         `json:"updated_at,omitempty"`
	AcceptedAt       int64         `json:"accepted_at,omitempty"`
	StartedAt        int64         `json:"started_at,omitempty"`
	Seq              int           `json:"seq,omitempty"`
	LastUpdate       *GroupMessage `json:"last_update,omitempty"`
	Reason           string        `json:"reason,omitempty"`
	Timeout          string        `json:"timeout,omitempty"`
	NextAction       string        `json:"next_action,omitempty"`
	Actions          []string      `json:"actions,omitempty"`
	Evidence         string        `json:"evidence,omitempty"`
}

// Shared by posting and replay. The leader's cancellation has no position
// in the assignee's sequence and can race an update in flight.
func dispatchTransition(state, op string) string {
	switch state {
	case "waiting_confirmation", "clarifying":
		switch op {
		case "accept":
			return "accepted"
		case "clarify":
			return "clarifying"
		case "decline":
			return "declined"
		}
	case "accepted":
		if op == "begin" {
			return "in_progress"
		}
	case "in_progress":
		switch op {
		case "progress":
			return "in_progress"
		case "complete":
			return "completed"
		}
	default:
		return ""
	}
	if op == "block" {
		return "blocked"
	}
	return ""
}

func (p *Profile) dispatchStatus(g *groupState, s GroupTaskStatus, root groupEvent, book aliasBook, events []groupEvent) (GroupTaskStatus, error) {
	s.State = "waiting_confirmation"
	// groupPosts has already checked membership and deduplicated post IDs.
	// A second published post claiming the same sequence is a conflict.
	updates := make(map[int]GroupMessage)
	var cancel, verification *GroupMessage
	var failedSeq, verifiedSeq int
	var refused string
	for _, e := range events {
		if !g.taskReplyBy(e.Header, e.Author, root) || e.Header.Task.Op == "assist" {
			continue
		}
		msg, err := p.groupMessage(e, g, book)
		if err != nil || !e.Header.valid(e.Author, e.Pin, msg.Text, len(msg.Files)) {
			return s, errTask
		}
		t := e.Header.Task
		if msg.Unpublished {
			s.FailedPosts = append(s.FailedPosts, msg)
			if t.Op == "cancel" || t.Seq >= failedSeq {
				s.ManualRetry, failedSeq = t.Op, t.Seq
				refused = ""
				if g.privatePeer != "" && msg.From == p.self.Name && (t.Op == "begin" || t.Op == "progress") &&
					len(msg.Deliveries) == 1 && msg.Deliveries[0].State == "refused" {
					refused = msg.Deliveries[0].ID
				}
			}
			continue
		}
		if t.Op == "verify" {
			if verification != nil {
				return s, errTaskPhase
			}
			verification, verifiedSeq = &msg, t.Seq
			continue
		}
		if t.Op == "cancel" {
			if cancel != nil {
				return s, errTaskPhase
			}
			cancel = &msg
			continue
		}
		if _, exists := updates[t.Seq]; exists {
			return s, errTaskPhase
		}
		updates[t.Seq] = msg
	}

	// Only a contiguous prefix can authorize a next step. A missing earlier
	// event may still arrive after an apparently final result.
	for {
		msg, ok := updates[s.Seq+1]
		if !ok {
			break
		}
		next := dispatchTransition(s.State, msg.Task.Op)
		if next == "" {
			return s, errTaskPhase
		}
		// A previous client may already have queued several updates.
		// Track the first unconfirmed step, even if a later one arrived.
		if g.privatePeer != "" && s.Assignee == p.self.Name && s.pendingUpdate == nil {
			if len(msg.Deliveries) != 1 || msg.Deliveries[0].To != g.privatePeer {
				return s, errTask
			}
			if msg.Deliveries[0].State != "delivered" {
				s.pendingUpdate = &msg.Deliveries[0]
			}
		}
		s.Seq++
		s.State, s.UpdatedAt = next, max(s.UpdatedAt, msg.Created)
		s.LastUpdate, s.Reason = &msg, ""
		switch msg.Task.Op {
		case "clarify", "decline", "block":
			s.Reason = msg.Text
		case "accept":
			s.AcceptedAt = msg.Created
		case "begin":
			s.StartedAt = msg.Created
		case "complete":
			s.Summary, s.Evidence = &msg, msg.Task.Evidence
			s.LastUpdate = nil
		}
	}
	if verification != nil {
		if g.privatePeer == "" || cancel != nil || verifiedSeq != s.Seq || s.State != "completed" || s.Summary == nil {
			return s, errTaskPhase
		}
		s.State, s.Verification = "verified", verification
		s.UpdatedAt = max(s.UpdatedAt, verification.Created)
	} else if cancel != nil {
		s.State, s.Reason, s.LastUpdate = "cancelled", cancel.Text, cancel
		s.UpdatedAt = max(s.UpdatedAt, cancel.Created)
		s.Summary, s.Evidence = nil, ""
	} else if len(updates) == 0 && groupDeliveryFailed(s.AssigneeDelivery) {
		// A copy reaching an observer cannot rescue the assignee's copy.
		s.State, s.Reason = "blocked", "delivery_failed"
	}
	s.dispatchNext(p.self.Name, time.Now().UnixMilli())
	if g.privatePeer != "" && s.State == "completed" {
		if s.Leader == p.self.Name {
			s.Actions = []string{"verify"}
		} else {
			s.NextAction = "wait_for_verification"
			if s.Summary == nil || len(s.Summary.Deliveries) != 1 || s.Summary.Deliveries[0].State != "delivered" {
				s.NextAction = "check_result_delivery"
			}
		}
	}
	if s.Next == "done" || s.ManualRetry != "cancel" && failedSeq <= s.Seq {
		s.ManualRetry = ""
	}
	if cancel == nil && s.Seq != len(updates) {
		if s.Next == "done" {
			return s, errTaskPhase
		}
		s.Next, s.Reason, s.NextAction, s.Timeout = "wait", "missing_updates", "wait_for_missing_updates", ""
		if g.privatePeer != "" && s.Assignee == p.self.Name && s.ManualRetry != "" {
			s.NextAction = "review_failed_post"
		}
	} else if s.ManualRetry != "" {
		s.NextAction = "review_failed_post"
		if failedSeq == s.Seq+1 && s.pendingUpdate == nil {
			s.refusedUpdate = refused
		}
	} else if s.pendingUpdate != nil && s.Next != "done" {
		s.NextAction = "check_previous_delivery"
	} else if s.Next == "decide" {
		// Status remains actionable when this delivery predates the current
		// listener. Do not replay private mail from before it was enabled.
		s.Actions = []string{"accept", "decline", "clarify"}
	}
	if s.Next == "done" && s.pendingUpdate != nil {
		// A legacy sender could publish a result ahead of an earlier
		// approval. Keep that pending step visible until its own ACK.
		if s.State == "completed" && s.Summary != nil && s.pendingUpdate.ID != s.Summary.ID {
			s.NextAction = "check_previous_delivery"
		} else {
			s.pendingUpdate = nil
		}
	}
	return s, nil
}

// Timeouts are local hints computed when reading status. They neither
// advance the sequence nor grant permission to retry or start work.
func (s *GroupTaskStatus) dispatchNext(self string, now int64) {
	s.Phase = s.State
	s.Next = "done"
	switch s.State {
	case "waiting_confirmation":
		s.Next, s.NextAction = "decide", "wait_for_confirmation"
		if self == s.Assignee {
			s.NextAction = "review_assignment"
		}
		if d := s.AssigneeDelivery; d != "" && d != "delivered" {
			s.Reason, s.NextAction = d, "check_delivery"
		} else if now-s.CreatedAt >= (10 * time.Minute).Milliseconds() {
			s.Timeout, s.Reason, s.NextAction = "acceptance_timeout", "acceptance_timeout", "check_confirmation"
		}
	case "clarifying":
		s.Next, s.NextAction = "decide", "wait_for_clarification"
		if self == s.Leader {
			s.NextAction = "answer_question"
		}
	case "accepted":
		s.Next, s.NextAction = "begin", "wait_for_start"
		if self == s.Assignee {
			s.NextAction = "check_launch"
		}
		if now-s.AcceptedAt >= (2 * time.Minute).Milliseconds() {
			s.Timeout, s.Reason, s.NextAction = "launch_timeout", "launch_timeout", "check_launch"
		}
	case "in_progress":
		s.Next, s.NextAction = "work", "wait_for_result"
		if self == s.Assignee {
			s.NextAction = "report_progress_or_result"
		}
	case "declined", "blocked":
		s.NextAction = "review_reason"
		if s.Seq == 0 && groupDeliveryFailed(s.AssigneeDelivery) {
			s.NextAction = "check_delivery_before_reassigning"
		}
	case "completed":
		s.NextAction = "review_result"
	case "cancelled", "verified":
		s.NextAction = "none"
	}
	if s.Next != "done" {
		s.Pending = []string{s.Assignee}
		if self != s.Assignee {
			s.Next = "wait"
		}
	}
}
