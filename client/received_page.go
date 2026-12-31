package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

var (
	errReceivedCursor = errors.New("use the next_before cursor from received history for this contact")
	errReceivedLookup = errors.New("could not verify received mail for this contact")
	errRepliesUse     = errors.New("use history PEER --replies-to or --reply-files followed by SENT_ID and optional BEFORE_ID. In MCP use peer, replies_to and optional received_files=true and before")
	errRepliesCursor  = errors.New("use next_before from replies to this sent message and contact")
)

// Replies stay separate from the original receipt. Do not copy the
// parent's text, files, other references or private labels into this view.
type replyParentDelivery struct {
	ID              string           `json:"id"`
	To              string           `json:"to"`
	State           string           `json:"state"`
	PendingDelivery *PendingDelivery `json:"pending_delivery,omitempty"`
}

// This read already verified the parent against the pinned pair. Apply the
// same queue and approval checks as find. Missing status must never hide an
// independently verified reply, or turn an interrupted send into a retry.
func (p *Profile) replyDelivery(parent Entry) *replyParentDelivery {
	if parent.State != "delivered" || parent.Handoff != nil {
		for _, folder := range []string{"pending", "outbox", "decisions", "cancelled"} {
			if _, err := followDirExists(filepath.Join(p.path, folder)); err != nil {
				return nil
			}
		}
	}
	state, err := p.followState(parent)
	if err != nil {
		return nil
	}
	parent.State = state
	return &replyParentDelivery{ID: parent.Message.ID, To: parent.Message.To, State: state, PendingDelivery: p.pendingDelivery(parent)}
}

// Resolve the pinned contact before reading the inbox. A blocked or replaced
// contact cannot reuse its previous handle to recover old correspondence.
func (p *Profile) receivedPin(peer string) (string, error) {
	if p.owner != "" {
		if err := p.followIdentity(); err != nil {
			return "", err
		}
	}
	c, err := p.get(peer)
	if err != nil || c.Policy == Blocked {
		return "", errReceivedLookup
	}
	if st, err := os.Lstat(filepath.Join(p.path, "inbox")); err != nil || !st.IsDir() {
		return "", errSentFolder
	}
	return hash(c.Key), nil
}

// A scan may have overlapped a change of contact or permission. Discard the
// entire result, including any cursor, if this is no longer the same pair.
func (p *Profile) confirmReceived(peer, pin string, result History) (History, error) {
	current, err := p.receivedPin(peer)
	if err != nil || current != pin {
		return History{}, errReceivedLookup
	}
	return p.savedMailStatus(result), nil
}

func (p *Profile) receivedHistory(peer, id string) (History, error) {
	pin, err := p.receivedPin(peer)
	if err != nil {
		return History{}, err
	}
	e, ok := p.directRecord("inbox", id, peer, pin)
	if !ok {
		return History{}, errReceivedLookup
	}
	return p.confirmReceived(peer, pin, History{
		Source: Notice, Messages: []View{p.localNames().view(p, e)},
	})
}

// Both questions and replies belong in the inbox. Page by local receipt
// time and ID, the same order used by inbox and wait. Only legacy records
// without a receipt time fall back to the sender's timestamp.
func (p *Profile) receivedPage(peer, before string, filesOnly bool) (History, error) {
	return p.incomingPage(context.Background(), peer, before, filesOnly, "")
}

func (p *Profile) repliesPage(ctx context.Context, peer, sentID, before string) (History, error) {
	return p.filteredRepliesPage(ctx, peer, sentID, before, false)
}

// An empty or malformed reference must never fall back to the whole inbox.
func (p *Profile) filteredRepliesPage(ctx context.Context, peer, sentID, before string, filesOnly bool) (History, error) {
	if !validID.MatchString(sentID) || before != "" && !validID.MatchString(before) {
		return History{}, errRepliesUse
	}
	return p.incomingPage(ctx, peer, before, filesOnly, sentID)
}

// Verify the body as well as the pair. A missing or damaged parent must
// not give the appearance of an unanswered question, or expose replies.
func (p *Profile) replyParent(peer, pin, id string) (Entry, error) {
	if st, err := os.Lstat(filepath.Join(p.path, "sent")); err != nil || !st.IsDir() {
		return Entry{}, errSentFolder
	}
	e, ok := p.directRecord("sent", id, peer, pin)
	if !ok || e.State == "received" || e.State == "" {
		return Entry{}, errSentLookup
	}
	return e, nil
}

func (p *Profile) incomingPage(ctx context.Context, peer, before string, filesOnly bool, sentID string) (History, error) {
	const pageSize = 20
	if err := ctx.Err(); err != nil {
		return History{}, err
	}
	pin, err := p.receivedPin(peer)
	if err != nil {
		return History{}, err
	}
	var target *replyTarget
	var digest string
	if sentID != "" {
		parent, err := p.replyParent(peer, pin, sentID)
		if err != nil {
			return History{}, err
		}
		target, digest = parent.replyTarget(), parent.Digest
	}
	// Apply the same scope to the cursor, the projected headers and the
	// verified originals. Only fully verified matches can extend a page.
	matches := func(e Entry, files bool) bool {
		if filesOnly && !files {
			return false
		}
		if target == nil {
			return true
		}
		// A plain linked comment belongs in the thread, even after a
		// local file check. Only check evidence requires a matching
		// revision, local route and pair. Never infer a verdict from text.
		return e.Message.ReplyTo == sentID && (e.Message.Check == nil || target.matchesSearch(e))
	}
	var cursor mailRow
	if before != "" {
		e, ok := p.directRecord("inbox", before, peer, pin)
		if !ok || !matches(e, len(e.Message.Files) > 0) {
			if sentID != "" {
				return History{}, errRepliesCursor
			}
			return History{}, errReceivedCursor
		}
		cursor = e.mailRow("inbox")
	}
	ids, err := p.sentMailIDs("inbox")
	if err != nil {
		return History{}, err
	}
	var rows []mailRow
	var buf mailBuffer
	var reader verifiedMailReader
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return History{}, err
		}
		if !p.regularMessage("inbox", id) {
			continue
		}
		e, files, ok := buf.summary(p, "inbox", id)
		if !ok || !matches(e, files) || !p.directPair(e, "inbox", id, peer, pin) {
			continue
		}
		r := e.mailRow("inbox")
		if before == "" || r.compare(cursor) < 0 {
			rows = append(rows, r)
		}
	}
	slices.SortFunc(rows, mailRow.compare)
	book := p.localNames()
	out := History{Source: Notice, Messages: []View{}}
	if sentID != "" && filesOnly {
		out.Source += " Only file metadata from saved replies linked to this sent message. Captions and text-only replies are omitted. Other files may have been sent separately. Match the sender, incoming id and filename before a separately approved export."
	} else if sentID != "" {
		out.Source += " Only saved replies linked to this sent message. Separate replies can exist. A later comment can also quote the question. For a short review, use review_answer_id from sent text search to identify the original answer. For a file check, ordinary comments have no verdict. Use check result to verify the current revision."
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return History{}, err
		}
		r := rows[i]
		e, ok := reader.loadRow(p, r)
		if !ok || !matches(e, len(e.Message.Files) > 0) || !p.directPair(e, "inbox", r.id, peer, pin) {
			continue
		}
		// Only a fully verified extra item establishes another page.
		if len(out.Messages) == pageSize {
			out.NextBefore = out.Messages[pageSize-1].ID
			break
		}
		v := book.view(p, e)
		if sentID != "" && v.ReplyTo != sentID {
			return History{}, errSentLookup
		}
		if filesOnly {
			v.Text = ""
		}
		out.Messages = append(out.Messages, v)
	}
	if sentID != "" {
		parent, err := p.replyParent(peer, pin, sentID)
		if err != nil || parent.Digest != digest {
			return History{}, errSentLookup
		}
		out.ParentDelivery = p.replyDelivery(parent)
		if out.ParentDelivery == nil {
			out.Source += " Could not confirm the original delivery state. Do not resend."
		} else {
			out.Source += " parent_delivery describes the original send only. A receipt confirms storage. A reply may arrive before the receipt."
		}
		if !filesOnly {
			p.attachReplyRefs(ctx, peer, pin, sentID, &out)
			if before == "" && len(out.Messages) == 0 && out.ParentDelivery != nil {
				out.Pickup = p.offerPickup(ctx, parent)
			}
		}
		if err := ctx.Err(); err != nil {
			return History{}, err
		}
	}
	slices.Reverse(out.Messages)
	return p.confirmReceived(peer, pin, out)
}
