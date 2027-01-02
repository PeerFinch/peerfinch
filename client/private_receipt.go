package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var errPrivateReceiptUsage = errors.New("use as SELF task PEER --receipt TASK_ID [--until delivered|started|result --wait 1..180] in the assigning chat")
var errPrivateReceipt = errors.New("cannot verify this private assignment here. Check the original chat, contact and task ID. Do not resend")

// Keep the output independent of task status. Even a reason, a display name
// or the evidence on a completed task can contain private free text.
type privateReceiptFacts struct {
	Peer             string `json:"peer"`
	TaskID           string `json:"task_id"`
	State            string `json:"state"`
	AssigneeDelivery string `json:"assignee_delivery"`
	DecisionDelivery string `json:"decision_delivery,omitempty"`
	BriefDelivered   bool   `json:"brief_delivered"`
	Accepted         bool   `json:"accepted"`
	Started          bool   `json:"started"`
	ResultReceived   bool   `json:"result_received"`
	UpdatedAt        int64  `json:"updated_at"`
}

type privateReceipt struct {
	privateReceiptFacts
	ReceiverRunning *bool  `json:"receiver_running,omitempty"`
	NextAction      string `json:"next_action"`
	Outcome         string `json:"outcome"`
	Until           string `json:"until,omitempty"`
}

// Pin the chat as well as the local account, device grant and effective
// policy. A saved identity is enough, even without a running listener.
type privateReceiptScope struct {
	waitBinding
	pin, policy string
}

func (p *Profile) receiptScope(peer string) (privateReceiptScope, error) {
	var zero privateReceiptScope
	if _, err := p.boundQuestionChat(); err != nil {
		return zero, err
	}
	if p.checkFollowFolders() != nil {
		return zero, errPrivateReceipt
	}
	c, err := p.get(peer)
	if err != nil || c.Policy == Blocked {
		return zero, errBlocked
	}
	return p.receiptContactScope(c)
}

func (p *Profile) receiptContactScope(c Contact) (privateReceiptScope, error) {
	b, err := p.waitBinding(c)
	if err != nil || b.chat == "" {
		return privateReceiptScope{}, errPrivateReceipt
	}
	return privateReceiptScope{b, hash(c.Key), c.Policy}, nil
}

func (r privateReceipt) outcome() string {
	switch {
	case r.Until == "":
		return "snapshot"
	case r.Until == "delivered" && r.BriefDelivered, r.Until == "started" && r.Started, r.Until == "result" && r.ResultReceived:
		return "met"
	case r.State == "declined" || r.State == "cancelled" || r.State == "completed" || r.State == "verified":
		return "terminal"
	case r.Until == "delivered" && r.AssigneeDelivery == "cancelled":
		// A stopped retry cannot yield an ACK. New reports can still arrive.
		return "attention"
	case r.NextAction == "review_clarification" || r.State == "blocked" || r.NextAction == "review_failed_post":
		return "attention"
	}
	switch r.AssigneeDelivery {
	case "awaiting_owner", "awaiting_peer_upgrade", "awaiting_relay_permission", "awaiting_relay_update", "awaiting_top_up", "expired", "interrupted":
		return "attention"
	}
	return ""
}

// A receiver can publish the ACK while a receipt is being read. Replay
// once in that case, keeping the exact original brief pinned across reads.
var errReceiptChanged = errors.New("receipt changed during read")

func (p *Profile) receiptDelivery(e Entry, d GroupDelivery) (string, error) {
	if d.State != p.deliveryState(e) {
		return "", errReceiptChanged
	}
	state, err := p.followState(e)
	if err != nil {
		return "", errPrivateReceipt
	}
	// A private task uses a group envelope with a separate approval clock.
	state, err = p.approvalDeliveryState(e, state)
	if state == "interrupted" || err != nil || state == "awaiting_owner" && !p.followTaskApproval(e) {
		fresh, ok := p.verifiedMail("sent", d.ID)
		if !ok || fresh.Digest != e.Digest {
			return "", errPrivateReceipt
		}
		if fresh.State != e.State || d.State != p.deliveryState(fresh) {
			return "", errReceiptChanged
		}
		if state != "interrupted" || err != nil {
			return "", errPrivateReceipt
		}
	}
	return state, nil
}

// The leader's original sent copy and the assignee's contiguous reports are
// independent. A report may arrive after a lost ACK. Never infer delivery
// from such a report, open a linked file, or infer that work is still running.
func (p *Profile) readPrivateReceipt(ctx context.Context, g *groupState, task, until, digest string, thread []groupEvent) (privateReceipt, string, error) {
	var zero privateReceipt
	for range 2 {
		r, original, err := p.receiptSnapshot(ctx, g, task, until, digest, thread)
		if err != errReceiptChanged {
			return r, original, err
		}
		digest = original
	}
	return zero, "", errPrivateReceipt
}

func (p *Profile) receiptSnapshot(ctx context.Context, g *groupState, task, until, digest string, thread []groupEvent) (privateReceipt, string, error) {
	var zero privateReceipt
	var s GroupTaskStatus
	var err error
	if thread == nil {
		s, err = p.checkedPrivateTask(ctx, g, task)
	} else {
		// Listing partitions the pair's index once. Reuse the same receipt
		// checks without loading aliases or replaying every unrelated task.
		s, err = p.reducePrivateThread(ctx, g, task, thread, nil)
	}
	if ctx.Err() != nil {
		return zero, "", ctx.Err()
	}
	if err != nil || s.Leader != p.self.Name || s.Assignee != g.privatePeer || len(s.Deliveries) != 1 {
		return zero, "", errPrivateReceipt
	}
	d := s.Deliveries[0]
	if d.To != g.privatePeer || d.DeliveryUncertain || d.State != s.AssigneeDelivery {
		return zero, "", errPrivateReceipt
	}
	// Recheck the exact root and its queue. A missing outbox item is not a
	// receipt. Reject a replacement brief even if it reuses the same nonce.
	e, ok := p.verifiedMail("sent", d.ID)
	m := e.Message
	h, body, parsed := parseGroup(m.Text)
	_, pinned := memberAt(g.active, g.privatePeer, e.PeerFingerprint)
	if !ok || !pinned || !parsed || !g.matchesPrivate(h) || h.Task.Op != "assign" || h.postID(hash(p.card().Key)) != task ||
		m.From != p.self.Name || m.To != g.privatePeer || body != s.Text || !taskSentState(e.State) ||
		e.Historical || e.Foreground || e.Handoff != nil || digest != "" && digest != e.Digest {
		return zero, "", errPrivateReceipt
	}
	delivery, err := p.receiptDelivery(e, d)
	if err != nil {
		return zero, e.Digest, err
	}
	next := s.NextAction
	var decision string
	switch {
	case s.State == "cancelled" || s.State == "verified":
		msg, op, what := s.LastUpdate, "cancel", "cancellation"
		if s.State == "verified" {
			msg, op, what = s.Verification, "verify", "verification"
		}
		if msg == nil || msg.From != p.self.Name || len(msg.Deliveries) != 1 || msg.Deliveries[0].To != g.privatePeer || msg.Deliveries[0].DeliveryUncertain {
			return zero, "", errPrivateReceipt
		}
		d := msg.Deliveries[0]
		copy, ok := p.verifiedMail("sent", d.ID)
		h, body, parsed := parseGroup(copy.Message.Text)
		if !ok || !parsed || !g.matchesPrivate(h) || h.Task.Op != op || h.ReplyTo != task || h.postID(hash(p.card().Key)) != msg.PostID ||
			copy.Message.From != p.self.Name || copy.Message.To != g.privatePeer || copy.PeerFingerprint != e.PeerFingerprint ||
			body != msg.Text || !taskSentState(copy.State) || copy.Historical || copy.Foreground || copy.Handoff != nil {
			return zero, "", errPrivateReceipt
		}
		decision, err = p.receiptDelivery(copy, d)
		if err != nil {
			return zero, e.Digest, err
		}
		if decision == "awaiting_owner" {
			next = "review_" + what + "_approval"
		} else if decision != "delivered" {
			next = "check_" + what + "_delivery"
		}
	case next == "answer_question":
		// Ordinary private replies are outside the assignment log.
		next = "review_clarification"
	case delivery == "awaiting_owner" && next == "check_delivery":
		next = "review_approval"
	}
	r := privateReceipt{
		privateReceiptFacts: privateReceiptFacts{
			Peer: g.privatePeer, TaskID: task, State: s.State, AssigneeDelivery: delivery, DecisionDelivery: decision,
			BriefDelivered: delivery == "delivered", Accepted: s.AcceptedAt > 0, Started: s.StartedAt > 0,
			ResultReceived: (s.State == "completed" || s.State == "verified") && s.Summary != nil && s.Summary.From == g.privatePeer,
			UpdatedAt:      s.UpdatedAt,
		},
		NextAction: next, Until: until,
	}
	r.Outcome = r.outcome()
	return r, e.Digest, nil
}

// Task indexes and sent receipts are published by rename. Watch these
// directories instead of replaying the whole pair's history each second.
// Always replay periodically and at the deadline, even on coarse clocks.
func (p *Profile) receiptStamp(dir string) ([3]time.Time, error) {
	var stamp [3]time.Time
	if ok, _ := followDirExists(dir); !ok {
		return stamp, errPrivateReceipt
	}
	for i, path := range []string{filepath.Join(dir, "posts"), filepath.Join(p.path, "sent"), filepath.Join(p.path, "outbox")} {
		st, err := os.Lstat(path)
		if err != nil || !st.IsDir() || !privateAccountDir(st) {
			return stamp, errPrivateReceipt
		}
		stamp[i] = st.ModTime()
	}
	return stamp, nil
}

func (p *Profile) privateReceiptCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 3 && len(args) != 7 || args[1] != "--receipt" || !validID.MatchString(args[2]) {
		return errPrivateReceiptUsage
	}
	peer := strings.TrimPrefix(args[0], "@")
	if !handle.MatchString(peer) || peer == p.self.Name || peer == "me" {
		return errPrivateReceiptUsage
	}
	var until string
	var deadline time.Time
	if len(args) == 7 {
		until = args[4]
		seconds, err := strconv.Atoi(args[6])
		if args[3] != "--until" || until != "delivered" && until != "started" && until != "result" || args[5] != "--wait" ||
			err != nil || seconds < 1 || seconds > 180 || strconv.Itoa(seconds) != args[6] {
			return errPrivateReceiptUsage
		}
		deadline = time.Now().Add(time.Duration(seconds) * time.Second)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	scope, err := p.receiptScope(peer)
	if err != nil {
		return err
	}
	g, err := p.privatePair(peer, scope.pin)
	if err != nil {
		return errPrivateReceipt
	}
	dir := p.privateDir(g.latest.Header.ID)
	var digest string
	for {
		before, err := p.receiptStamp(dir)
		if err != nil {
			return err
		}
		r, original, err := p.readPrivateReceipt(ctx, g, args[2], until, digest, nil)
		if err != nil {
			return err
		}
		digest = original
		if r.Outcome != "" || !time.Now().Before(deadline) {
			if r.Outcome == "" {
				r.Outcome = "timeout"
			}
			// Probe only this sender's existing endpoint, never the peer's.
			r.ReceiverRunning = reviewRunning(p)
			// A stale local view cannot tell whether the remote editor finished.
			// Give a concrete next step, preserving approval and terminal actions.
			if r.ReceiverRunning != nil && !*r.ReceiverRunning && (r.Outcome == "timeout" || r.Outcome == "snapshot") {
				switch r.NextAction {
				case "wait_for_result", "wait_for_start", "wait_for_confirmation":
					r.NextAction = "check_local_receiver"
				case "check_delivery":
					switch r.AssigneeDelivery {
					case "queued", "awaiting_peer", "awaiting_receipt":
						r.NextAction = "check_local_receiver"
					}
				}
			}
			if current, err := p.receiptScope(peer); err != nil || current != scope {
				return errPrivateReceipt
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			return json.NewEncoder(out).Encode(r)
		}
		for range 4 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(min(time.Second, time.Until(deadline))):
			}
			if current, err := p.receiptScope(peer); err != nil || current != scope {
				return errPrivateReceipt
			}
			after, err := p.receiptStamp(dir)
			if err != nil {
				return err
			}
			if after != before || !time.Now().Before(deadline) {
				break
			}
		}
	}
}
