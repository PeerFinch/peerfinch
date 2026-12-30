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
	QuestionID     string `json:"question_id"`
	Peer           string `json:"peer"`
	DisplayName    string `json:"display_name,omitempty"`
	Created        int64  `json:"created"`
	State          string `json:"state"`
	ReviewAnswerID string `json:"review_answer_id,omitempty"`
	OnDevice       bool   `json:"on_device"`
	PeerRunning    *bool  `json:"peer_running,omitempty"`
}

type reviewRecentPage struct {
	Running      *bool              `json:"endpoint_running,omitempty"`
	Reviews      []reviewRecentItem `json:"reviews"`
	NextBefore   string             `json:"next_before,omitempty"`
	SourceNotice string             `json:"source_notice"`
}

const reviewRecentNotice = "This agent's saved formal questions, newest first. Missing, unverifiable or unavailable records are omitted. " +
	"Names are current labels. Delivery confirms storage only. Only review_answer_id identifies a saved formal answer. " +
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
		if m.ReplyTo != "" || m.NamedReview != (stamp == reviewStamp(id, namedReviewKey(id))) ||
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
func (p *Profile) walkReviewMail(ctx context.Context, folder string, visit func(Entry, string) error) error {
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
			if !ok || !file.Type().IsRegular() {
				continue
			}
			if e, stamp := p.recentReviewMail(&reader, folder, id); stamp != "" {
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
func (p *Profile) recentReviewQuestions(ctx context.Context, a ownerAccount, before string, peers map[string]recentReviewPeer) ([]recentReviewQuestion, error) {
	var cursor mailRow
	var reader verifiedMailReader
	if before != "" {
		e, stamp := p.recentReviewMail(&reader, "sent", before)
		if stamp == "" {
			return nil, errReviewRecentCursor
		}
		cursor = e.mailRow("sent")
	}
	anchored := before == ""
	rows := make([]recentReviewQuestion, 0, reviewRecentLimit+2)
	err := p.walkReviewMail(ctx, "sent", func(e Entry, stamp string) error {
		m := e.Message
		peer, ok := peers[m.To]
		if !ok {
			peer = p.recentReviewPeer(a, m.To)
			peers[m.To] = peer
		}
		if peer.pin != e.PeerFingerprint {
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
		item := reviewRecentItem{QuestionID: m.ID, Peer: m.To, Created: m.Created, State: e.State, OnDevice: peer.onDevice}
		q := recentReviewQuestion{reviewRecentItem: item, stamp: stamp, digest: e.Digest, named: m.NamedReview}
		rows = slices.Insert(rows, i, q)
		rows = rows[:min(len(rows), reviewRecentLimit+1)]
		return nil
	})
	if err != nil {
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
		m.NamedReview == q.named && m.Created >= q.Created && m.Created-q.Created < reviewRetention &&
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
	return p.walkReviewMail(ctx, "inbox", func(e Entry, stamp string) error {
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
		page.Running = p.localReadStatus(&page.SourceNotice)
		return page, nil
	}
	peers := map[string]recentReviewPeer{}
	rows, err := p.recentReviewQuestions(ctx, a, before, peers)
	if err != nil {
		return empty, err
	}
	if err := p.recentReviewAnswers(ctx, rows[:min(len(rows), reviewRecentLimit)], peers); err != nil {
		return empty, err
	}
	return p.verifiedRecentReviews(ctx, a.ID, peers, rows)
}

// Reverify the bounded result before exposing any IDs. A change of contact
// or a lost answer during the scan invalidates the entire page.
func (p *Profile) verifiedRecentReviews(ctx context.Context, owner string, peers map[string]recentReviewPeer, rows []recentReviewQuestion) (reviewRecentPage, error) {
	var empty reviewRecentPage
	page := reviewRecentPage{Reviews: []reviewRecentItem{}, SourceNotice: reviewRecentNotice}
	var reader verifiedMailReader
	for i, q := range rows {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		e, stamp := p.recentReviewMail(&reader, "sent", q.QuestionID)
		pin := peers[q.Peer].pin
		if stamp != q.stamp || e.Digest != q.digest || e.PeerFingerprint != pin {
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
		if q.ReviewAnswerID != "" {
			reply, mark := p.recentReviewMail(&reader, "inbox", q.ReviewAnswerID)
			if !e.Replies || e.Route != "local" || reply.Digest != q.answerDigest || !q.matchesAnswer(reply, mark, pin) {
				return empty, errFollowData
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
	for name, old := range peers {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		if old.pin != "" && p.recentReviewPeer(fresh, name) != old {
			return empty, errBlocked
		}
	}
	book := p.localNames()
	names := map[string]string{}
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
			names[q.Peer] = p.labelsFor(fresh, Contact{card, peer.policies[0]}, labels).DisplayName
		}
		q.DisplayName = names[q.Peer]
		q.PeerRunning = running[q.Peer]
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	page.Running = p.localReadStatus(&page.SourceNotice)
	return page, nil
}
