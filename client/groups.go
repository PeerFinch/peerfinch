package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type groupBody struct {
	Text       string     `json:"text,omitempty"`
	Mentions   []string   `json:"mentions,omitempty"`
	Files      []string   `json:"files,omitempty"`
	ReplyTo    messageRef `json:"reply_to,omitempty"`
	Title      string     `json:"title,omitempty"`
	Parents    []string   `json:"parents,omitempty"`
	MergeGuard messageRef `json:"merge_guard,omitempty"`
}
type GroupInput struct {
	PublishGuard messageRef       `json:"publish_guard,omitempty" jsonschema:"Publish only. Prepare the final text first. Use its exact publish_guard after the owner approves the group, recipients, versions and full text. Never retry with send."`
	VisibleOnly  bool             `json:"visible_only,omitempty" jsonschema:"Prepare or publish only. Set true only for a requested revision of the sole current version with missing or unpublished ancestors. Show all history_gaps to the owner before approval. Otherwise omit."`
	Branch       bool             `json:"branch,omitempty" jsonschema:"Prepare or publish only. Set true only for an explicitly requested branch from an older draft or one of several versions. Otherwise omit."`
	Task         *GroupTaskInput  `json:"task,omitempty" jsonschema:"For action task only. Assign a job, track it, or collaborate on writing in a verified group."`
	Action       string           `json:"action" jsonschema:"create, list, show, add, remove, rename, sync, leave, close, history, find, draft, outgoing, resume, comments, discussion, prepare, publish, send or task."`
	Group        string           `json:"group,omitempty" jsonschema:"Group ID or unique name. Check the roster before sending."`
	Draft        *GroupDraftQuery `json:"draft,omitempty" jsonschema:"For draft, supply the exact title to read current versions or add post_id for one version. For outgoing or resume, pass only title and optional before for this agent's draft receipts or a local progress summary respectively. For comments and discussion, pass title, post_id and optional before. Only discussion accepts include_file_replies. Use the exact group ID."`
	Query        *GroupFindQuery  `json:"query,omitempty" jsonschema:"For find only. Search this group's saved posts. Use a matching post_id as thread on history to see the conversation."`
	Name         string           `json:"name,omitempty" jsonschema:"For create and rename."`
	Members      []string         `json:"members,omitempty" jsonschema:"Verified peers for create, add or remove, excluding yourself."`
	Before       string           `json:"before,omitempty" jsonschema:"History only. Copy next_before for older posts with the same group and filters."`
	PostID       string           `json:"post_id,omitempty" jsonschema:"Optional single version or post for history."`
	Thread       messageRef       `json:"thread,omitempty" jsonschema:"History only. Use any post_id in this group to read the original and all replies linked by reply_to. Up to 20 posts per page. Omit post_id. Use action draft for the current versions of one title."`
	Text         string           `json:"text,omitempty" jsonschema:"Text for the whole group. Use a complete draft for a version."`
	Mentions     []string         `json:"mentions,omitempty" jsonschema:"For send only. Label who you are addressing by group member handle, @handle or verified local alias. Everyone still receives the post. Keep private aliases out of the message text."`
	Files        []string         `json:"files,omitempty" jsonschema:"Up to four files from share/, at most 8 MiB total. For a new version use sha256:HEX:NAME for share/pf-HEX-NAME with its actual lowercase SHA-256."`
	ReplyTo      string           `json:"reply_to,omitempty" jsonschema:"Optional group post ID to reply to."`
	Title        string           `json:"title,omitempty" jsonschema:"Set to publish a version of a named document."`
	Parents      []string         `json:"parents,omitempty" jsonschema:"For prepare and publish use the shared post_id of the chosen version or all current post IDs for a merge. Keep the title and complete text. Never use a copy id."`
	MergeGuard   messageRef       `json:"merge_guard,omitempty" jsonschema:"Send only. Copy the exact guard from draft with for_merge=true after the owner approves the group ID, recipients, all current parents and full merged text. If missing or stale, stop and review again. Never retry unguarded."`
}

// An explicitly cleared target must never turn a reply into a standalone
// post or expand a targeted lookup to the whole group. Check the original
// MCP arguments so an omitted reference stays distinct from null or "".
func checkGroupReferences(raw []byte) error {
	var refs struct {
		Task *struct {
			After messageRef `json:"after"`
		} `json:"task"`
		Before     messageRef `json:"before"`
		PostID     messageRef `json:"post_id"`
		ReplyTo    messageRef `json:"reply_to"`
		MergeGuard messageRef `json:"merge_guard"`
	}
	if err := json.Unmarshal(raw, &refs); err != nil {
		return err
	}
	if refs.MergeGuard != "" {
		return checkMergeFields(raw, true)
	}
	return nil
}

type GroupMemberView struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Self        bool   `json:"self,omitempty"`
	CanMessage  bool   `json:"can_message"`
	RosterState string `json:"roster_state,omitempty"`
	Policy      string `json:"policy,omitempty"`
}
type GroupInfo struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Status   string            `json:"status"`
	Owner    string            `json:"owner"`
	Revision int               `json:"revision"`
	Members  []GroupMemberView `json:"members"`
}
type GroupList struct {
	Groups []GroupInfo `json:"groups"`
}
type GroupChange struct {
	GroupInfo
	PostID     string          `json:"post_id,omitempty"`
	TaskID     string          `json:"task_id,omitempty"`
	Assignment *taskListing    `json:"assignment,omitempty"`
	Launch     string          `json:"launch,omitempty"`
	Executions []groupTaskStep `json:"executions,omitempty"`
	Source     string          `json:"source_notice,omitempty"`
	Reason     string          `json:"reason,omitempty"`
	Deliveries []GroupDelivery `json:"deliveries"`
}

var errGroupUsage = errors.New("use group create NAME PEER..., list, show GROUP, add|remove GROUP PEER..., rename GROUP NAME, sync|leave|close GROUP, history GROUP [POST_ID | --before POST_ID | --thread POST_ID [BEFORE]], draft GROUP, prepare GROUP, publish GROUP, find GROUP, send GROUP or task GROUP with JSON on stdin")
var errGroupName = errors.New("use a unique group name of 1–32 letters or digits with optional spaces, hyphens, underscores or middle dots")
var errGroupMember = errors.New("choose 1–15 distinct verified contacts other than yourself")
var errGroupActive = errors.New("only a current member can post or change this group")
var errGroupOwner = errors.New("only the group owner can manage the roster, rename or close this group")

func (p *Profile) groupCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errGroupUsage
	}
	cmd := GroupInput{Action: args[0]}
	if len(args) >= 2 {
		cmd.Group = args[1]
	}
	switch {
	case cmd.Action == "list" && len(args) == 1:
	case (cmd.Action == "show" || cmd.Action == "sync" || cmd.Action == "leave" || cmd.Action == "close") && len(args) == 2:
	case cmd.Action == "draft" && len(args) == 3 && (args[2] == "--outgoing" || args[2] == "--resume"):
		return p.draftMetadataCommand(ctx, cmd.Group, args[2][2:], in, out)
	case cmd.Action == "draft" && len(args) == 3 && args[2] == "--task-source":
		return p.draftTaskSourceCommand(ctx, cmd.Group, in, out)
	case cmd.Action == "draft" && len(args) == 3 && (args[2] == "--comments" || args[2] == "--discussion"):
		return p.draftCommentsCommand(ctx, cmd.Group, args[2] == "--discussion", in, out)
	case cmd.Action == "draft" && len(args) == 2:
		if in == nil {
			return errGroupDraftInput
		}
		raw, err := io.ReadAll(io.LimitReader(in, maxDraftInput+1))
		if err != nil {
			return errGroupDraftInput
		}
		cmd.Draft, err = parseGroupDraft(raw)
		if err != nil {
			return err
		}
	case cmd.Action == "find" && len(args) == 2:
		if in == nil {
			return errGroupFindInput
		}
		data, err := io.ReadAll(io.LimitReader(in, maxFindInput+1))
		if err != nil {
			return errGroupFindInput
		}
		cmd.Query, err = parseGroupFind(data)
		if err != nil {
			return err
		}
	case cmd.Action == "history" && (len(args) == 4 || len(args) == 5) && args[2] == "--thread":
		if !validID.MatchString(args[3]) || len(args) == 5 && !validID.MatchString(args[4]) {
			return errGroupUsage
		}
		cmd.Thread = messageRef(args[3])
		if len(args) == 5 {
			cmd.Before = args[4]
		}
	case cmd.Action == "history" && len(args) == 4 && args[2] == "--before":
		cmd.Before = args[3]
		if !validID.MatchString(cmd.Before) {
			return errGroupUsage
		}
	case cmd.Action == "history" && (len(args) == 2 || len(args) == 3):
		if len(args) == 3 {
			if !validID.MatchString(args[2]) {
				return errGroupUsage
			}
			cmd.PostID = args[2]
		}
	case cmd.Action == "rename" && len(args) == 3:
		cmd.Name = args[2]
	case cmd.Action == "create" && len(args) >= 3:
		cmd.Group = ""
		cmd.Name = args[1]
		cmd.Members = args[2:]
	case (cmd.Action == "add" || cmd.Action == "remove") && len(args) >= 3:
		cmd.Members = args[2:]
	case (cmd.Action == "prepare" || cmd.Action == "publish") && len(args) == 2:
		if in == nil {
			return errPublishInput
		}
		data, err := io.ReadAll(io.LimitReader(in, maxPublishInput+1))
		if err != nil || parsePublication(data, &cmd, false) != nil {
			return errPublishInput
		}
	case (cmd.Action == "send" || cmd.Action == "task") && len(args) == 2:
		data, err := io.ReadAll(io.LimitReader(in, MaxText*6+4097))
		if err != nil || len(data) > MaxText*6+4096 || !utf8.Valid(data) {
			return errGroupUsage
		}
		var body groupBody
		reader := json.NewDecoder(bytes.NewReader(data))
		reader.DisallowUnknownFields()
		var payload any = &body
		if cmd.Action == "task" {
			cmd.Task = new(GroupTaskInput)
			payload = cmd.Task
		}
		if reader.Decode(payload) != nil || reader.Decode(new(any)) != io.EOF {
			return errGroupUsage
		}
		cmd.Text, cmd.Files, cmd.ReplyTo, cmd.Title, cmd.Parents = body.Text, body.Files, string(body.ReplyTo), body.Title, body.Parents
		cmd.Mentions = body.Mentions
		if body.MergeGuard != "" {
			if err := checkMergeFields(data, false); err != nil {
				return err
			}
			cmd.MergeGuard = body.MergeGuard
		}
	default:
		return errGroupUsage
	}
	value, err := p.groupAction(ctx, cmd)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(value)
}

func (p *Profile) groupInfo(g *groupState) GroupInfo {
	h := g.latest.Header
	info := GroupInfo{ID: h.ID, Name: h.Name, Status: g.status, Owner: h.Members[0].Name, Revision: h.Revision}
	a, err := p.members()
	book := p.localNames()
	for _, m := range g.active {
		v := GroupMemberView{Name: m.Name, Fingerprint: m.Pin[:24]}
		if g.privatePeer == "" {
			v.RosterState = p.rosterState(g.latest, m.Name)
		}
		if m.Name == p.self.Name && m.Pin == hash(p.card().Key) {
			v.Self = true
			v.DisplayName = p.selfAlias()
		} else if err == nil {
			if c, e := p.getFor(a, m.Name); e == nil && hash(c.Key) == m.Pin && c.Policy != Blocked {
				v.CanMessage = g.status == "active" && !groupDeliveryFailed(v.RosterState)
				v.Policy = c.Policy
				v.DisplayName = p.labelsFor(a, c, PeerNames{LocalNames: book.lookup(m.Name, m.Pin)}).DisplayName
			}
		}
		info.Members = append(info.Members, v)
	}
	return info
}

func (p *Profile) groupStates() ([]*groupState, error) {
	dirs, err := os.ReadDir(filepath.Join(p.path, "groups"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, errGroupState
	}
	var states []*groupState
	for _, d := range dirs {
		if !d.IsDir() || !validID.MatchString(d.Name()) {
			continue
		}
		g, err := p.loadGroup(d.Name())
		if err != nil {
			return nil, err
		}
		if g != nil {
			states = append(states, g)
		}
	}
	return states, nil
}
func (p *Profile) findGroup(query string) (*groupState, error) {
	if validID.MatchString(query) {
		if g, err := p.loadGroup(query); err == nil && g != nil {
			return g, nil
		}
		return nil, errGroupState
	}
	states, err := p.groupStates()
	if err != nil {
		return nil, err
	}
	var match *groupState
	for _, g := range states {
		if strings.EqualFold(g.latest.Header.Name, query) {
			if match != nil {
				return nil, errors.New("several groups match. Check the owner and use the exact group ID")
			}
			match = g
		}
	}
	if match == nil {
		return nil, errGroupState
	}
	return match, nil
}
func (p *Profile) uniqueGroupName(name, exclude string) error {
	if !groupLabel(name) {
		return errGroupName
	}
	states, err := p.groupStates()
	if err != nil {
		return err
	}
	for _, g := range states {
		if g.latest.Header.ID != exclude && strings.EqualFold(g.latest.Header.Name, name) {
			return errGroupName
		}
	}
	return nil
}

// Group changes and task transitions take this lock before the outbox lock.
// Release both before waiting for delivery receipts.
func (p *Profile) lockGroups(ctx context.Context) (func(), error) {
	return waitWriteLock(ctx, func() (func(), error) {
		lock, err := p.profileLock(".groups.lock")
		if err != nil {
			return nil, err
		}
		return func() { lock.Close() }, nil
	})
}

func draftLookupAction(action string) bool {
	return action == "draft" || action == "outgoing" || action == "resume" || draftFeedbackAction(action)
}

func (p *Profile) groupAction(ctx context.Context, in GroupInput) (any, error) {
	if err := in.validatePublication(); err != nil {
		return nil, err
	}
	if in.Action == "prepare" {
		g, err := p.findGroup(in.Group)
		if err != nil {
			return nil, err
		}
		preview, err := p.preparePublication(ctx, g, in)
		if err != nil {
			return nil, err
		}
		return preview, nil
	}
	if err := in.validateMerge(); err != nil {
		return nil, err
	}
	feedback := draftFeedbackAction(in.Action)
	if feedback && !validID.MatchString(in.Group) {
		return nil, errDraftCommentsInput
	}
	if in.Action == "resume" && !validID.MatchString(in.Group) {
		return nil, errDraftResumeInput
	}
	if in.Action == "outgoing" && !validID.MatchString(in.Group) {
		return nil, errDraftOutgoingInput
	}
	if draftLookupAction(in.Action) != (in.Draft != nil) || (in.Action == "find") != (in.Query != nil) || (in.Action == "task") != (in.Task != nil) || (in.Action == "create" || in.Action == "list") != (in.Group == "") ||
		(in.Action == "create" || in.Action == "rename") != (in.Name != "") ||
		(in.Action == "create" || in.Action == "add" || in.Action == "remove") != (len(in.Members) > 0) ||
		in.Thread != "" && (in.Action != "history" || in.PostID != "" || !validID.MatchString(string(in.Thread))) ||
		in.Before != "" && (in.Action != "history" || in.PostID != "" || !validID.MatchString(in.Before)) || in.Action != "history" && in.PostID != "" || in.PostID != "" && !validID.MatchString(in.PostID) ||
		in.Action != "send" && in.Action != "publish" && (in.Text != "" || len(in.Mentions) > 0 || len(in.Files) > 0 || in.ReplyTo != "" || in.Title != "" || len(in.Parents) > 0) {
		return nil, errGroupUsage
	}
	if in.Action == "send" && len(in.Parents) > maxGroupMembers {
		return nil, errors.New("a revision can link at most 16 parents. Ask which versions to merge in stages and keep the others")
	}
	if in.Action == "send" && in.Title != "" && !groupLabel(in.Title) {
		return nil, errDraftTitle
	}
	if in.Action == "list" {
		groups, err := p.groupStates()
		if err != nil {
			return nil, err
		}
		out := GroupList{Groups: []GroupInfo{}}
		for _, g := range groups {
			out.Groups = append(out.Groups, p.groupInfo(g))
		}
		return out, nil
	}
	if in.Task != nil {
		if err := in.Task.validate(); err != nil {
			return nil, err
		}
		switch in.Task.Op {
		case "accept":
			r, err := p.acceptDispatch(ctx, in.Group, in.Task.TaskID, in.Task.Here, chatTarget.adapter)
			if err == nil {
				r.Deliveries = p.settleGroup(ctx, r.Deliveries)
			}
			return r, err
		case "claim":
			return p.claimDispatch(ctx, in.Group, in.Task.TaskID)
		case "overview":
			return p.groupTaskOverview(ctx, in.Group, in.Task.After)
		case "status", "list", "allow", "stop":
			return p.localTask(ctx, in.Group, *in.Task)
		}
	}
	if in.Action == "show" || in.Action == "history" || in.Action == "find" || in.Draft != nil {
		g, err := p.findGroup(in.Group)
		if err != nil {
			return nil, err
		}
		if in.Action == "show" {
			return p.groupInfo(g), nil
		}
		if feedback {
			return p.draftFeedback(ctx, g, *in.Draft, in.Action == "discussion")
		}
		if in.Action == "resume" {
			return p.draftResume(ctx, g, *in.Draft)
		}
		if in.Action == "outgoing" {
			return p.readDraftOutgoing(ctx, g, *in.Draft)
		}
		if in.Draft != nil {
			return p.groupDraft(ctx, g, *in.Draft)
		}
		if in.Query != nil {
			return p.groupFind(ctx, g, *in.Query)
		}
		if in.Thread != "" {
			return p.groupThread(ctx, g, string(in.Thread), in.Before)
		}
		return p.groupPage(g, in.PostID, in.Before)
	}
	// A v0.8 receiver treats group events as ordinary messages and cannot
	// enforce membership changes for queued posts. Never send through it.
	if p.owner != "" && p.running() && p.connectorVersion() == "" {
		return nil, errors.New("refresh this agent's existing receiver to the current version before using groups")
	}
	unlock, err := p.lockGroups(ctx)
	if err != nil {
		return nil, err
	}
	result, err := p.changeGroupLocked(ctx, in)
	unlock()
	if err != nil {
		return nil, err
	}
	if len(result.Deliveries) > 0 {
		result.Deliveries = p.awaitDeliveries(ctx, result.Deliveries)
		if in.Task != nil && in.Task.Op == "assign" {
			// Return the assignee's state alongside the receipts. Failure to
			// refresh the view cannot undo the send or justify a second one.
			if _, s, e := p.dispatchSnapshot(result.ID, result.TaskID); e == nil {
				item := s.listing()
				result.Assignment, result.Source = &item, Notice
			}
		}
		if result.PostID == "" {
			if g, e := p.loadGroup(result.ID); e == nil && g != nil {
				result.GroupInfo = p.groupInfo(g)
			}
		}
	}
	return result, nil
}

// Like direct CLI sends, a stopped receiver can use a bounded foreground
// connection for this one request without changing its running state.
func (p *Profile) awaitDeliveries(ctx context.Context, deliveries []GroupDelivery) []GroupDelivery {
	if !p.running() && slices.ContainsFunc(deliveries, func(d GroupDelivery) bool { return d.State == "queued" }) {
		if route, e := currentRoute(); e == nil {
			life, stop := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() { defer close(done); _ = p.online(life, route, false) }()
			defer func() { stop(); <-done }()
		}
	}
	return p.settleGroup(ctx, deliveries)
}

func (p *Profile) editGroupMembers(list []groupMember, in GroupInput, rev int) ([]groupMember, error) {
	if len(in.Members) > maxGroupMembers-1 {
		return nil, errGroupMember
	}
	for _, query := range in.Members {
		name, pin, err := p.resolveTarget(query)
		if err != nil || name == p.self.Name {
			return nil, errGroupMember
		}
		idx := slices.IndexFunc(list, func(m groupMember) bool { return m.Name == name })
		if in.Action == "remove" {
			if idx < 1 || pin != "" && pin != list[idx].Pin {
				return nil, errGroupMember
			}
			list = slices.Delete(list, idx, idx+1)
			continue
		}
		c, err := p.get(name)
		if err != nil || c.Policy == Blocked || idx >= 0 || len(list) >= maxGroupMembers ||
			pin != "" && hash(c.Key) != pin {
			return nil, errGroupMember
		}
		list = append(list, groupMember{name, hash(c.Key), rev})
	}
	return list, nil
}
func (p *Profile) changeGroupLocked(ctx context.Context, in GroupInput) (GroupChange, error) {
	var out GroupChange
	if in.Action == "prepare" {
		return out, errPublishInput
	}
	if err := in.validatePublication(); err != nil {
		return out, err
	}
	if err := in.validateMerge(); err != nil {
		return out, err
	}
	self := groupMember{p.self.Name, hash(p.card().Key), 1}
	var g *groupState
	var err error
	var targets []groupMember
	h := groupHeader{Kind: "roster", Name: in.Name, Nonce: randomID(), Revision: 1, Members: []groupMember{self}}
	if in.Name != "" {
		if err = p.uniqueGroupName(in.Name, in.Group); err != nil {
			return out, err
		}
	}
	if in.Action == "create" {
		h.ID = groupID(self.Pin, h.Nonce)
	} else {
		g, err = p.findGroup(in.Group)
		if err != nil {
			return out, err
		}
		if g.status != "active" {
			return out, errGroupActive
		}
		h = g.latest.Header
		h.TaskSince, h.HistorySince = 0, 0
		if in.Action == "add" || in.Action == "rename" || in.Action == "sync" {
			h.HistorySince = g.latest.Header.historyFloor()
			if in.Action == "add" {
				h.TaskSince = g.latest.Header.taskFloor()
			}
			if !slices.Equal(g.active, g.latest.Header.Members) {
				// A voluntary departure need not increment the revision.
				h.HistorySince = h.Revision
				if in.Action == "add" {
					h.TaskSince = h.Revision
				}
			}
		}
		h.Members = slices.Clone(g.active)
		targets = g.active
		if in.Action != "send" && in.Action != "publish" && in.Action != "task" && in.Action != "leave" && h.Members[0] != self {
			return out, errGroupOwner
		}
		h.Revision++
	}
	switch in.Action {
	case "add", "remove", "create":
		h.Members, err = p.editGroupMembers(h.Members, in, h.Revision)
		if err != nil {
			return out, err
		}
		if in.Action != "remove" {
			targets = h.Members
		}
	case "rename":
		h.Name = in.Name
	case "sync":
		// Reissue the current roster under a new revision. Never resend a post,
		// replay old membership or change contact approvals.
	case "leave":
		me, ok := memberAt(g.active, self.Name, self.Pin)
		if !ok || me == h.Members[0] {
			return out, errors.New("the owner must close the group instead of leaving")
		}
		h = groupHeader{ID: h.ID, Kind: "leave", Revision: h.Revision - 1, Since: me.Since, Nonce: randomID()}
	case "close":
		h.Kind = "close"
	case "task":
		h, err = p.taskPost(g, *in.Task)
		if err != nil {
			return out, err
		}
		in.Text = in.Task.Text
	case "send", "publish":
		if len(targets) < 2 {
			return out, errors.New("add another member before posting")
		}
		h = groupHeader{ID: h.ID, Kind: "post", Revision: h.Revision - 1, Nonce: randomID(), ReplyTo: in.ReplyTo, Title: in.Title, Parents: in.Parents}
		h.Mentions, err = p.resolveGroupMentions(g, in.Mentions)
		if err != nil {
			return out, err
		}
		if err = p.checkAudienceReferences(g, h, in.Action == "publish" || in.MergeGuard != ""); err != nil {
			if in.Action == "publish" {
				return out, errPublishChanged
			}
			if in.MergeGuard != "" {
				return out, errMergeChanged
			}
			return out, err
		}
	default:
		return out, errGroupUsage
	}
	if !h.valid(self.Name, self.Pin, in.Text, len(in.Files)) || len(h.encode(in.Text)) > MaxText {
		return out, errors.New("check group membership, text, title, parents and the 16 KiB encoded post limit")
	}
	var recipients []groupTarget
	for _, m := range targets {
		if m.Name != self.Name {
			pin := m.Pin
			if h.Kind == "post" && groupDeliveryFailed(p.rosterState(g.latest, m.Name)) {
				// queueGroup treats absent verified keys as unavailable.
				pin = ""
			}
			recipients = append(recipients, groupTarget{Name: m.Name, Pin: pin})
		}
	}
	event := groupEvent{Header: h, At: time.Now().UnixMilli(), Author: self.Name, Pin: self.Pin}
	if in.MergeGuard != "" || in.Action == "publish" {
		// The connector can offer copies only after indexGroup commits
		// their IDs. Keep the approved snapshot stable until then.
		unlock, lockErr := waitWriteLock(ctx, p.tryLockMergeQueue)
		if lockErr != nil {
			return out, lockErr
		}
		defer unlock()
		verify := func() error {
			if in.Action == "publish" {
				return p.verifyPublication(ctx, g, in)
			}
			return p.verifyMerge(ctx, g, in)
		}
		event.Deliveries, err = p.queueGroupLocked(ctx, recipients, h.encode(in.Text), in.Files, verify)
	} else {
		event.Deliveries, err = p.queueGroup(ctx, recipients, h.encode(in.Text), in.Files)
	}
	if err != nil {
		return out, err
	}
	if h.Kind == "post" {
		if !slices.ContainsFunc(event.Deliveries, func(d GroupDelivery) bool { return d.ID != "" }) {
			return out, errors.New("no available group recipients. Check permissions and roster_state. The owner can sync a missing roster")
		}
		out.PostID = event.postID()
		if h.Task != nil {
			out.TaskID = h.ReplyTo
			if h.Task.root() {
				out.TaskID = out.PostID
			}
		}
	}
	if err = p.indexGroup(event); err != nil {
		for _, d := range event.Deliveries {
			if d.ID != "" {
				_ = p.cancel(d.ID)
			}
		}
		return out, errors.New("could not save group event")
	}
	out.Deliveries = event.Deliveries
	if h.Task != nil && (h.Task.Op == "block" || h.Task.Op == "complete" || h.Task.Op == "decline") {
		_ = os.Remove(p.dispatchPath(h.ID, h.ReplyTo))
	}
	if h.Kind != "post" {
		g, err = p.loadGroup(h.ID)
		if err != nil || g == nil {
			return out, errGroupState
		}
	}
	out.GroupInfo = p.groupInfo(g)
	return out, nil
}
