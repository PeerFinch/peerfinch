package main

import (
	"bytes"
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

var errPrivateTask = errors.New("use task PEER with one verified contact and a private task operation")

func (h groupHeader) taskPostKind() bool { return h.Kind == "post" || h.Kind == privateKind }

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
	Op        string `json:"op" jsonschema:"assign, list, status, decline, clarify, cancel or verify with one trusted peer. Accept, claim, begin, progress, block, complete and stop require this chat's CLI."`
	TaskID    string `json:"task_id,omitempty" jsonschema:"Required except for assign and list."`
	Text      string `json:"text,omitempty" jsonschema:"Private assignment, update, reason, result or verification note shared with this peer."`
	Evidence  string `json:"evidence,omitempty" jsonschema:"Required for complete. Describe concrete verification."`
	Here      bool   `json:"here,omitempty" jsonschema:"CLI accept only. Claim the approved work in this turn."`
	RequestID string `json:"request_id,omitempty" jsonschema:"Optional 32 lowercase hex digits. Reuse only for retries of the same outgoing post to this peer."`
}

func (in PrivateTaskInput) task(peer string) (GroupTaskInput, error) {
	t := GroupTaskInput{Op: in.Op, TaskID: in.TaskID, Text: in.Text, Evidence: in.Evidence, Here: in.Here}
	if in.RequestID != "" && !validID.MatchString(in.RequestID) {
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
	if len(args) != 1 {
		return errPrivateTask
	}
	data, err := io.ReadAll(io.LimitReader(in, MaxText*6+4097))
	if err != nil || len(data) > MaxText*6+4096 || !utf8.Valid(data) {
		return errPrivateTask
	}
	var input PrivateTaskInput
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF {
		return errPrivateTask
	}
	v, err := p.privateTaskAction(ctx, args[0], input)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(v)
}

type privateTaskStatus struct {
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
		s, err := p.taskStatus(g, t.TaskID)
		if err != nil {
			return nil, err
		}
		_, allowed := p.dispatchPermission(g, s)
		return privateTaskStatus{DispatchStatus: s.DispatchStatus, Peer: peer, TaskID: t.TaskID, Leader: s.Leader,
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
		unlock, e := p.lockGroups(ctx)
		if e != nil {
			return nil, e
		}
		r, err = p.privatePost(ctx, g, t, in.RequestID)
		unlock()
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
			if err != nil || previous.InboxID != "" || !g.matchesPrivate(h) || h.Nonce != requestID ||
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
	event := groupEvent{Header: h, Author: p.self.Name, Pin: self, At: time.Now().UnixMilli()}
	delivery, err := p.queueGroup(ctx, []groupTarget{target}, h.encode(t.Text), nil)
	if err != nil {
		return result, err
	}
	if len(delivery) != 1 || delivery[0].ID == "" {
		return result, errPrivateTask
	}
	event.Deliveries = delivery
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
