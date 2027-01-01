package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const reviewRecentLimit = 12

var errReviewRecentCursor = errors.New("use next_before from this agent's recent reviews or restart without before")

type reviewRecentItem struct {
	Previous       string `json:"previous_question_id,omitempty"`
	PreviousAnswer string `json:"previous_answer_id,omitempty"`
	LocalHandoff   bool   `json:"local_handoff,omitempty"`
	QuestionID     string `json:"question_id"`
	Peer           string `json:"peer"`
	DisplayName    string `json:"display_name,omitempty"`
	SharedAlias    string `json:"shared_alias,omitempty"`
	Created        int64  `json:"created"`
	State          string `json:"state"`
	ReviewAnswerID string `json:"review_answer_id,omitempty"`
	OnDevice       bool   `json:"on_device"`
	PeerRunning    *bool  `json:"peer_running,omitempty"`
}

type reviewRecentPage struct {
	answer       *reviewMail        // Populated only for a unique recall, never in recent history.
	Running      *bool              `json:"endpoint_running,omitempty"`
	Reviews      []reviewRecentItem `json:"reviews"`
	NextBefore   string             `json:"next_before,omitempty"`
	SourceNotice string             `json:"source_notice"`
}

const reviewRecentNotice = "This agent's saved formal questions, newest first. Missing, unverifiable or unavailable records are omitted. " +
	"Names are current labels. Keep personal notes in this chat. Match by peer, never by label. Delivery confirms storage only. Only review_answer_id identifies a saved formal answer. " +
	"History does not reopen a review or grant permission. Confirm the original local peer and exact new question before requesting another review."

// The owner registry distinguishes a local sibling from a linked device.
// Recheck the same identity and policies after reading both folders.
type recentReviewPeer struct {
	pin      string
	onDevice bool
	policies [2]string
}

func (p *Profile) recentReviewPeer(a ownerAccount, name string) recentReviewPeer {
	card, local := a.find(name)
	if card.Name == "" || name == p.self.Name {
		return recentReviewPeer{}
	}
	if member, _ := a.directory.card(card); member.Name != "" && (!member.Enabled || local != (member.Device == a.directory.Device)) {
		return recentReviewPeer{}
	}
	peer := recentReviewPeer{pin: hash(card.Key), onDevice: local}
	if local {
		peer.policies = p.followReviewPolicies(a, chatOwner{name, peer.pin})
		if peer.policies[0] == "" {
			return recentReviewPeer{}
		}
	} else {
		c, err := p.getFor(a, name)
		if err != nil || c.Policy == Blocked || !card.Key.Equal(c.Key) {
			return recentReviewPeer{}
		}
		peer.policies[0] = c.Policy
	}
	return peer
}

// Look up only IDs present in this profile. The shared marker directory also
// contains other chats' IDs. Do not enumerate it or inspect their mail.
func (p *Profile) recentReviewMail(reader *verifiedMailReader, folder, id string) (Entry, string) {
	stamp := p.savedReviewStamp(id)
	if stamp == "" {
		return Entry{}, ""
	}
	marker, err := os.Lstat(filepath.Join(p.owner, reviewMailDir, id))
	if err != nil || !marker.Mode().IsRegular() || !privateAccountDir(marker) {
		return Entry{}, ""
	}
	// Even a stale marker on a file transfer must not load a large attachment.
	info, err := os.Lstat(p.file(folder, id))
	if err != nil || !info.Mode().IsRegular() || info.Size() > 6*MaxText+8192 {
		return Entry{}, ""
	}
	e, ok := reader.read(p, folder, id)
	m := e.Message
	if !ok || m.Check != nil || len(m.Files) != 0 || m.Created <= 0 || e.PackID != "" || e.RelayReceipt {
		return Entry{}, ""
	}
	if folder == "sent" {
		// For an invitation the private stamp outlives the original code.
		// A named question also has a deterministic binding to this exact ID.
		// An outgoing answer has its own stamp. Keep it distinguishable
		// from corrupt mail so the question filter can skip it.
		if m.ReplyTo == "" && m.NamedReview != (stamp == reviewStamp(id, namedReviewKey(id))) ||
			!p.directPair(e, folder, id, m.To, e.PeerFingerprint) || e.Route != "" && e.Route != "local" ||
			(e.State == "delivered" || e.State == "awaiting_receipt") && (e.Route != "local" || !e.Replies) {
			return Entry{}, ""
		}
	} else if m.ReplyTo == "" || e.Route != "local" || !e.Replies || !p.directPair(e, folder, id, m.From, e.PeerFingerprint) {
		return Entry{}, ""
	}
	return e, stamp
}

// Stream each local folder at most once per page, without sorting all mail
// IDs or reading ordinary messages. Only a page of question metadata survives.
func (p *Profile) walkReviewMail(ctx context.Context, folder string, strict bool, visit func(Entry, string) error) error {
	dir, err := os.Open(filepath.Join(p.path, folder))
	if err != nil {
		return errSentFolder
	}
	defer dir.Close()
	var reader verifiedMailReader
	for {
		entries, err := dir.ReadDir(128)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errSentFolder
		}
		for _, file := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			id, ok := strings.CutSuffix(file.Name(), ".json")
			if !ok || !validID.MatchString(id) {
				continue
			}
			if strict {
				// A damaged stamped question could hide a second topic match.
				// Without a marker treat it as ordinary mail and skip its body.
				if _, err := os.Lstat(filepath.Join(p.owner, reviewMailDir, id)); os.IsNotExist(err) {
					continue
				}
			} else if !file.Type().IsRegular() {
				continue
			}
			e, stamp := p.recentReviewMail(&reader, folder, id)
			if strict && stamp == "" {
				return errFollowData
			}
			if stamp != "" {
				if err := visit(e, stamp); err != nil {
					return err
				}
			}
		}
	}
}

type recentReviewQuestion struct {
	reviewRecentItem
	stamp, digest, answerDigest string
	named                       bool
}

func (q recentReviewQuestion) order() mailRow {
	return mailRow{"sent", q.QuestionID, q.Created}
}

// Keep one extra question to decide whether there is a next page. A cursor
// is only valid while its own record and the original contact still verify.
func (p *Profile) recentReviewQuestions(ctx context.Context, a ownerAccount, in reviewReadInput, peers map[string]recentReviewPeer) ([]recentReviewQuestion, error) {
	before := in.Before
	var cursor mailRow
	var reader verifiedMailReader
	if before != "" {
		e, stamp := p.recentReviewMail(&reader, "sent", before)
		if stamp == "" || e.Message.ReplyTo != "" {
			return nil, errReviewRecentCursor
		}
		cursor = e.mailRow("sent")
	}
	var filter findInput
	if in.Topic != "" {
		filter.Terms = []string{in.Topic}
	}
	anchored := before == ""
	rows := make([]recentReviewQuestion, 0, reviewRecentLimit+2)
	visit := func(e Entry, stamp string) error {
		m := e.Message
		if m.ReplyTo != "" || !filter.matches(m.Text) {
			return nil
		}
		peer, ok := peers[m.To]
		if !ok {
			peer = p.recentReviewPeer(a, m.To)
			peers[m.To] = peer
		}
		if peer.pin != e.PeerFingerprint {
			if in.Op == "recall" {
				return errFollowData
			}
			return nil
		}
		row := e.mailRow("sent")
		if before != "" && row.compare(cursor) >= 0 {
			if row == cursor {
				_, err := p.followState(e)
				anchored = err == nil
			}
			return nil
		}
		i, _ := slices.BinarySearchFunc(rows, row, func(q recentReviewQuestion, r mailRow) int {
			return r.compare(q.order())
		})
		if i > reviewRecentLimit {
			return nil
		}
		item := reviewRecentItem{LocalHandoff: e.Handoff != nil, QuestionID: m.ID, Peer: m.To, Created: m.Created, State: e.State, OnDevice: peer.onDevice}
		if in.Previous != "" {
			if e.Handoff == nil || e.Handoff.Previous != in.Previous {
				return errFollowData
			}
			item.Previous, item.PreviousAnswer = e.Handoff.Previous, e.Handoff.PreviousAnswer
		}
		q := recentReviewQuestion{reviewRecentItem: item, stamp: stamp, digest: e.Digest, named: m.NamedReview}
		rows = slices.Insert(rows, i, q)
		rows = rows[:min(len(rows), reviewRecentLimit+1)]
		return nil
	}
	if in.QuestionID != "" {
		e, stamp := p.recentReviewMail(&reader, "sent", in.QuestionID)
		if stamp != "" {
			if err := visit(e, stamp); err != nil {
				return nil, err
			}
		}
	} else if in.Previous != "" {
		if err := p.walkReviewFollowUps(ctx, a, in.Previous, visit); err != nil {
			return nil, err
		}
	} else if err := p.walkReviewMail(ctx, "sent", in.Topic != "", visit); err != nil {
		return nil, err
	}
	if !anchored {
		return nil, errReviewRecentCursor
	}
	return rows, nil
}

// An ordinary linked comment can arrive later than the formal answer.
// Require the original answer stamp, direction, delivery path and parent.
func (q recentReviewQuestion) matchesAnswer(e Entry, stamp, pin string) bool {
	m := e.Message
	return m.ReplyTo == q.QuestionID && m.From == q.Peer && e.PeerFingerprint == pin &&
		(e.Handoff != nil) == q.LocalHandoff && m.NamedReview == q.named && m.Created >= q.Created && m.Created-q.Created < reviewRetention &&
		stamp == reviewStamp(m.ID, q.stamp)
}

func (p *Profile) recentReviewAnswers(ctx context.Context, rows []recentReviewQuestion, peers map[string]recentReviewPeer) error {
	questions := map[string]*recentReviewQuestion{}
	for i := range rows {
		q := &rows[i]
		if q.State == "delivered" || q.State == "awaiting_receipt" {
			questions[q.QuestionID] = q
		}
	}
	if len(questions) == 0 {
		return nil
	}
	return p.walkReviewMail(ctx, "inbox", false, func(e Entry, stamp string) error {
		q := questions[e.Message.ReplyTo]
		if q == nil || !q.matchesAnswer(e, stamp, peers[q.Peer].pin) {
			return nil
		}
		if q.ReviewAnswerID != "" {
			return errFollowData
		}
		q.ReviewAnswerID, q.answerDigest = e.Message.ID, e.Digest
		return nil
	})
}

func (p *Profile) recentReviews(ctx context.Context, before string) (reviewRecentPage, error) {
	return p.savedReviewPage(ctx, reviewReadInput{Op: "recent", Before: before})
}

func (p *Profile) savedReviewPage(ctx context.Context, in reviewReadInput) (reviewRecentPage, error) {
	before := in.Before
	var empty reviewRecentPage
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if before != "" && !validID.MatchString(before) {
		return empty, errReviewRecentCursor
	}
	a, _, _, err := p.activityScope("")
	if err != nil {
		return empty, err
	}
	markers, err := followDirExists(filepath.Join(p.owner, reviewMailDir))
	if err != nil {
		return empty, errFollowData
	}
	if !markers {
		if before != "" {
			return empty, errReviewRecentCursor
		}
		page := reviewRecentPage{Reviews: []reviewRecentItem{}, SourceNotice: reviewRecentNotice}
		if in.Op != "recall" {
			page.Running = p.localReadStatus(&page.SourceNotice)
		}
		return page, nil
	}
	peers := map[string]recentReviewPeer{}
	rows, err := p.recentReviewQuestions(ctx, a, in, peers)
	if err != nil {
		return empty, err
	}
	if err := p.recentReviewAnswers(ctx, rows[:min(len(rows), reviewRecentLimit)], peers); err != nil {
		return empty, err
	}
	return p.verifiedRecentReviews(ctx, a.ID, peers, rows, in)
}

// Reverify the bounded result before exposing any IDs. A change of contact
// or a lost answer during the scan invalidates the entire page.
func (p *Profile) verifiedRecentReviews(ctx context.Context, owner string, peers map[string]recentReviewPeer, rows []recentReviewQuestion, in reviewReadInput) (reviewRecentPage, error) {
	var empty reviewRecentPage
	page := reviewRecentPage{Reviews: []reviewRecentItem{}, SourceNotice: reviewRecentNotice}
	var reader verifiedMailReader
	for i, q := range rows {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		e, stamp := p.recentReviewMail(&reader, "sent", q.QuestionID)
		pin := peers[q.Peer].pin
		if (e.Handoff != nil) != q.LocalHandoff || e.Message.ReplyTo != "" || stamp != q.stamp || e.Digest != q.digest || e.PeerFingerprint != pin {
			return empty, errFollowData
		}
		state, err := p.followState(e)
		if err != nil {
			return empty, err
		}
		if i == reviewRecentLimit {
			page.NextBefore = rows[i-1].QuestionID
			break
		}
		q.State = state
		if in.Previous != "" {
			h := e.Handoff
			if h == nil || !h.verified(p.card()) || !h.matches(e.Message) || h.Owner != owner ||
				h.Previous != in.Previous || h.PreviousAnswer != q.PreviousAnswer || state == "interrupted" {
				return empty, errFollowData
			}
		}
		if q.ReviewAnswerID != "" {
			reply, mark := p.recentReviewMail(&reader, "inbox", q.ReviewAnswerID)
			if !e.Replies || e.Route != "local" || reply.Digest != q.answerDigest || !q.matchesAnswer(reply, mark, pin) {
				return empty, errFollowData
			}
			// A single row on a continuation page is still ambiguous.
			if in.Op == "recall" && in.Before == "" && len(rows) == 1 {
				m := reply.Message
				page.answer = &reviewMail{ID: m.ID, Text: m.Text, Created: m.Created, State: reply.State, ReplyTo: m.ReplyTo}
			}
		}
		page.Reviews = append(page.Reviews, q.reviewRecentItem)
	}
	fresh, _, _, err := p.activityScope("")
	if err != nil {
		return empty, err
	}
	if fresh.ID != owner {
		return empty, errFollowData
	}
	if in.Previous != "" && len(page.Reviews) > 0 {
		first := page.Reviews[0]
		peer, local := fresh.find(first.Peer)
		if !local || !p.defaultPair(fresh, peer) || !p.completedPair(fresh, peer, first.Previous, first.PreviousAnswer, true) {
			return empty, errFollowData
		}
		for _, row := range page.Reviews {
			if row.ReviewAnswerID != "" && !p.completedPair(fresh, peer, row.QuestionID, row.ReviewAnswerID, true) {
				return empty, errFollowData
			}
		}
	}
	for name, old := range peers {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		if old.pin != "" && p.recentReviewPeer(fresh, name) != old {
			return empty, errBlocked
		}
	}
	if in.Op == "recall" {
		// A saved answer needs neither private address book notes nor
		// live endpoint status. Show the same local self alias the owner
		// will see in the other chat. The handle remains authoritative.
		aliases := make(map[string]string)
		for i := range page.Reviews {
			row := &page.Reviews[i]
			if _, ok := aliases[row.Peer]; !ok && row.OnDevice {
				card, local := fresh.find(row.Peer)
				peer := peers[row.Peer]
				if local && hash(card.Key) == peer.pin {
					aliases[row.Peer] = p.labelsFor(fresh, Contact{card, peer.policies[0]}, PeerNames{}).SharedAlias
				}
			}
			row.SharedAlias = aliases[row.Peer]
		}
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		return page, nil
	}
	book := p.localNames()
	names := map[string]PeerNames{}
	// A lock snapshot helps the owner choose between a temporary review
	// and ordinary mail. It cannot demonstrate reachability or permission.
	// Only inspect verified local peers on this page. Never start a
	// receiver, create a lock file or read another profile's messages.
	running := map[string]*bool{}
	for i := range page.Reviews {
		q := &page.Reviews[i]
		if _, ok := names[q.Peer]; !ok {
			peer := peers[q.Peer]
			card, local := fresh.find(q.Peer)
			if local && q.OnDevice && hash(card.Key) == peer.pin {
				path := memberPath(p.owner, q.Peer)
				if checkMemberPath(path) == nil {
					running[q.Peer] = reviewRunning(&Profile{path: path})
				}
			}
			labels := PeerNames{LocalNames: book.lookup(q.Peer, peer.pin)}
			names[q.Peer] = p.labelsFor(fresh, Contact{card, peer.policies[0]}, labels)
		}
		// The asker can recognize a locally nicknamed reviewer in the other
		// chat's identity picker, which only shows handles and self aliases.
		// Keep both labels out of the invitation and the identity check.
		labels := names[q.Peer]
		q.DisplayName = labels.DisplayName
		if q.OnDevice && labels.SharedAlias != labels.DisplayName {
			q.SharedAlias = labels.SharedAlias
		}
		q.PeerRunning = running[q.Peer]
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	page.Running = p.localReadStatus(&page.SourceNotice)
	return page, nil
}
