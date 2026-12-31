package main

// Only the current clarification is relevant. A linked ordinary post
// records activity, never acceptance or the adequacy of an answer.
type clarificationReply struct {
	QuestionPostID string `json:"question_post_id"`
	ReplyPostID    string `json:"reply_post_id"`
	State          string `json:"state"`
}

const clarificationNotice = " A clarification_reply links the leader's group reply to the latest clarification. " +
	"Only received or delivered confirms storage by the assignee. The task still awaits a decision. " +
	"Check the thread before asking again. Do not resend or begin work."

func (p *Profile) liveTaskView(g *groupState, id string, events []groupEvent) (GroupTaskStatus, error) {
	live, err := p.taskStatusFromPosts(g, id, events)
	if err == nil && live.State == "clarifying" {
		p.noteClarificationReply(g, &live, events)
	}
	return live, err
}

// Used only by local status and progress views. The task reducer, dispatch
// permissions and offer sequence do not consume these hints.
func (p *Profile) noteClarificationReply(g *groupState, s *GroupTaskStatus, posts []groupEvent) {
	q := s.LastUpdate
	if g.privatePeer != "" || s.State != "clarifying" || q == nil || q.Task == nil || q.Task.Op != "clarify" ||
		q.From != s.Assignee || p.self.Name != s.Leader && p.self.Name != s.Assignee ||
		s.NextAction != "answer_question" && s.NextAction != "wait_for_clarification" {
		return
	}
	var assignee groupMember
	for _, m := range g.active {
		if m.Name == s.Assignee {
			assignee = m
			break
		}
	}
	if assignee.Name == "" || assignee.Since > s.revision {
		return
	}
	var reader verifiedMailReader
	// Both inputs retain local history order. Ignore replies to older
	// questions even when those replies were received more recently.
	for i := len(posts) - 1; i >= 0; i-- {
		e := posts[i]
		h := e.Header
		if e.Historical || h.Kind != "post" || h.Task != nil || h.ReplyTo != q.PostID ||
			h.ID != s.GroupID || h.Revision < s.revision || e.Author != s.Leader {
			continue
		}
		state := "received"
		if p.self.Name == s.Leader {
			// Only this recipient's receipt counts. A bystander can get
			// the post while the assigned member is still offline.
			var err error
			state, err = p.groupPostReceipt(&reader, e, assignee)
			if err != nil || !taskSentState(state) {
				continue
			}
		} else {
			mail, ok := reader.read(p, "inbox", e.InboxID)
			if !ok || mail.State != "received" || mail.ReceivedAt != e.At || e.At <= 0 || len(e.Deliveries) != 0 ||
				!matchesGroupActivity(mail, e, s.Leader, p.self.Name, e.Pin) {
				continue
			}
		}
		s.ClarificationReply = &clarificationReply{q.PostID, e.postID(), state}
		s.UpdatedAt = max(s.UpdatedAt, e.At)
		s.NextAction = "review_clarification_reply"
		if state != "received" && state != "delivered" {
			s.NextAction = "check_delivery"
		}
		s.Source += clarificationNotice
		return
	}
}
