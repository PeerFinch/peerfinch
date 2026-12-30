package main

import (
	"context"
	"errors"
)

const briefPageSize = 12
const briefPreview = 160

var errTaskHistory = errors.New("use history with one peer and either tasks=true with optional before or a task_id")

type privateBrief struct {
	DisplayName   string `json:"display_name,omitempty"`
	TaskID        string `json:"task_id"`
	Peer          string `json:"peer"`
	Leader        string `json:"leader"`
	Created       int64  `json:"created"`
	State         string `json:"state"`
	Text          string `json:"text"`
	TextTruncated bool   `json:"text_truncated,omitempty"`
}

type taskReadback struct {
	ResultDelivery string `json:"result_delivery,omitempty"`
	Reason         string `json:"reason,omitempty"`
	NextAction     string `json:"next_action,omitempty"`
	privateBrief
	Result       string           `json:"result,omitempty"`
	Evidence     string           `json:"evidence,omitempty"`
	Verification string           `json:"verification,omitempty"`
	Delivery     *taskFileReceipt `json:"delivery,omitempty"`
}

// The file and its completion note travel separately. A stored copy
// of the first does not assert receipt of the second.
func resultDelivery(s GroupTaskStatus) string {
	if s.Summary == nil {
		return ""
	}
	if len(s.Summary.Deliveries) == 0 {
		return "received"
	}
	return s.Summary.Deliveries[0].State
}

// Resolve once per view against this pair's pinned identity. The owner's
// address-book label never enters a task, its evidence or a file receipt.
func (p *Profile) taskPeerName(g *groupState) string {
	for _, m := range g.active {
		if m.Name == g.privatePeer {
			return p.peerNames(p.localNames(), m.Name, m.Pin).DisplayName
		}
	}
	return ""
}

func taskBrief(peer string, s GroupTaskStatus) privateBrief {
	return privateBrief{TaskID: s.TaskID, Peer: peer, Leader: s.Leader, Created: s.CreatedAt, State: s.State, Text: s.Text}
}

// Keep this path structurally read-only. Never dispatch through the action
// handler, even for a task whose text describes a valid operation.
func (p *Profile) taskHistory(ctx context.Context, raw []byte, incoming bool) (History, error) {
	var zero History
	var in Filter
	fields := strictInputFields(raw, 8<<10, &in)
	if incoming || fields == nil || in.Peer == "" ||
		!(bool(in.Tasks) && fields.only("peer", "tasks", "before") ||
			validID.MatchString(string(in.TaskID)) && fields.only("peer", "task_id")) ||
		in.Before != "" && !validID.MatchString(string(in.Before)) {
		return zero, errTaskHistory
	}
	return p.readTaskHistory(ctx, in.Peer, string(in.TaskID), string(in.Before))
}

func (p *Profile) readTaskHistory(ctx context.Context, peer, id, before string) (History, error) {
	var zero History
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	g, err := p.privateChannel(peer)
	if err != nil {
		return zero, err
	}
	if _, err = p.confirmFilePeer(g); err != nil {
		return zero, err
	}
	h := History{Source: Notice, Messages: []View{}}
	if id == "" {
		briefs, cursor, err := p.privateBriefs(ctx, g, before)
		if err != nil {
			return zero, err
		}
		if len(briefs) != 0 {
			display := p.taskPeerName(g)
			for i := range briefs {
				briefs[i].DisplayName = display
			}
		}
		h.Tasks, h.NextBefore = &briefs, cursor
	} else {
		s, receipt, err := p.privateTaskResult(ctx, g, id)
		if err != nil {
			return zero, err
		}
		h.Task = &taskReadback{ResultDelivery: resultDelivery(s), Reason: s.Reason, NextAction: s.NextAction, privateBrief: taskBrief(g.privatePeer, s), Delivery: receipt, Evidence: s.Evidence}
		h.Task.DisplayName = p.taskPeerName(g)
		if s.Summary != nil {
			h.Task.Result = s.Summary.Text
		}
		if s.Verification != nil {
			h.Task.Verification = s.Verification.Text
		}
	}
	if _, err = p.confirmFilePeer(g); err != nil {
		return zero, err
	}
	return p.savedMailStatus(h), ctx.Err()
}

// A cursor must name an assignment in this pinned pair. A new arrival at
// the front cannot displace an older task from the next page.
func (p *Profile) privateBriefs(ctx context.Context, g *groupState, before string) ([]privateBrief, string, error) {
	events, err := p.visibleGroupEvents(g)
	if err != nil {
		return nil, "", err
	}
	items := make([]privateBrief, 0, briefPageSize)
	for i := len(events) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		root := events[i]
		if !g.matchesPrivate(root.Header) || root.Header.Task.Op != "assign" {
			continue
		}
		id := root.postID()
		if before != "" {
			if id == before {
				// A surviving index alone is not a valid page boundary.
				if _, err := p.reducePrivateTask(ctx, g, id, events); err != nil {
					return nil, "", errTaskHistory
				}
				before = ""
			}
			continue
		}
		if len(items) == briefPageSize {
			return items, items[len(items)-1].TaskID, nil
		}
		s, err := p.reducePrivateTask(ctx, g, id, events)
		if err != nil {
			return nil, "", err
		}
		b := taskBrief(g.privatePeer, s)
		if text := []rune(b.Text); len(text) > briefPreview {
			b.Text, b.TextTruncated = string(text[:briefPreview]), true
		}
		items = append(items, b)
	}
	if before != "" {
		return nil, "", errTaskHistory
	}
	return items, "", nil
}
