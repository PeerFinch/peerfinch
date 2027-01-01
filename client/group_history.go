package main

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
)

// GroupRef is returned to readers, never put into the host's user-role cue.
type GroupRef struct {
	Private  bool               `json:"-"`
	Mentions []GroupMentionView `json:"mentions,omitempty"`
	Task     *GroupTaskRef      `json:"task,omitempty"`
	ID       string             `json:"id"`
	Name     string             `json:"name"`
	Kind     string             `json:"kind"`
	Revision int                `json:"revision"`
	PostID   string             `json:"post_id,omitempty"`
	ReplyTo  string             `json:"reply_to,omitempty"`
	Title    string             `json:"title,omitempty"`
	Parents  []string           `json:"parents,omitempty"`
}
type GroupMessage struct {
	Mentions    []GroupMentionView `json:"mentions,omitempty"`
	Task        *GroupTaskRef      `json:"task,omitempty"`
	ID          string             `json:"id"`
	PostID      string             `json:"post_id"`
	From        string             `json:"from"`
	DisplayName string             `json:"display_name,omitempty"`
	Created     int64              `json:"created"`
	Text        string             `json:"text"`
	Files       []FileView         `json:"files,omitempty"`
	Deliveries  []GroupDelivery    `json:"deliveries,omitempty"`
	Unpublished bool               `json:"unpublished,omitempty"`
	ReplyTo     string             `json:"reply_to,omitempty"`
	Title       string             `json:"title,omitempty"`
	Parents     []string           `json:"parents,omitempty"`
}
type GroupHistory struct {
	Source     string              `json:"source_notice"`
	Group      GroupInfo           `json:"group"`
	Messages   []GroupMessage      `json:"messages"`
	Heads      map[string][]string `json:"heads"`
	NextBefore string              `json:"next_before,omitempty"`
	Older      bool                `json:"older,omitempty"`
}

// A private named agent follows the current chat's identity before and
// after a filtered read. Standalone profiles have no named chat binding.
func (p *Profile) groupReadIdentity() error {
	if p.owner == "" {
		return nil
	}
	return p.followIdentity()
}

// Approval checks always use the local receipt time (At). Only display
// and ordering use the time of the original post during a history sync.
func (e groupEvent) postedAt() int64 {
	if e.Historical && e.OriginalAt > 0 {
		return e.OriginalAt
	}
	return e.At
}

func taskRoots(events []groupEvent) map[string]groupEvent {
	roots := make(map[string]groupEvent)
	for _, e := range events {
		if e.Header.Task.root() {
			roots[e.postID()] = e
		}
	}
	return roots
}

// A verified group member is not necessarily a participant in every task.
// Fall back to an ordinary group post when the role cannot be confirmed.
func (g *groupState) taskReplyBy(h groupHeader, author string, root groupEvent) bool {
	t := root.Header.Task
	if !t.root() || h.Task == nil || h.ReplyTo != root.postID() || !g.taskReplySpan(root.Header, h, author) {
		return false
	}
	if h.Task.Op == "assist" {
		return true
	}
	if t.Op == "assign" {
		if g.privatePeer != "" && h.Task.Op == "verify" {
			return author == root.Author
		}
		return h.Task.Op == "cancel" && author == root.Author || dispatchReply(h.Task.Op) && t.Assignments[author] != ""
	}
	switch h.Task.Op {
	case "finish", "cancel":
		return author == root.Author
	case "contribute", "review":
		return t.Assignments[author] != "" && (h.Task.Op != "review" || t.Review)
	}
	return false
}

// Ordinary history keeps the earliest visible copy of each post. A thread
// must check for ambiguous links before it can discard duplicate IDs.
func (p *Profile) groupPosts(g *groupState) ([]groupEvent, error) {
	events, err := p.visibleGroupEvents(g)
	if err != nil {
		return nil, err
	}
	return uniqueGroupPosts(events), nil
}

func uniqueGroupPosts(events []groupEvent) []groupEvent {
	posts, _ := firstGroupPosts(events)
	return posts
}

// Preserve history order, but remember repeated IDs so a filename search
// never picks an export target from competing copies of the same post.
func firstGroupPosts(events []groupEvent) ([]groupEvent, map[string]bool) {
	repeated := map[string]bool{}
	posts := events[:0]
	for _, e := range events {
		id := e.postID()
		_, seen := repeated[id]
		repeated[id] = seen
		if !seen {
			posts = append(posts, e)
		}
	}
	return posts, repeated
}

// Validate the author and viewer even if the post arrived before the roster.
func (p *Profile) visibleGroupEvents(g *groupState) ([]groupEvent, error) {
	id := g.latest.Header.ID
	dir := p.groupDir(id)
	if g.privatePeer != "" {
		dir = p.privateDir(id)
	}
	events, err := readGroupEvents(dir, id, true)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(events, func(a, b groupEvent) int {
		if d := cmp.Compare(a.postedAt(), b.postedAt()); d != 0 {
			return d
		}
		return strings.Compare(a.postID(), b.postID())
	})
	pin := hash(p.card().Key)
	posts := events[:0]
	for _, e := range events {
		if g.visible(e, p.self.Name, pin) {
			posts = append(posts, e)
		}
	}
	return posts, nil
}

func (p *Profile) checkReferences(g *groupState, h groupHeader) error {
	return p.checkAudienceReferences(g, h, false)
}

func (p *Profile) checkAudienceReferences(g *groupState, h groupHeader, guarded bool) error {
	if h.ReplyTo == "" && h.Title == "" && len(h.Parents) == 0 {
		return nil
	}
	posts, err := p.groupPosts(g)
	if err != nil {
		return err
	}
	titles := map[string]string{}
	for _, e := range posts {
		id := e.postID()
		sameTitle := h.Title != "" && h.Title == e.Header.Title
		if id != h.ReplyTo && !(sameTitle && (len(h.Parents) == 0 || slices.Contains(h.Parents, id))) {
			continue
		}
		unpublished, err := p.groupReceipts(e, nil, nil)
		if err != nil {
			return err
		}
		if unpublished {
			continue
		}
		// A legacy client may still use send for a revision. Do not
		// expand its audience beyond the selected parent's membership
		// period, including a member who left and rejoined.
		if !guarded && sameTitle && slices.Contains(h.Parents, id) && slices.ContainsFunc(g.active, func(m groupMember) bool { return m.Since > e.Header.Revision }) {
			return errPublishAudience
		}
		titles[id] = e.Header.Title
		if sameTitle && len(h.Parents) == 0 {
			return errors.New("this draft already exists. Check group draft first. For text edits use group prepare with the chosen shared post_id in parents, or all current versions for a merge. Require publish_guard and approval. A legacy merge requires merge_guard")
		}
	}
	if _, ok := titles[h.ReplyTo]; h.ReplyTo != "" && !ok {
		return errors.New("reply_to must identify a post in this group")
	}
	for _, parent := range h.Parents {
		if h.Title == "" || titles[parent] != h.Title {
			return errors.New("use shared post_id values from the same title in this group for parents. Never use a copy id")
		}
	}
	return nil
}

const groupHistoryNotice = Notice + " For group posts use messages[].from for the author and messages[].post_id for replies and draft parents. The messages[].id and deliveries[].id fields identify individual copies. Check group draft by exact title before editing."

func (p *Profile) groupHistory(g *groupState, only string) (GroupHistory, error) {
	return p.groupPage(g, only, "")
}
func (p *Profile) groupPage(g *groupState, only, before string) (GroupHistory, error) {
	result := GroupHistory{Source: groupHistoryNotice, Group: p.groupInfo(g), Messages: []GroupMessage{}, Heads: map[string][]string{}}
	events, err := p.groupPosts(g)
	if err != nil {
		return result, err
	}
	start, end := 0, len(events)
	if before != "" {
		end = slices.IndexFunc(events, func(e groupEvent) bool { return e.postID() == before })
		if end < 0 {
			return result, errors.New("unknown history cursor for this group")
		}
	}
	if only == "" && end > 50 {
		start = end - 50
		result.Older = true
		result.NextBefore = events[start].postID()
	}
	// Derive heads from the whole history. Use the same receipt snapshot
	// for both the visible rows and their place in the version graph.
	book := p.localNames()
	titles := map[string]string{}
	roots := taskRoots(events)
	for i, e := range events {
		id := e.postID()
		if i >= start && i < end && (only == "" || id == only) {
			msg, err := p.historyGroupMessage(e, g, book, roots, nil)
			if err != nil {
				return result, err
			}
			result.Messages = append(result.Messages, msg)
			if msg.Unpublished {
				continue
			}
		} else if e.Header.Title != "" {
			unpublished, err := p.groupReceipts(e, nil, nil)
			if err != nil {
				return result, err
			}
			if unpublished {
				continue
			}
		}
		if e.Header.Title != "" {
			titles[id] = e.Header.Title
		}
	}
	if only != "" && len(result.Messages) == 0 {
		return result, errors.New("post not found in this group")
	}
	result.Heads = groupDraftHeads(events, titles)
	return result, nil
}

// History and the exact-title view agree on which branches are still current.
// Only a shared child of the same title can supersede a visible parent.
func groupDraftHeads(events []groupEvent, titles map[string]string) map[string][]string {
	heads := map[string][]string{}
	superseded := map[string]bool{}
	for _, e := range events {
		title := titles[e.postID()]
		for _, id := range e.Header.Parents {
			if title != "" && titles[id] == title {
				superseded[id] = true
			}
		}
	}
	for _, e := range events {
		id := e.postID()
		if title := titles[id]; title != "" && !superseded[id] {
			heads[title] = append(heads[title], id)
		}
	}
	return heads
}

// A revision that still needs to send its body cannot proceed after its
// own local 24-hour approval expires, even while it waits for another
// recipient's approval or for relay data. Never infer a deadline from the
// post date or hide a copy already in flight. This is a read-only check.
func (p *Profile) draftDelivery(e Entry, state string) (string, error) {
	switch state {
	case "awaiting_owner":
		return p.pendingDeliveryState(e)
	case "queued", "awaiting_peer", "awaiting_peer_upgrade", "awaiting_relay",
		"awaiting_relay_permission", "awaiting_relay_retry", "awaiting_relay_update", "awaiting_top_up":
		m := e.Message
		var d Decision
		if approvalMetadata(p.file("decisions", m.ID), &d) != nil &&
			d.ID == m.ID && d.Direction == "out" && d.Peer == m.To && d.Digest == e.Digest &&
			d.Choice == "approve" && d.FirstSeen > 0 && time.Since(time.UnixMilli(d.FirstSeen)) >= 24*time.Hour {
			return "expired", nil
		}
	}
	return state, nil
}

// Refresh a local post's receipts and report whether every copy of a
// draft failed. A queued copy can still arrive. Only the first copy of a
// displayed post needs its attachments decoded. For an off-page draft
// or a reference check, one viable recipient is enough.
func (p *Profile) groupReceipts(ev groupEvent, body *Entry, reader *verifiedMailReader) (bool, error) {
	if ev.InboxID != "" || body == nil && ev.Header.Title == "" && ev.Header.Task == nil {
		return false, nil
	}
	unpublished := ev.Header.Title != "" || ev.Header.Task != nil
	for i := range ev.Deliveries {
		d := &ev.Deliveries[i]
		if d.ID == "" {
			continue
		}
		if !validID.MatchString(d.ID) {
			return false, errGroupState
		}
		var sent Entry
		path := p.file("sent", d.ID)
		if body != nil && body.Message.ID == "" {
			if !p.readGroupEntry("sent", d.ID, &sent, reader) {
				return false, errGroupState
			}
			*body = sent
		} else {
			var receipt struct {
				State, Route, Digest string
				Message              struct{ ID, From, To string }
			}
			if readJSON(path, &receipt) != nil {
				return false, errGroupState
			}
			sent.State, sent.Route, sent.Digest = receipt.State, receipt.Route, receipt.Digest
			m := receipt.Message
			sent.Message = Message{ID: m.ID, From: m.From, To: m.To}
		}
		if sent.Message.ID != d.ID || sent.Message.To != d.To || sent.Message.From != p.self.Name {
			return false, errGroupState
		}
		d.State, d.Route = p.deliveryState(sent), sent.Route
		if ev.Header.Title != "" {
			state, err := p.draftDelivery(sent, d.State)
			if err != nil {
				return false, errGroupState
			}
			d.State = state
		}
		// Stopping retries cannot retract an in-flight copy. Keep that
		// revision visible without claiming that a recipient saved it.
		d.DeliveryUncertain = ev.Header.Title != "" && d.State == "cancelled" && sent.State == "awaiting_receipt"
		if d.DeliveryUncertain || !groupDeliveryFailed(d.State) {
			if body == nil {
				return false, nil
			}
			unpublished = false
		}
	}
	return unpublished, nil
}

func (p *Profile) groupMessage(ev groupEvent, g *groupState, book aliasBook) (GroupMessage, error) {
	return p.readGroupMessage(ev, g, book, nil)
}

func (p *Profile) historyGroupMessage(ev groupEvent, g *groupState, book aliasBook, roots map[string]groupEvent, reader *verifiedMailReader) (GroupMessage, error) {
	msg, err := p.readGroupMessage(ev, g, book, reader)
	if msg.Task != nil && !ev.Header.Task.root() && !g.taskReplyBy(ev.Header, ev.Author, roots[msg.ReplyTo]) {
		msg.Task = nil
	}
	return msg, err
}

// Thread membership and counts depend on the saved originals even for
// off-page ancestors. Verify each body with a single reusable scan buffer.
func (p *Profile) readGroupEntry(folder, id string, e *Entry, reader *verifiedMailReader) bool {
	if reader == nil {
		return readJSON(p.file(folder, id), e) == nil
	}
	var ok bool
	*e, ok = reader.read(p, folder, id)
	return ok
}

func (p *Profile) readGroupMessage(ev groupEvent, g *groupState, book aliasBook, reader *verifiedMailReader) (GroupMessage, error) {
	if g != nil && g.taskProjection != nil {
		return g.taskProjection(ev)
	}
	h := ev.Header
	row := GroupMessage{Task: h.taskRef(ev.Pin, p.self.Name), PostID: ev.postID(), From: ev.Author, Created: ev.postedAt(), Title: h.Title, Parents: h.Parents, ReplyTo: h.ReplyTo}
	var e Entry
	if ev.InboxID != "" {
		if !p.readGroupEntry("inbox", ev.InboxID, &e, reader) || e.Message.ID != ev.InboxID || e.Message.To != p.self.Name ||
			e.State != "received" || e.PeerFingerprint != ev.Pin {
			return row, errGroupState
		}
		row.DisplayName = p.peerNames(book, ev.Author, ev.Pin).DisplayName
	} else {
		if ev.Author != p.self.Name || ev.Pin != hash(p.card().Key) {
			return row, errGroupState
		}
		row.DisplayName = p.selfAlias()
		var err error
		row.Unpublished, err = p.groupReceipts(ev, &e, reader)
		if err != nil {
			return row, err
		}
		for _, d := range ev.Deliveries {
			d.DisplayName = ""
			for _, m := range g.snapshots[h.Revision].Header.Members {
				if m.Name == d.To {
					d.DisplayName = p.peerNames(book, d.To, m.Pin).DisplayName
					break
				}
			}
			row.Deliveries = append(row.Deliveries, d)
		}
	}
	if ev.Historical {
		h.Kind = "past"
	}
	_, body, ok := parseGroup(e.Message.Text)
	if !ok || e.Message.Text != h.encode(body) || e.Message.From != ev.Author ||
		reader != nil && !h.valid(ev.Author, ev.Pin, body, len(e.Message.Files)) {
		return row, errGroupState
	}
	row.ID, row.Text, row.Files = e.Message.ID, body, e.view().Files
	row.Mentions = p.groupMentionViews(h.Mentions, book)
	return row, nil
}

// A group header alone proves nothing. Withhold unverifiable mail and all
// protocol fields from host previews, including the membership fingerprints.
func (p *Profile) presentGroup(text, author, pin string, at int64, files int) (*GroupRef, string) {
	return p.presentPost(text, author, pin, at, files, author, pin)
}

func (p *Profile) presentPost(text, author, pin string, at int64, files int, peer, peerPin string) (*GroupRef, string) {
	if !strings.HasPrefix(text, groupPrefix) {
		return nil, text
	}
	h, body, ok := parseGroup(text)
	if !ok || h.Kind == "past" || !h.valid(author, pin, body, files) {
		return nil, ""
	}
	var g *groupState
	var err error
	if h.Kind == privateKind {
		g, err = p.privateEnvelope(h, peer, peerPin)
	} else {
		g, err = p.loadGroup(h.ID)
	}
	if err != nil || g == nil {
		return nil, ""
	}
	ref := &GroupRef{ID: h.ID, Name: g.latest.Header.Name, Revision: h.Revision, Kind: h.Kind}
	switch h.Kind {
	case "post", privateKind:
		ref.Private = h.Kind == privateKind
		if !g.visible(groupEvent{Header: h, Author: author, Pin: pin, At: at}, p.self.Name, hash(p.card().Key)) {
			return nil, ""
		}
		if h.Task != nil {
			if h.Task.root() {
				ref.Task = h.taskRef(pin, p.self.Name)
			} else if posts, e := p.groupPosts(g); e == nil && g.taskReplyBy(h, author, taskRoots(posts)[h.ReplyTo]) {
				ref.Task = h.taskRef(pin, p.self.Name)
			}
		}
		if len(h.Mentions) > 0 {
			ref.Mentions = p.groupMentionViews(h.Mentions, p.localNames())
		}
		ref.PostID, ref.ReplyTo, ref.Title, ref.Parents = h.postID(pin), h.ReplyTo, h.Title, h.Parents
	case "leave":
		if !slices.ContainsFunc(g.departures, func(e groupEvent) bool { return e.Author == author && e.Pin == pin && e.Header.Nonce == h.Nonce }) {
			return nil, ""
		}
		member, found := memberAt(g.snapshots[h.Revision].Header.Members, author, pin)
		if !found || member.Since != h.Since || member == g.latest.Header.Members[0] {
			return nil, ""
		}
		body = "Member left the group."
	case "close":
		body = "Group closed."
	case "roster":
		body = "Group membership or name updated."
		if h.Revision == 1 {
			body = "Group created."
		}
	}
	return ref, body
}
func (p *Profile) groupView(e Entry, v View) View {
	if !strings.HasPrefix(v.Text, groupPrefix) {
		return v
	}
	pin, peer := e.PeerFingerprint, v.From
	if v.From == p.self.Name {
		pin, peer = hash(p.card().Key), v.To
	}
	v.Group, v.Text = p.presentPost(v.Text, v.From, pin, v.Created, len(v.Files), peer, e.PeerFingerprint)
	if v.Group != nil && v.Group.Private {
		v.PrivateTask, v.Group = v.Group.Task, nil
		return v
	}
	if v.Group == nil {
		v.Text = "Group event awaiting verified membership."
		v.Files = nil
	}
	return v
}
