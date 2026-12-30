package main

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// Keep the completion readable by older members. The optional reference
// identifies an existing group post and its ordered file list. It never
// carries the members' individual message IDs or makes another transfer.
const groupFileMarker = "\n[PeerFinch group file v1] "

var (
	errGroupFile        = errors.New("choose the assigned agent's file post_id, sent as a reply to this task in this group")
	errGroupFilePending = errors.New("check the original post's receipts. Every current member must have the same delivered files before completion")
)

type groupTaskDelivery struct {
	PostID     string          `json:"post_id"`
	State      string          `json:"state"`
	ID         string          `json:"id,omitempty"`
	Files      []FileView      `json:"files"`
	Deliveries []GroupDelivery `json:"deliveries,omitempty"`
}

func (r *groupTaskDelivery) reference() string {
	data, _ := json.Marshal(r.Files)
	return r.PostID + " " + hash(data)
}

// Only the task's completion can select a file. A name, a recent draft,
// a comment, or an ID pasted in ordinary message text cannot do so.
func (p *Profile) linkGroupFile(g *groupState, h *groupHeader, id string) error {
	result, err := p.groupFileForTask(g, *h, p.self.Name, hash(p.card().Key), id)
	if err != nil {
		return err
	}
	h.Task.Evidence += groupFileMarker + result.reference()
	if !validEvidence("complete", h.Task.Evidence) {
		return errors.New("shorten the evidence to leave room for the group file receipt")
	}
	return nil
}

// A missing original must not hide the rest of the work,
// mark an unverified attachment as delivered or cause a retry.
func (p *Profile) showGroupFile(g *groupState, s *GroupTaskStatus) error {
	if s.State != "completed" || s.Summary == nil || s.Summary.Task == nil || !s.Summary.Task.FileReferenced {
		return nil
	}
	if err := p.groupReadIdentity(); err != nil {
		return err
	}
	s.DeliveryNotice = "The completion refers to a file, but this agent could not verify its own copy. Do not guess a version or resend."
	events, err := p.visibleGroupEvents(g)
	if err != nil {
		return err
	}
	p.resolveGroupFile(g, s, events, &verifiedMailReader{})
	return p.groupReadIdentity()
}

func (p *Profile) resolveGroupFile(g *groupState, s *GroupTaskStatus, events []groupEvent, reader *verifiedMailReader) {
	completion, ok := uniqueGroupPost(events, s.Summary.PostID)
	if !ok || completion.Author != s.Assignee || completion.Header.Task == nil || completion.Header.Task.Op != "complete" || completion.Header.ReplyTo != s.TaskID {
		return
	}
	if completion.Historical {
		s.DeliveryNotice = "Only the task history was shared. Earlier group files are not included."
		return
	}
	proof, ref, ok := strings.Cut(completion.Header.Task.Evidence, groupFileMarker)
	id, _, _ := strings.Cut(ref, " ")
	if !ok || !validID.MatchString(id) || !validEvidence("complete", proof) || proof != s.Evidence {
		return
	}
	view, permitted := g.assignmentSnapshot(completion)
	if !permitted {
		return
	}
	delivery, err := p.groupFileFromPosts(view, events, completion.Header, completion.Author, completion.Pin, id, s.Summary, reader)
	if err == nil && ref == delivery.reference() {
		s.Delivery, s.DeliveryNotice = delivery, ""
	}
}

// History may collapse repeated IDs for display. File selection must reject
// competing originals before any such collapse.
func uniqueGroupPost(events []groupEvent, id string) (groupEvent, bool) {
	var found groupEvent
	have := false
	for _, ev := range events {
		if ev.postID() == id {
			if have {
				return groupEvent{}, false
			}
			found, have = ev, true
		}
	}
	return found, have
}

func (p *Profile) groupFileForTask(g *groupState, h groupHeader, author, pin, id string) (*groupTaskDelivery, error) {
	events, err := p.visibleGroupEvents(g)
	if err != nil {
		return nil, err
	}
	return p.groupFileFromPosts(g, events, h, author, pin, id, nil, &verifiedMailReader{})
}

func (p *Profile) groupFileFromPosts(g *groupState, events []groupEvent, h groupHeader, author, pin, id string, summary *GroupMessage, reader *verifiedMailReader) (*groupTaskDelivery, error) {
	root, ok := uniqueGroupPost(events, h.ReplyTo)
	if !ok || g.privatePeer != "" || h.Kind != "post" || h.Task == nil || h.Task.Op != "complete" ||
		root.Header.Task == nil || root.Header.Task.Op != "assign" || !g.taskReplyBy(h, author, root) {
		return nil, errGroupFile
	}
	ev, ok := uniqueGroupPost(events, id)
	if !ok || ev.Historical || ev.Author != author || ev.Pin != pin || ev.Header.ID != h.ID ||
		ev.Header.Kind != "post" || ev.Header.Task != nil || ev.Header.ReplyTo != h.ReplyTo || ev.Header.Revision != h.Revision {
		return nil, errGroupFile
	}
	if !p.checkedGroupWork(g, events, h.ReplyTo, summary) {
		return nil, errGroupFile
	}
	if author == p.self.Name {
		return p.sentGroupFiles(g, ev, h.Task.Roster, reader)
	}
	if ev.InboxID == "" || len(ev.Deliveries) != 0 {
		return nil, errGroupFile
	}
	row, err := p.readGroupMessage(ev, g, aliasBook{}, reader)
	if err != nil || len(row.Files) == 0 {
		return nil, errGroupFile
	}
	return &groupTaskDelivery{PostID: id, State: "received", ID: row.ID, Files: row.Files}, nil
}

// A post fans out to distinct direct messages. Reconstruct the audience
// of this completion from its original roster, even after a new member
// joins. Check every copy against the same post and attachment list.
func (p *Profile) sentGroupFiles(g *groupState, ev groupEvent, roster string, reader *verifiedMailReader) (*groupTaskDelivery, error) {
	if ev.InboxID != "" || ev.Pin != hash(p.card().Key) || len(ev.Deliveries) == 0 {
		return nil, errGroupFile
	}
	audience := g.snapshots[ev.Header.Revision].Header.Members
	var members []groupMember
	result := &groupTaskDelivery{PostID: ev.postID(), State: "delivered"}
	var text string
	for _, member := range audience {
		if member.Name == p.self.Name {
			members = append(members, member)
			continue
		}
		i := slices.IndexFunc(ev.Deliveries, func(d GroupDelivery) bool { return d.To == member.Name })
		if i < 0 {
			continue
		}
		d := ev.Deliveries[i]
		mail, ok := reader.read(p, "sent", d.ID)
		m := mail.Message
		if !ok || mail.Historical || mail.PeerFingerprint != member.Pin || m.From != ev.Author || m.To != member.Name ||
			p.deliveryState(mail) != "delivered" {
			return nil, errGroupFilePending
		}
		_, body, ok := parseGroup(m.Text)
		if !ok || m.Text != ev.Header.encode(body) || !ev.Header.valid(ev.Author, ev.Pin, body, len(m.Files)) || len(m.Files) == 0 {
			return nil, errGroupFile
		}
		files := mail.view().Files
		if text != "" && (text != m.Text || !slices.Equal(files, result.Files)) {
			return nil, errGroupFilePending
		}
		text, result.Files = m.Text, files
		members = append(members, member)
		result.Deliveries = append(result.Deliveries, GroupDelivery{To: member.Name, ID: d.ID, State: "delivered", Route: mail.Route})
	}
	if len(result.Deliveries) != len(ev.Deliveries) || taskMembersHash(members) != roster {
		return nil, errGroupFilePending
	}
	return result, nil
}

// Index selected files once for a filename search. A reference is only
// a hint. Replay all updates for that particular task, including a later
// cancellation, before returning a match. Keep duplicate posts visible to
// the verifier. Do not open other discussions or unrelated attachments.
func groupFileCandidates(events []groupEvent) map[string][]groupEvent {
	byTask := make(map[string][]groupEvent)
	selected := make(map[string]bool)
	duplicate := make(map[string]bool)
	for _, e := range events {
		id := e.postID()
		_, repeated := duplicate[id]
		duplicate[id] = repeated
		h := e.Header
		if e.Historical || h.Task == nil || h.Task.Op != "complete" {
			continue
		}
		_, ref, ok := strings.Cut(h.Task.Evidence, groupFileMarker)
		post, _, _ := strings.Cut(ref, " ")
		if ok && validID.MatchString(post) {
			byTask[h.ReplyTo] = nil
			selected[post] = true
		}
	}
	for _, e := range events {
		id := e.Header.ReplyTo
		if e.Header.Task.root() {
			id = e.postID()
		}
		// An assist is advice, never an assignment step. Match
		// checkedGroupWork even if the same advice arrived twice.
		if e.Header.Task != nil && e.Header.Task.Op == "assist" {
			continue
		}
		if _, ok := byTask[id]; ok && (e.Header.Task != nil || selected[e.postID()]) {
			byTask[id] = append(byTask[id], e)
		}
	}
	candidates := make(map[string][]groupEvent)
	for _, batch := range byTask {
		if slices.ContainsFunc(batch, func(e groupEvent) bool { return duplicate[e.postID()] }) {
			continue
		}
		for _, e := range batch {
			if e.Header.Task == nil {
				candidates[e.postID()] = batch
			}
		}
	}
	return candidates
}

func (p *Profile) selectedGroupFile(g *groupState, e groupEvent, book aliasBook, batch []groupEvent, reader *verifiedMailReader) (GroupMessage, bool) {
	var row GroupMessage
	if len(batch) == 0 || e.Header.Task != nil || e.Historical {
		return row, false
	}
	s, err := p.readTaskRecord(g, e.Header.ReplyTo, batch)
	if err != nil || s.State != "completed" || s.Summary == nil || s.Summary.Task == nil || !s.Summary.Task.FileReferenced {
		return row, false
	}
	p.resolveGroupFile(g, &s, batch, reader)
	d := s.Delivery
	if d == nil || d.PostID != e.postID() {
		return row, false
	}
	row = GroupMessage{ID: d.ID, PostID: d.PostID, From: e.Author, Created: e.postedAt(), ReplyTo: s.TaskID, Files: d.Files, Deliveries: d.Deliveries}
	if e.Author == p.self.Name {
		row.DisplayName = p.selfAlias()
	} else {
		row.DisplayName = p.peerNames(book, e.Author, e.Pin).DisplayName
	}
	return row, true
}

// A roster change stops work and revokes the live grant. It must not
// erase the result that was already on an original member's device.
// Only explicit local reads use this replay. The state transition,
// alert and permission paths always use the live group.
func (p *Profile) readTaskRecord(g *groupState, id string, events []groupEvent) (GroupTaskStatus, error) {
	live, err := p.taskStatusFromPosts(g, id, events)
	if err != nil || live.Reason != "roster_changed" || live.Assignee == "" || g.privatePeer != "" {
		return live, err
	}
	for _, ev := range events {
		h := ev.Header
		if ev.Historical || h.ReplyTo != id || h.Task == nil || h.Task.Op != "complete" {
			continue
		}
		view, ok := g.assignmentSnapshot(ev)
		if !ok || !p.checkedGroupWork(view, events, id, nil) {
			continue
		}
		saved, err := p.taskStatusFromPosts(view, id, events)
		if err == nil && saved.State == "completed" && saved.Next == "done" && saved.Summary != nil && saved.Summary.PostID == ev.postID() {
			saved.Allowed, saved.CanAssist = false, false
			saved.Actions, saved.ManualRetry = nil, ""
			return saved, nil
		}
	}
	return live, nil
}

// Reconstruct only an audience attested by the task. An original file
// cannot be handed to someone who joined later, nor can a completion
// first received after a relevant departure revive the old assignment.
func (g *groupState) assignmentSnapshot(e groupEvent) (*groupState, bool) {
	h := e.Header
	roster, ok := g.snapshots[h.Revision]
	if !ok || h.Task == nil || roster.Header.Kind != "roster" || e.At <= 0 {
		return nil, false
	}
	for rev, later := range g.snapshots {
		if rev > h.Revision && later.At < e.At && !later.Header.matchesAt(h.Revision, h.Task.Roster) {
			return nil, false
		}
	}
	view := *g
	view.latest, view.active, view.status = roster, nil, "active"
	for _, m := range roster.Header.Members {
		if !g.left(m, e.At) {
			view.active = append(view.active, m)
		}
	}
	return &view, taskRoster(&view) == h.Task.Roster
}

// The normal timeline can display partial history. Linking a file also
// requires the assignment and its work updates to have verifiable originals.
// Verify the root and selected completion in this same pass, without
// opening either of their authenticated originals a second time.
func (p *Profile) checkedGroupWork(g *groupState, events []groupEvent, id string, summary *GroupMessage) bool {
	var reader verifiedMailReader
	seen := make(map[string]bool)
	for _, e := range events {
		h := e.Header
		if h.Task == nil || h.Task.Op == "assist" || h.ReplyTo != id && e.postID() != id {
			continue
		}
		post := e.postID()
		if seen[post] {
			return false
		}
		seen[post] = true
		var msg GroupMessage
		var err error
		if e.Historical {
			msg, err = p.readGroupMessage(e, g, aliasBook{}, &reader)
		} else {
			msg, err = p.originalTaskMessage(g, e, nil)
		}
		if err != nil || post == id && msg.Unpublished {
			return false
		}
		if summary != nil && post == summary.PostID {
			// originalTaskMessage checks every sent copy. Status uses
			// the first one as its local message ID.
			_, primary := e.primaryCopy()
			if msg.Task == nil || msg.Unpublished || primary != summary.ID || msg.Text != summary.Text {
				return false
			}
		}
	}
	return seen[id] && (summary == nil || seen[summary.PostID])
}
