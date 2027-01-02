package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// This is a separate wire kind under the reserved group envelope. Clients
// without private tasks reject the unknown kind. No roster is ever sent.
// Both participants reconstruct the same immutable pair from authenticated
// transport identities. Even a valid public roster cannot change the pair.
const privateKind = "private"

var errTaskUpdateWait = errors.New("previous update not delivered. Check status.pending_update and wait for the original receipt before sending another step")

var errPrivateTask = errors.New("use task PEER with one verified contact and a private task operation")

func (h groupHeader) taskPostKind() bool { return h.Kind == "post" || h.Kind == privateKind }

// Check only the private sender's exact in-flight copy. A refused
// approval, a task cancellation and a stopped retry are distinct.
func (p *Profile) privateReportAfterStop(g *groupState, root groupEvent, brief GroupMessage, events []groupEvent) bool {
	if g.privatePeer == "" || root.Author != p.self.Name || root.Header.Task.Op != "assign" || len(brief.Deliveries) != 1 {
		return false
	}
	d := brief.Deliveries[0]
	if d.State != "cancelled" || d.To != g.privatePeer || !validID.MatchString(d.ID) {
		return false
	}
	e, ok := p.verifiedMail("sent", d.ID)
	if !ok || e.State != "awaiting_receipt" || e.Message.From != p.self.Name || e.Message.To != g.privatePeer ||
		e.Message.Text != root.Header.encode(brief.Text) {
		return false
	}
	if _, pinned := memberAt(g.active, g.privatePeer, e.PeerFingerprint); !pinned {
		return false
	}
	for _, ev := range events {
		if ev.InboxID != "" && ev.Author == g.privatePeer && ev.Pin == e.PeerFingerprint &&
			g.taskReplyBy(ev.Header, ev.Author, root) && dispatchReply(ev.Header.Task.Op) {
			return true
		}
	}
	return false
}

func (p *Profile) privateDir(id string) string {
	return filepath.Join(p.path, "private-tasks", id)
}

func (p *Profile) privatePair(peer, pin string) (*groupState, error) {
	members := []groupMember{{p.self.Name, hash(p.card().Key), 1}, {peer, pin, 1}}
	if !validGroupMembers(members, 1) {
		return nil, errPrivateTask
	}
	if members[0].Pin > members[1].Pin {
		members[0], members[1] = members[1], members[0]
	}
	id := hash([]byte("peerfinch/private-task/v1/" + taskMembersHash(members)))[:32]
	snapshot := groupEvent{Header: groupHeader{Kind: "roster", ID: id, Revision: 1, Members: members}}
	return &groupState{privatePeer: peer, latest: snapshot, snapshots: map[int]groupEvent{1: snapshot}, active: members, status: "active"}, nil
}

func (p *Profile) privateChannel(query string) (*groupState, error) {
	name, pin, err := p.resolveTarget(query)
	if err != nil {
		return nil, err
	}
	c, err := p.get(name)
	if err != nil || c.Policy == Blocked || pin != "" && hash(c.Key) != pin {
		return nil, errBlocked
	}
	return p.privatePair(name, hash(c.Key))
}

func (g *groupState) matchesPrivate(h groupHeader) bool {
	return g != nil && g.privatePeer != "" && h.Kind == privateKind && h.Revision == 1 &&
		h.ID == g.latest.Header.ID && h.Task != nil && h.Task.Roster == taskRoster(g)
}

func (p *Profile) privateEnvelope(h groupHeader, peer, pin string) (*groupState, error) {
	g, err := p.privatePair(peer, pin)
	if err != nil || !g.matchesPrivate(h) {
		return nil, errPrivateTask
	}
	return g, nil
}

func (p *Profile) arrivalChannel(h groupHeader, sender Contact) (*groupState, error) {
	if h.Kind == privateKind {
		return p.privateEnvelope(h, sender.Name, hash(sender.Key))
	}
	return p.loadGroup(h.ID)
}

// A private event has exactly one other recipient, no attachments, mentions,
// roster operations, group writing steps, history copies or added helpers.
func (h groupHeader) validPrivate(author, body string, files int) bool {
	if h.Revision != 1 || h.Task == nil || len(h.Members) != 0 || len(h.Mentions) != 0 ||
		h.Since != 0 || h.Name != "" || h.HistorySince != 0 || h.TaskSince != 0 ||
		h.Title != "" || len(h.Parents) != 0 || h.Task.Review || files != 0 ||
		strings.TrimSpace(body) == "" || !validHash.MatchString(h.Task.Roster) {
		return false
	}
	if h.Task.Op == "verify" {
		return validID.MatchString(h.ReplyTo) && h.Task.Seq > 0 && h.Task.Evidence == "" && len(h.Task.Assignments) == 0
	}
	if h.Task.Op != "assign" && h.Task.Op != "cancel" && !dispatchReply(h.Task.Op) {
		return false
	}
	h.Kind = "post"
	return h.validTask(author, body, files)
}

// A normal direct inbox can show private tasks. Keep ordinary groups out of
// peer-filtered results, including malformed and unrecognized wire records.
func groupOnly(text string) bool {
	if !strings.HasPrefix(text, groupPrefix) {
		return false
	}
	h, _, ok := parseGroup(text)
	return !ok || h.Kind != privateKind
}

func isPrivateTask(text string) bool {
	return strings.HasPrefix(text, groupPrefix) && !groupOnly(text)
}

type PrivateTaskInput struct {
	RetryOf    string   `json:"retry_of,omitempty" jsonschema:"CLI begin or progress only. Exact refused update ID, with fresh approval and a new request ID."`
	Files      []string `json:"files,omitempty" jsonschema:"CLI deliver only. One to four approved basenames from share/ or sha256:HEX:NAME for share/pf-HEX-NAME with its actual lowercase SHA-256."`
	Approved   bool     `json:"approved,omitempty" jsonschema:"CLI only. Explicit approval for this delivery, replacing a refused update or resuming this job in the original chat."`
	DeliveryID string   `json:"delivery_id,omitempty" jsonschema:"CLI complete only. Exact ID of this task's delivered file message."`
	Op         string   `json:"op" jsonschema:"assign, list, status, decline, clarify, cancel or verify with one trusted peer. Accept, claim, begin, progress, block, resume, deliver, complete and stop require this chat's CLI."`
	TaskID     string   `json:"task_id,omitempty" jsonschema:"Required except for assign and list."`
	Text       string   `json:"text,omitempty" jsonschema:"Private assignment, update, reason, result or verification note shared with this peer."`
	Evidence   string   `json:"evidence,omitempty" jsonschema:"Required for complete. Describe concrete verification."`
	Here       bool     `json:"here,omitempty" jsonschema:"CLI accept only. Claim the approved work in this turn."`
	RequestID  string   `json:"request_id,omitempty" jsonschema:"Optional 32 lowercase hex digits. Reuse only for retries of the same outgoing post to this peer."`
}

func (in PrivateTaskInput) task(peer string) (GroupTaskInput, error) {
	t := GroupTaskInput{Op: in.Op, TaskID: in.TaskID, Text: in.Text, Evidence: in.Evidence, Here: in.Here}
	if in.RetryOf != "" || in.Approved {
		if (in.Op != "begin" && in.Op != "progress") || !in.Approved || !validID.MatchString(in.RetryOf) || !validID.MatchString(in.RequestID) {
			return t, errPrivateTask
		}
		t.retryOf = in.RetryOf
	}
	if in.Files != nil || in.DeliveryID != "" && (in.Op != "complete" || !validID.MatchString(in.DeliveryID)) ||
		strings.Contains(in.Evidence, "\n"+deliveryMarker) || in.RequestID != "" && !validID.MatchString(in.RequestID) {
		return t, errPrivateTask
	}
	switch in.Op {
	case "list", "status", "stop", "claim", "accept":
		if in.RequestID != "" {
			return t, errPrivateTask
		}
	case "assign":
		t.Assignee = peer
	case "verify":
		// Same input requirements as cancellation. Only the original
		// assigning agent may verify the particular delivered result.
		check := t
		check.Op = "cancel"
		if check.validate() != nil {
			return t, errPrivateTask
		}
		return t, nil
	case "cancel", "clarify", "decline", "begin", "progress", "block", "complete":
	default:
		return t, errPrivateTask
	}
	if t.validate() != nil {
		return t, errPrivateTask
	}
	return t, nil
}

func (p *Profile) privateTaskCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) > 0 && args[0] == "--receipts" {
		return p.privateReceiptsCommand(ctx, args, out)
	}
	// Drafts have their own local operations. Never interpret their input as
	// a task post, even when an argument or an approval flag is missing.
	if len(args) > 0 && args[0] == "--draft" {
		return p.privateDraftListCommand(ctx, args, out)
	}
	if len(args) > 1 && args[1] == "--draft" {
		return p.privateDraftCommand(ctx, args, in, out)
	}
	// A receipt never accepts JSON or enters the task action path.
	if len(args) > 1 && args[1] == "--receipt" || len(args) == 1 && args[0] == "--receipt" {
		return p.privateReceiptCommand(ctx, args, out)
	}
	if len(args) != 1 {
		return errPrivateTask
	}
	data, err := io.ReadAll(io.LimitReader(in, MaxText*6+4097))
	if err != nil || len(data) > MaxText*6+4096 || !utf8.Valid(data) {
		return errPrivateTask
	}
	var input PrivateTaskInput
	fields := strictInputFields(data, MaxText*6+4096, &input)
	if fields == nil || !fields.only("op", "task_id", "text", "evidence", "here", "request_id", "delivery_id", "files", "approved", "retry_of") ||
		input.Op == "deliver" && !fields.only("op", "task_id", "request_id", "files", "approved") ||
		input.Op == "resume" && !fields.only("op", "task_id", "approved") ||
		fields["retry_of"] != nil && (input.RetryOf == "" || !fields.only("op", "task_id", "text", "request_id", "retry_of", "approved")) ||
		input.Op != "deliver" && input.Op != "resume" && (fields["approved"] != nil && input.RetryOf == "" || fields["files"] != nil) ||
		fields["delivery_id"] != nil && (input.Op != "complete" || input.DeliveryID == "") {
		return errPrivateTask
	}
	v, err := p.privateTaskAction(ctx, args[0], input)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(v)
}

type privateTaskStatus struct {
	DisplayName    string             `json:"display_name,omitempty"`
	PendingUpdate  *GroupDelivery     `json:"pending_update,omitempty"`
	RetryableID    string             `json:"retryable_id,omitempty"`
	CanResume      bool               `json:"can_resume,omitempty"`
	FileAttempts   []*taskFileReceipt `json:"file_attempts,omitempty"`
	ResultDelivery string             `json:"result_delivery,omitempty"`
	Delivery       *taskFileReceipt   `json:"delivery,omitempty"`
	DispatchStatus
	Peer         string          `json:"peer"`
	TaskID       string          `json:"task_id"`
	Leader       string          `json:"leader"`
	Text         string          `json:"text"`
	Next         string          `json:"next"`
	Allowed      bool            `json:"allowed"`
	Summary      *GroupMessage   `json:"summary,omitempty"`
	Verification *GroupMessage   `json:"verification,omitempty"`
	ManualRetry  string          `json:"manual_retry,omitempty"`
	FailedPosts  []GroupMessage  `json:"failed_posts,omitempty"`
	Deliveries   []GroupDelivery `json:"deliveries,omitempty"`
	Source       string          `json:"source_notice"`
}

type privateTaskChange struct {
	Peer       string             `json:"peer"`
	TaskID     string             `json:"task_id"`
	PostID     string             `json:"post_id"`
	Assignment *taskListing       `json:"assignment,omitempty"`
	Launch     string             `json:"launch,omitempty"`
	Executions []privateExecution `json:"private_executions,omitempty"`
	Reason     string             `json:"reason,omitempty"`
	Deliveries []GroupDelivery    `json:"deliveries"`
	Source     string             `json:"source_notice"`
}

func (p *Profile) privateTaskAction(ctx context.Context, peer string, in PrivateTaskInput) (any, error) {
	g, err := p.privateChannel(peer)
	if err != nil {
		return nil, err
	}
	peer = g.privatePeer
	if in.RetryOf != "" && in.Op != "begin" && in.Op != "progress" {
		return nil, errPrivateTask
	}
	if in.Op == "deliver" {
		return p.deliverTaskFiles(ctx, g, in)
	}
	if in.Op == "resume" {
		return p.resumePrivateTask(ctx, g, in)
	}
	t, err := in.task(peer)
	if err != nil {
		return nil, err
	}
	id := g.latest.Header.ID
	switch t.Op {
	case "list":
		tasks, err := p.taskListings(g)
		if err != nil {
			return nil, err
		}
		return map[string]any{"peer": peer, "tasks": tasks, "source_notice": Notice}, nil
	case "status":
		s, delivery, err := p.privateTaskResult(ctx, g, t.TaskID)
		if err != nil {
			return nil, err
		}
		attempts, err := p.fileAttempts(ctx, g, s)
		if err != nil {
			return nil, err
		}
		_, allowed, canResume := p.privateTaskAccess(g, s)
		var retryable string
		if s.refusedUpdate != "" {
			check := s
			check.ManualRetry = ""
			if grant, ok := p.dispatchPermission(g, check); ok && grant.Claimed {
				retryable = s.refusedUpdate
			}
		}
		return privateTaskStatus{DisplayName: p.taskPeerName(g), PendingUpdate: s.pendingUpdate, RetryableID: retryable, CanResume: canResume, FileAttempts: attempts, ResultDelivery: resultDelivery(s), Delivery: delivery, DispatchStatus: s.DispatchStatus, Peer: peer, TaskID: t.TaskID, Leader: s.Leader,
			Text: s.Text, Next: s.Next, Allowed: allowed, Summary: s.Summary, Verification: s.Verification,
			ManualRetry: s.ManualRetry, FailedPosts: s.FailedPosts, Deliveries: s.Deliveries, Source: Notice}, nil
	case "stop":
		unlock, err := p.lockGroups(ctx)
		if err != nil {
			return nil, err
		}
		defer unlock()
		if err := os.Remove(p.dispatchPath(id, t.TaskID)); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		return map[string]any{"peer": peer, "task_id": t.TaskID, "allowed": false}, nil
	case "claim":
		c, err := p.claimOn(ctx, id, t.TaskID, g)
		if err != nil {
			return nil, err
		}
		return map[string]any{"peer": peer, "task_id": c.TaskID, "claimed": c.Claimed, "text": c.Text, "source_notice": c.Source}, nil
	}
	if p.running() && p.connectorVersion() != version {
		return nil, errors.New("upgrade this agent's receiver before sending private tasks")
	}
	var r GroupChange
	if t.Op == "accept" {
		r, err = p.acceptOn(ctx, id, t.TaskID, t.Here, chatTarget.adapter, g)
	} else {
		r, err = p.submitPrivateTask(ctx, g, t, in.RequestID, in.DeliveryID)
	}
	if err != nil {
		return nil, err
	}
	result := privateTaskChange{Peer: peer, TaskID: r.TaskID, PostID: r.PostID, Launch: r.Launch, Reason: r.Reason, Source: Notice}
	if r.Launch == "here" {
		result.Executions = []privateExecution{{peer, r.TaskID, "claim"}}
		result.Source = privatePreviewNotice
	}
	result.Deliveries = p.awaitDeliveries(ctx, r.Deliveries)
	if t.Op == "assign" {
		if s, err := p.taskStatus(g, r.TaskID); err == nil {
			listing := s.listing()
			result.Assignment = &listing
		}
	}
	return result, nil
}

// Lock through validation and queueing. Receipt waits must happen after
// release so either participant can still make approval decisions.
func (p *Profile) submitPrivateTask(ctx context.Context, g *groupState, t GroupTaskInput, requestID, deliveryID string) (GroupChange, error) {
	unlock, err := p.lockGroups(ctx)
	if err != nil {
		return GroupChange{}, err
	}
	defer unlock()
	if t.Op == "verify" {
		if _, _, err := p.privateTaskResult(ctx, g, t.TaskID); err != nil {
			return GroupChange{}, err
		}
	}
	if deliveryID != "" {
		if err := p.linkTaskDelivery(ctx, g, &t, deliveryID); err != nil {
			return GroupChange{}, err
		}
	}
	return p.privatePost(ctx, g, t, requestID)
}

// The caller holds .groups.lock, shared with acceptance, claim and stop.
// A stable request ID gives the same existing outgoing post even after a
// lost CLI response. Never create a second copy for a failed delivery.
func (p *Profile) privatePost(ctx context.Context, g *groupState, t GroupTaskInput, requestID string) (GroupChange, error) {
	var result GroupChange
	self := hash(p.card().Key)
	id := g.latest.Header.ID
	if requestID != "" {
		if !validID.MatchString(requestID) {
			return result, errPrivateTask
		}
		key := groupEvent{Header: groupHeader{ID: id, Kind: privateKind, Nonce: requestID}, Pin: self}
		var previous groupEvent
		if err := readJSON(key.path(p), &previous); !os.IsNotExist(err) {
			h := previous.Header
			if err != nil || previous.InboxID != "" || previous.RetryOf != t.retryOf || !g.matchesPrivate(h) || h.Nonce != requestID ||
				h.Task.Op != t.Op || h.Task.Evidence != t.Evidence || h.ReplyTo != t.TaskID {
				return result, errPrivateTask
			}
			m, err := p.groupMessage(previous, g, p.localNames())
			if err != nil || m.Text != t.Text {
				return result, errPrivateTask
			}
			return GroupChange{TaskID: m.Task.TaskID, PostID: m.PostID, Deliveries: m.Deliveries}, nil
		}
	}
	if t.Op == "complete" && !strings.Contains(t.Evidence, "\n"+deliveryMarker) {
		reserved, err := p.reservedFiles(g, "", t.TaskID)
		if err != nil {
			return result, err
		}
		if len(reserved) != 0 {
			return result, errTaskFileMissing
		}
	}
	h, err := p.taskPost(g, t)
	if err != nil {
		return result, err
	}
	h.Kind = privateKind
	if requestID != "" {
		h.Nonce = requestID
	}
	if !g.matchesPrivate(h) || !h.valid(p.self.Name, self, t.Text, 0) || len(h.encode(t.Text)) > MaxText {
		return result, errPrivateTask
	}
	var target groupTarget
	for _, m := range g.active {
		if m.Name == g.privatePeer {
			target = groupTarget{m.Name, m.Pin}
		}
	}
	// An idempotent replay returned above. Never attach another chat's
	// origin to it, or claim an older assignment that had no marker.
	var origin privateReceiptScope
	if t.Op == "assign" {
		origin, _ = p.receiptScope(g.privatePeer)
	}
	event := groupEvent{RetryOf: t.retryOf, Header: h, Author: p.self.Name, Pin: self, At: time.Now().UnixMilli()}
	delivery, err := p.queueGroup(ctx, []groupTarget{target}, h.encode(t.Text), nil)
	if err != nil {
		return result, err
	}
	if len(delivery) != 1 || delivery[0].ID == "" {
		return result, errPrivateTask
	}
	event.Deliveries = delivery
	if origin.chat != "" {
		p.markPrivateAssignment(&event, origin, t.Text)
	}
	if err := p.indexGroup(event); err != nil {
		_ = p.cancel(delivery[0].ID)
		return result, err
	}
	result.PostID, result.TaskID, result.Deliveries = event.postID(), t.TaskID, delivery
	if t.Op == "assign" {
		result.TaskID = result.PostID
	}
	if t.Op == "block" || t.Op == "complete" || t.Op == "decline" {
		_ = os.Remove(p.dispatchPath(id, t.TaskID))
	}
	return result, nil
}

// Read the grant and listener together. A restart between independent
// checks must never make one snapshot both allowed and resumable.
func (p *Profile) privateTaskAccess(g *groupState, s GroupTaskStatus) (grant dispatchGrant, allowed, canResume bool) {
	grant, a, bound := p.dispatchBinding(g, s)
	allowed = bound && grant.Run == a.ID
	if bound && !allowed && g.privatePeer != "" && s.State == "in_progress" && s.Leader == g.privatePeer &&
		s.Next == "work" && s.Reason == "" && grant.Claimed && validID.MatchString(grant.Run) && validID.MatchString(a.ID) {
		// Offer the existing claim only in the same chat, for its original
		// lifetime. Only the approved resume operation can save this change.
		grant.Run, canResume = a.ID, true
	}
	return grant, allowed, canResume
}

func (p *Profile) resumePrivateTask(ctx context.Context, g *groupState, in PrivateTaskInput) (any, error) {
	if in.Op != "resume" || !in.Approved || !validID.MatchString(in.TaskID) || in.RequestID != "" || in.DeliveryID != "" ||
		in.Here || in.Text != "" || in.Evidence != "" || in.Files != nil {
		return nil, errPrivateTask
	}
	unlock, err := p.lockGroups(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if _, err = boundWorker(p); err != nil {
		return nil, err
	}
	current, err := p.checkedPrivateTask(ctx, g, in.TaskID)
	if err != nil {
		return nil, err
	}
	grant, _, ok := p.privateTaskAccess(g, current)
	if !ok {
		return nil, errTaskPermission
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = writeJSON(p.dispatchPath(current.GroupID, current.TaskID), grant); err != nil {
		return nil, err
	}
	return map[string]any{"task_id": in.TaskID, "peer": g.privatePeer, "resumed": true, "expires": grant.Expires,
		"next_action": "check_existing_work", "source_notice": "Resume only the approved job. Check existing work and file attempts before continuing. Do not claim or begin a second time."}, nil
}
