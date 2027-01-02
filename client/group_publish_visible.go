package main

import (
	"context"
	"encoding/json"
	"errors"
)

var errPublishVisible = errors.New("visible_only requires a single current version with missing or unpublished ancestors and confirmed delivery states. Check the history and review with the owner. Nothing queued")

const visiblePublicationNotice = "Preview only. History and discussion are incomplete. Show the owner each post_id and reason in history_gaps, the sole current parent, full proposed text, group and all recipients. Ask for explicit approval of this revision despite the gaps. Only then publish once with the same input, visible_only=true and this publish_guard. Stop on change. Never resend older versions or fall back to send."

type publicationGap struct {
	PostID string `json:"post_id"`
	Reason string `json:"reason"`
}

// Only the explicit publication path supplies this to the discussion scan.
// Normal comments, discussion and task-source lookups require every parent.
type visiblePublication struct {
	versions map[string]string
	gaps     []publicationGap
	left     map[groupMember]int64
}

func newVisiblePublication(g *groupState, versions map[string]string) *visiblePublication {
	return &visiblePublication{versions: versions, left: draftDepartureTimes(g)}
}

// The draft scan checks the primary copy. Before treating a delivery as
// final, check every original against the roster and its own receipt.
func (p *Profile) visiblePublicationProof(ctx context.Context, g *groupState, e groupEvent, m GroupMessage, v *visiblePublication, scan *draftReceiptScan) (string, error) {
	reader := &scan.reader
	if e.At <= 0 || e.Historical || e.Header.Kind != "post" || e.Header.Task != nil {
		return "", errDraftCommentsHistory
	}
	if e.InboxID != "" {
		mail, ok := reader.read(p, "inbox", e.InboxID)
		if !ok || e.Author == p.self.Name || len(e.Deliveries) != 0 || mail.State != "received" || mail.ReceivedAt != e.At ||
			!matchesGroupActivity(mail, e, e.Author, p.self.Name, e.Pin) {
			return "", errDraftCommentsHistory
		}
	} else {
		row, err := p.draftOutgoingReceipts(ctx, g, e, v.left, scan)
		if err != nil || len(row.Deliveries) != len(m.Deliveries) || row.Unpublished != m.Unpublished {
			return "", errDraftCommentsHistory
		}
		for i, d := range row.Deliveries {
			if d.State != m.Deliveries[i].State || d.DeliveryUncertain || d.State != "delivered" && !groupDeliveryFailed(d.State) {
				return "", errPublishVisible
			}
			// Ordinary replies do not set the draft-only uncertainty flag.
			if m.Title == "" && d.State == "cancelled" {
				if mail, ok := reader.read(p, "sent", d.ID); !ok || mail.State == "awaiting_receipt" {
					return "", errPublishVisible
				}
			}
		}
	}
	if m.Title != "" && !m.Unpublished && v.versions[m.PostID] != draftVersionDigest(m) {
		return "", errPublishChanged
	}
	// Bind the verified receipt set as well as the existing discussion proof.
	raw, _ := json.Marshal([]any{e.Header, m.ID, m.Unpublished, m.Deliveries})
	return hash(raw), nil
}

func (p *Profile) checkPublicationLineage(ctx context.Context, g *groupState, v *visiblePublication, lineage map[string]bool, links map[string]draftReplyLink) error {
	// A disconnected cycle can leave one apparent head. Every published
	// version of this title must be accounted for by the selected ancestry.
	for id := range v.versions {
		if !lineage[id] {
			return errDraftCommentsHistory
		}
	}
	for _, gap := range v.gaps {
		if v.versions[gap.PostID] != "" {
			return errPublishChanged
		}
	}
	// A local index hidden by membership checks is not a missing original.
	// Check only affected IDs, without opening any hidden message body.
	all, err := readGroupEvents(p.groupDir(g.latest.Header.ID), g.latest.Header.ID, true)
	if err != nil {
		return err
	}
	pin := hash(p.card().Key)
	for _, e := range all {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := e.postID()
		if (lineage[id] || links[id].depth != 0) && !g.visible(e, p.self.Name, pin) {
			return errDraftCommentsHistory
		}
	}
	return nil
}
