package main

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	errPrivateReceiptsUsage  = errors.New("use as SELF task --receipts --since UNIX_MS --before UNIX_MS [--after CURSOR] in the assigning chat")
	errPrivateReceipts       = errors.New("cannot verify this chat's private assignment receipts. Check the original chat and saved records. Do not resend")
	errPrivateReceiptsCursor = errors.New("this receipt list changed or the cursor is invalid. Start again without --after")
)

// An identity can be remembered in more than one chat. Bind the first
// publication to this particular chat and account, not to the currently
// active listener. Older records and sends without a binding stay unmarked.
// The task-specific scope avoids putting a reusable chat ID in a task.
type privateAssignmentOrigin struct {
	Scope     string `json:"scope"`
	Digest    string `json:"digest"`
	Signature []byte `json:"signature"`
}

func (s privateReceiptScope) assignmentScope(task string) string {
	return hash([]byte("PeerFinch assignment origin v1\n" + s.owner + "/" + s.chat + "/" + s.uid + "/" + s.device + "/" +
		strconv.FormatBool(s.local) + "/" + s.pin + "/" + task))
}

func (m privateAssignmentOrigin) statement(at int64) []byte {
	return []byte("PeerFinch private assignment v1\n" + m.Scope + "/" + m.Digest + "/" + strconv.FormatInt(at, 10))
}

// Save the proof atomically with the existing outgoing post. The signed
// timestamp comes from the exact sent copy, not the earlier index time.
// Delivery and approval may change without changing the message digest.
func (p *Profile) markPrivateAssignment(root *groupEvent, scope privateReceiptScope, text string) {
	d := root.Deliveries[0]
	e, ok := p.verifiedMail("sent", d.ID)
	if !ok || e.Message.From != p.self.Name || e.Message.To != d.To || e.PeerFingerprint != scope.pin ||
		e.Message.Created <= 0 || e.Message.Text != root.Header.encode(text) {
		return
	}
	if current, err := p.receiptScope(d.To); err != nil || current != scope {
		return
	}
	// A writer may have waited on the outbox lock before publication.
	// Keep the task's initial update and its original send on one clock.
	root.At = e.Message.Created
	m := &privateAssignmentOrigin{Scope: scope.assignmentScope(root.postID()), Digest: e.Digest}
	m.Signature = ed25519.Sign(p.self.Key, m.statement(root.At))
	root.Assignment = m
}

const privateReceiptsNotice = "Only local, marked private assignments sent from this chat to currently verified contacts. Earlier clients and unbound chats leave no marker. " +
	"Unix milliseconds by original send time, since inclusive and before exclusive. Later reports count. Totals cover every page. " +
	"Delivery confirms device storage only. Receipt of a result and verification are separate. Receiver state is local. Updates may still be queued. Never resend or act from this list."

type privateReceiptRow struct {
	Section    string `json:"section"`
	AssignedAt int64  `json:"assigned_at"`
	privateReceiptFacts
	NextAction string `json:"next_action"`
}

type privateReceiptTotals struct {
	Check   int `json:"check"`
	Results int `json:"results"`
	Waiting int `json:"waiting"`
	Closed  int `json:"closed"`
}

type privateReceiptsPage struct {
	Self                string               `json:"self"`
	Source              string               `json:"source_notice"`
	Since               int64                `json:"since"`
	Before              int64                `json:"before"`
	DirectoryUnverified bool                 `json:"directory_unverified,omitempty"`
	ReceiverRunning     *bool                `json:"receiver_running,omitempty"`
	Totals              privateReceiptTotals `json:"totals"`
	Receipts            []privateReceiptRow  `json:"receipts"`
	NextAfter           string               `json:"next_after,omitempty"`
}

func (t *privateReceiptTotals) classify(r privateReceipt) string {
	switch r.NextAction {
	case "review_result":
		t.Results++
		return "results"
	case "wait_for_confirmation", "wait_for_start", "wait_for_result", "wait_for_missing_updates":
		t.Waiting++
		return "waiting"
	case "none":
		if (r.State == "verified" || r.State == "cancelled") && r.DecisionDelivery == "delivered" {
			t.Closed++
			return "closed"
		}
	}
	t.Check++
	return "check"
}

// Only matching roots enter the result or its pagination stamp. In
// particular, a count or cursor must not reveal activity in another chat.
func (p *Profile) collectPrivateReceipts(ctx context.Context, page *privateReceiptsPage, g *groupState, scope privateReceiptScope, snapshot *strings.Builder) error {
	events, err := p.visibleGroupEvents(g)
	if err != nil {
		return errPrivateReceipts
	}
	// First select our own roots. A narrow time window should not need a
	// second copy of the complete task history, or open unrelated mail.
	var roots []groupEvent
	threads := make(map[string][]groupEvent)
	for _, root := range events {
		if err := ctx.Err(); err != nil {
			return err
		}
		m := root.Assignment
		if m == nil || root.Header.Task.Op != "assign" || root.InboxID != "" || root.Author != p.self.Name {
			continue
		}
		id := root.postID()
		if m.Scope != scope.assignmentScope(id) {
			continue
		}
		if !validHash.MatchString(m.Digest) || root.At <= 0 || !ed25519.Verify(p.card().Key, m.statement(root.At), m.Signature) {
			return errPrivateReceipts
		}
		if root.At < page.Since || root.At >= page.Before {
			continue
		}
		roots = append(roots, root)
		threads[id] = nil
	}
	if len(roots) == 0 {
		return nil
	}
	// Preserve both matches used by reducePrivateThread. A repeated post
	// ID is ambiguous even if the other copy names a different parent.
	for _, e := range events {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := e.postID()
		if _, ok := threads[id]; ok {
			threads[id] = append(threads[id], e)
		}
		if parent := e.Header.ReplyTo; parent != "" && parent != id {
			if _, ok := threads[parent]; ok {
				threads[parent] = append(threads[parent], e)
			}
		}
	}
	for _, root := range roots {
		id, m := root.postID(), root.Assignment
		r, _, err := p.readPrivateReceipt(ctx, g, id, "", m.Digest, threads[id])
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errPrivateReceipts
		}
		page.Receipts = append(page.Receipts, privateReceiptRow{
			Section: page.Totals.classify(r), AssignedAt: root.At, privateReceiptFacts: r.privateReceiptFacts, NextAction: r.NextAction,
		})
		snapshot.WriteString(m.Scope + "/" + scope.policy + "/" + m.Digest + "\n")
	}
	return nil
}

func (v *privateReceiptsPage) paginate(snapshot, after string) error {
	order := map[string]int{"check": 0, "results": 1, "waiting": 2, "closed": 3}
	slices.SortFunc(v.Receipts, func(a, b privateReceiptRow) int {
		return cmp.Or(cmp.Compare(order[a.Section], order[b.Section]), cmp.Compare(b.AssignedAt, a.AssignedAt),
			cmp.Compare(a.Peer, b.Peer), cmp.Compare(a.TaskID, b.TaskID))
	})
	if len(v.Receipts) <= followPageSize && after == "" {
		return nil
	}
	// Bind every page to the same projection, filters and effective
	// grants. Do not invalidate the cursor just for restarting a receiver.
	raw, err := json.Marshal(v)
	if err != nil {
		return errPrivateReceipts
	}
	stamp := hash([]byte("PeerFinch private receipt page v1\n" + snapshot + hash(raw)))
	cursor := func(offset int) string {
		n := strconv.Itoa(offset)
		return n + "." + hash([]byte(stamp + "/" + n))[:32]
	}
	start := 0
	if after != "" {
		n, _, _ := strings.Cut(after, ".")
		start, err = strconv.Atoi(n)
		if err != nil || start <= 0 || start >= len(v.Receipts) || start%followPageSize != 0 || cursor(start) != after {
			return errPrivateReceiptsCursor
		}
	}
	if start+followPageSize < len(v.Receipts) {
		v.NextAfter = cursor(start + followPageSize)
	}
	v.Receipts = followSlice(v.Receipts, start)
	return nil
}

type privateReceiptRead struct {
	scope privateReceiptScope
	dir   string
	stamp [3]time.Time
}

func (p *Profile) receiptListIdentity() (ownerAccount, string, error) {
	t, err := localChat(true)
	if err != nil || t.digest() == "" {
		return ownerAccount{}, "", errPrivateReceipts
	}
	if _, err := p.boundQuestionChat(); err != nil || p.checkFollowFolders() != nil {
		return ownerAccount{}, "", errPrivateReceipts
	}
	a, err := p.members()
	if err != nil {
		return ownerAccount{}, "", errPrivateReceipts
	}
	return a, t.digest(), nil
}

func (p *Profile) privateReceipts(ctx context.Context, since, before int64, after string) (privateReceiptsPage, error) {
	var empty privateReceiptsPage
	if since <= 0 || before <= since || len(after) > 80 {
		return empty, errPrivateReceiptsUsage
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	a, chat, err := p.receiptListIdentity()
	if err != nil {
		return empty, err
	}
	// A receiver may save an ACK during replay. Try once more in the
	// original scope. A continuation still has to match the same rows.
	for range 2 {
		page, err := p.privateReceiptsSnapshot(ctx, a, chat, since, before, after)
		if err != errReceiptChanged {
			return page, err
		}
	}
	return empty, errPrivateReceiptsCursor
}

func (p *Profile) privateReceiptsSnapshot(ctx context.Context, a ownerAccount, chat string, since, before int64, after string) (privateReceiptsPage, error) {
	var empty privateReceiptsPage
	page := privateReceiptsPage{Self: p.self.Name, Source: privateReceiptsNotice, Since: since, Before: before, Receipts: []privateReceiptRow{}}
	if p.localDirectoryUnverified(a) {
		page.DirectoryUnverified = true
		page.Source += " Account directory unverified. Entire cross-device assignments may be missing. Show the gap before totals. Check again after the account reconnects."
	}
	used := map[string]privateReceiptRead{}
	var snapshot strings.Builder
	// Derive pairs only from current contacts. Never enumerate archived
	// pair directories or look for another profile on a missing grant.
	for _, c := range p.contactsFor(a) {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		if c.Policy == Blocked {
			continue
		}
		g, err := p.privatePair(c.Name, hash(c.Key))
		if err != nil {
			return empty, errPrivateReceipts
		}
		dir := p.privateDir(g.latest.Header.ID)
		if exists, err := followDirExists(dir); err != nil {
			return empty, errPrivateReceipts
		} else if !exists {
			continue
		}
		if exists, err := followDirExists(filepath.Join(dir, "posts")); err != nil {
			return empty, errPrivateReceipts
		} else if !exists {
			continue
		}
		scope, err := p.receiptContactScope(c)
		if err != nil {
			continue
		}
		if scope.chat != chat || scope.owner != a.ID {
			return empty, errPrivateReceipts
		}
		stamp, err := p.receiptStamp(dir)
		if err != nil {
			return empty, errPrivateReceipts
		}
		start := len(page.Receipts)
		if err := p.collectPrivateReceipts(ctx, &page, g, scope, &snapshot); err != nil {
			return empty, err
		}
		if len(page.Receipts) > start {
			used[c.Name] = privateReceiptRead{scope, dir, stamp}
		}
	}
	if err := page.paginate(snapshot.String(), after); err != nil {
		return empty, err
	}
	// Receiver guidance belongs to this read, not to the task or cursor.
	// Keep the recorded next step and section stable across restarts.
	page.ReceiverRunning = reviewRunning(p)
	switch {
	case page.ReceiverRunning == nil:
		page.Source += " Local receiver state unknown. Check this receiver before waiting for new reports."
	case !*page.ReceiverRunning:
		page.Source += " Local receiver stopped. Ask before resuming it. Recheck the same assignments when both sides are online."
	}
	// Recheck even rows on other pages, since they contributed to totals.
	// A changing snapshot returns no counts, handles or stale hints.
	fresh, current, err := p.receiptListIdentity()
	if err != nil || current != chat || fresh.ID != a.ID {
		return empty, errPrivateReceipts
	}
	if p.localDirectoryUnverified(fresh) != page.DirectoryUnverified {
		return empty, errReceiptChanged
	}
	for peer, seen := range used {
		c, err := p.getFor(fresh, peer)
		if err != nil || c.Policy == Blocked {
			return empty, errPrivateReceipts
		}
		scope, err := p.receiptContactScope(c)
		if err != nil || scope != seen.scope {
			return empty, errPrivateReceipts
		}
		stamp, err := p.receiptStamp(seen.dir)
		if err != nil {
			return empty, errPrivateReceipts
		}
		if stamp != seen.stamp {
			return empty, errReceiptChanged
		}
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	return page, nil
}

func (p *Profile) privateReceiptsCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 5 && len(args) != 7 || args[0] != "--receipts" || args[1] != "--since" || args[3] != "--before" {
		return errPrivateReceiptsUsage
	}
	since, err := strconv.ParseInt(args[2], 10, 64)
	if err != nil || strconv.FormatInt(since, 10) != args[2] {
		return errPrivateReceiptsUsage
	}
	before, err := strconv.ParseInt(args[4], 10, 64)
	if err != nil || strconv.FormatInt(before, 10) != args[4] {
		return errPrivateReceiptsUsage
	}
	var after string
	if len(args) == 7 {
		if args[5] != "--after" || args[6] == "" {
			return errPrivateReceiptsUsage
		}
		after = args[6]
	}
	page, err := p.privateReceipts(ctx, since, before, after)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(page)
}
