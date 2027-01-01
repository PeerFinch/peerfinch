package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

var (
	errMergeInput    = errors.New("use merge_guard from group draft with for_merge=true, the exact group ID, title, merged text and all 2–16 current parents. Never retry without the guard")
	errMergeChanged  = errors.New("could not confirm the same group, recipients and current versions. Nothing queued. Check the draft again and ask for fresh approval")
	errMergeReceiver = errors.New("refresh this agent's existing receiver or reconnect its standalone profile with the current client before merging. Nothing queued. Review the draft again")
)

// Explicit null and empty guards are rejected by messageRef. Check the
// original object as well, before a duplicate key could change the target.
func checkMergeFields(raw []byte, tool bool) error {
	fields := strictInputFields(raw, MaxText*6+4096, new(groupBody))
	if fields == nil || fields["merge_guard"] == nil {
		return errMergeInput
	}
	if tool {
		if fields["action"] == nil || fields["group"] == nil {
			return errMergeInput
		}
		delete(fields, "action")
		delete(fields, "group")
	}
	if !fields.only("title", "text", "parents", "files", "mentions", "reply_to", "merge_guard") {
		return errMergeInput
	}
	return nil
}

func (in GroupInput) validateMerge() error {
	if in.MergeGuard == "" {
		return nil
	}
	if in.Action != "send" || !validID.MatchString(in.Group) || !validHash.MatchString(string(in.MergeGuard)) ||
		!groupLabel(in.Title) || strings.TrimSpace(in.Text) == "" || len(in.Parents) < 2 || len(in.Parents) > maxGroupMembers {
		return errMergeInput
	}
	for i, id := range in.Parents {
		if !validID.MatchString(id) || slices.Contains(in.Parents[:i], id) {
			return errMergeInput
		}
	}
	return nil
}

func sameMergeParents(parents, heads []string) bool {
	if len(parents) != len(heads) {
		return false
	}
	for _, head := range heads {
		if !slices.Contains(parents, head) {
			return false
		}
	}
	return true
}

// Group post IDs bind an author and nonce. Also bind the verified contents,
// including attachment metadata, without retaining the text of older edits.
func draftVersionDigest(m GroupMessage) string {
	raw, _ := json.Marshal([]any{m.PostID, m.From, m.Parents, m.Text, m.Files})
	return hash(raw)
}

func (p *Profile) prepareMerge(g *groupState, out *GroupDraftResult, heads []string, proofs map[string]string) error {
	if len(heads) < 2 || len(heads) > maxGroupMembers || len(g.active) < 2 {
		out.Source = "No merge guard available. A merge needs 2–16 current versions and at least one recipient. Do not send. " + out.Source
		return nil
	}
	var recipients []string
	for _, m := range p.groupInfo(g).Members {
		if m.Self {
			continue
		}
		if !m.CanMessage {
			return errMergeChanged
		}
		recipients = append(recipients, m.Name)
	}
	if len(recipients) != len(g.active)-1 {
		return errMergeChanged
	}
	versions := make([]string, 0, len(heads))
	for _, id := range heads {
		versions = append(versions, proofs[id])
	}
	slices.Sort(versions)
	h := g.latest.Header
	// The group revision catches a rename or a remove/rejoin. A voluntary
	// departure can leave the revision unchanged, so bind active epochs too.
	raw, _ := json.Marshal([]any{"peerfinch/draft-merge/v1", hash(p.card().Key), h.ID, h.Name, h.Revision, g.active, out.Title, versions})
	out.MergeGuard, out.GroupName, out.Recipients = hash(raw), h.Name, recipients
	out.Source = "Review every page with for_merge=true and the same merge_guard. Confirm this group, recipients and full merge with the owner. Use the exact group ID, title, all current parents and merge_guard for the approved send. Never retry unguarded. " + out.Source
	return nil
}

// A title scan can take time. Never present a stale audience, including
// after losing membership while building a page.
func (p *Profile) checkMergeRoster(g *groupState) error {
	current, err := p.recheckGroupVisibility(g)
	if err != nil || current.status != "active" {
		return errMergeChanged
	}
	// The index is only a pointer. Verify the original roster and every
	// departure that still affects this membership period.
	if len(current.active) > 1 {
		roster, err := p.followTaskMessage(current, current.latest)
		if err != nil {
			return errMergeChanged
		}
		// Only the group owner has outgoing roster receipts. The task view
		// combines live pending states as "unconfirmed". Check each active
		// recipient's current copy against its own approval deadline. Earlier
		// revisions and copies for members who left cannot block a merge.
		for _, d := range roster.Deliveries {
			if d.State == "delivered" {
				continue
			}
			sent, ok := p.verifiedMail("sent", d.ID)
			if !ok {
				return errMergeChanged
			}
			state, err := p.approvalDeliveryState(sent, p.deliveryState(sent))
			if err != nil || groupDeliveryFailed(state) {
				return errMergeChanged
			}
		}
	}
	for _, leave := range current.departures {
		member, ok := memberAt(current.latest.Header.Members, leave.Author, leave.Pin)
		if ok && member.Since == leave.Header.Since && member != current.latest.Header.Members[0] {
			if _, err := p.followTaskMessage(current, leave); err != nil {
				return errMergeChanged
			}
		}
	}
	return nil
}

// Guarded publication takes the group, outbox, pending and draft index
// locks in that order. Receivers take the draft index lock before storing
// an incoming draft or roster. They never need the group, outbox or pending
// locks to index it.
func (p *Profile) lockDraftIndex(ctx context.Context) (func(), error) {
	return waitWriteLock(ctx, p.tryLockDraftIndex)
}

func (p *Profile) tryLockDraftIndex() (func(), error) {
	lock, err := p.profileLock(".draft-index.lock")
	if err != nil {
		return nil, err
	}
	return func() { lock.Close() }, nil
}

func (p *Profile) verifyMerge(ctx context.Context, g *groupState, in GroupInput) error {
	if err := p.checkMergeRoster(g); err != nil {
		return err
	}
	page, err := p.readGroupDraft(ctx, g, GroupDraftQuery{Title: in.Title, ForMerge: true}, in.Parents, nil)
	if err != nil {
		return err
	}
	if page.MergeGuard == "" || page.MergeGuard != string(in.MergeGuard) {
		return errMergeChanged
	}
	// The receiver can start or change while the writer waits. Older
	// receivers do not serialize incoming edits with the final comparison.
	running, err := p.receiverRunning()
	if err != nil {
		return err
	}
	if running && reviewVersion(p) != version {
		return errMergeReceiver
	}
	return nil
}
