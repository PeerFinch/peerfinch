package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

var errWaitReceipt = errors.New("could not verify a delivered plain text question sent with wait_for_reply to this free contact. Check the original receipt. Do not resend")

// A sent ID alone is insufficient authority to open a connection. Verify the
// exact saved delivery and use the same local marker as follow-up --questions.
// The marker survives receipt updates, but never travels to the other agent.
func (p *Profile) savedWaitQuestion(ctx context.Context, peer, pin, id string) (Entry, error) {
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	if err := p.followIdentity(); err != nil {
		return Entry{}, err
	}
	if p.checkFollowFolders() != nil {
		return Entry{}, errWaitReceipt
	}
	c, err := p.get(peer)
	if err != nil || c.Policy != Free || hash(c.Key) != pin || c.Key.Equal(p.card().Key) {
		return Entry{}, errWaitReceipt
	}
	if ok, err := followDirExists(filepath.Join(p.path, questionFolder)); err != nil || !ok {
		return Entry{}, errWaitReceipt
	}
	e, ok := p.followRecord("sent", id, peer, pin)
	if !ok || e.Message.Created <= 0 || e.ReceivedAt != 0 || e.RelayReceipt || e.PackID != "" ||
		!p.outsideReviews(ctx, map[string]bool{id: true}) {
		return Entry{}, errWaitReceipt
	}
	switch e.Route {
	case "", "local", "direct", "relay": // older receipts may omit the route
	default:
		return Entry{}, errWaitReceipt
	}
	// A pending, cancelled or still queued copy makes the delivery ambiguous.
	// A previous manual approval is compatible with a completed delivery.
	for _, folder := range []string{"pending", "outbox", "cancelled"} {
		if _, err := os.Lstat(p.file(folder, id)); !os.IsNotExist(err) {
			return Entry{}, errWaitReceipt
		}
	}
	path := p.file("decisions", id)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		var d Decision
		if approvalMetadata(path, &d) == nil || d.ID != id || d.Peer != peer || d.Digest != e.Digest ||
			d.Direction != "out" || d.Choice != "approve" || d.FirstSeen <= 0 {
			return Entry{}, errWaitReceipt
		}
	}
	var v followResult
	if p.addQuestion(ctx, nil, &verifiedMailReader{}, &v, e, e.State) != nil || len(v.Questions) != 1 {
		return Entry{}, errWaitReceipt
	}
	return e, ctx.Err()
}
