package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// A known question has a stable filename. It must still be a direct,
// version-bound check for this local contact and the original role.
func (p *Profile) checkRecord(pair checkPair, folder, id string) (Entry, error) {
	e, ok := p.verifiedMail(folder, id)
	if !ok {
		if _, err := os.Lstat(p.file(folder, id)); os.IsNotExist(err) {
			return Entry{}, errCheckQuestion
		}
		return Entry{}, errCheckData
	}
	m := e.Message
	if m.Check == nil || m.ReplyTo != "" {
		return Entry{}, errCheckQuestion
	}
	original, ok := pair.original(m.Check.Pair)
	if !ok {
		return Entry{}, errCheckQuestion
	}
	if !p.directPair(e, folder, id, pair.peer, pair.pin) || (folder == "sent") != original.asking || (folder == "inbox" && e.Route != "local") {
		return Entry{}, errCheckData
	}
	return e, nil
}

// Build the list only from this profile's own saved messages. An offer
// awaiting approval on the other side can never become a result here.
func (p *Profile) readChecks(ctx context.Context, pair checkPair, op, target string) ([]Entry, map[string]Entry, error) {
	if ctx.Err() != nil {
		return nil, nil, errWriteCanceled
	}
	var questions []Entry
	answers := map[string]Entry{}
	folders := []string{"sent", "inbox"}
	switch op {
	case "status":
	case "ask":
		folders = []string{"sent"}
	case "match", "result", "reply":
		question, replies := "inbox", "sent"
		if op == "result" {
			question, replies = "sent", "inbox"
		}
		q, err := p.checkRecord(pair, question, target)
		if err != nil {
			return nil, nil, err
		}
		questions = append(questions, q)
		if op == "match" {
			return questions, answers, nil
		}
		folders = []string{replies}
	default:
		return nil, nil, errCheckInput
	}
	var buf mailBuffer
	for _, folder := range folders {
		files, err := os.ReadDir(filepath.Join(p.path, folder))
		if err != nil {
			return nil, nil, errCheckData
		}
		for _, file := range files {
			if ctx.Err() != nil {
				return nil, nil, errWriteCanceled
			}
			id, ok := strings.CutSuffix(file.Name(), ".json")
			if !ok || !validID.MatchString(id) {
				continue
			}
			if !file.Type().IsRegular() {
				return nil, nil, errCheckData
			}
			header, hasFiles, ok := buf.summary(p, folder, id)
			if !ok {
				return nil, nil, errCheckData
			}
			m := header.Message
			if m.Check == nil {
				// A missing marker cannot silently turn a saved check into
				// a fresh send. Checks never have attachments.
				if !hasFiles && p.directPair(header, folder, id, pair.peer, pair.pin) {
					data, err := json.Marshal(m)
					if err != nil || hash(data) != header.Digest {
						return nil, nil, errCheckData
					}
				}
				continue
			}
			// A check fits in the ordinary text record and cannot have a
			// projected attachment. Verify the full message before using a
			// pair tag, question ID or reply ID to exclude a possible retry.
			data, err := json.Marshal(m)
			if hasFiles || err != nil || hash(data) != header.Digest || validate(m) != nil {
				return nil, nil, errCheckData
			}
			original, ok := pair.original(m.Check.Pair)
			if !ok {
				continue
			}
			if !p.directPair(header, folder, id, pair.peer, pair.pin) || (folder == "sent") != (original.asking == (m.ReplyTo == "")) || (folder == "inbox" && header.Route != "local") {
				return nil, nil, errCheckData
			}
			if target != "" && m.ReplyTo != target || op == "ask" && m.ReplyTo != "" {
				continue
			}
			if m.ReplyTo == "" {
				questions = append(questions, header)
				continue
			}
			if _, exists := answers[m.ReplyTo]; exists {
				return nil, nil, errCheckData
			}
			answers[m.ReplyTo] = header
		}
	}
	seen := map[string]bool{}
	linked := 0
	for _, q := range questions {
		if seen[q.Message.ID] {
			return nil, nil, errCheckData
		}
		seen[q.Message.ID] = true
		if r, ok := answers[q.Message.ID]; ok {
			if r.Message.Check.Pair != q.Message.Check.Pair || (r.Message.Check.Verdict != "unverified" && r.Message.Check.Version != q.Message.Check.Version) {
				return nil, nil, errCheckData
			}
			linked++
		}
	}
	if linked != len(answers) {
		return nil, nil, errCheckData
	}
	return questions, answers, nil
}

// Prioritize unanswered questions, but keep their positions stable if
// someone replies between pages. Freeze only the order, never the result.
// Both timestamps come from this device (the local send or local receipt).
// If a time tie or a clock change puts a new reply inside the previous
// boundary, request a refresh instead of silently skipping work.
func checkOrder(questions []Entry, answers map[string]Entry, before string) ([]Entry, string, error) {
	var last string
	var cutoff int64
	count := len(answers)
	if before == "" {
		for _, r := range answers {
			cutoff = max(cutoff, r.mailRow("").when)
		}
	} else {
		var suffix string
		last, suffix, _ = strings.Cut(before, ".")
		rawTime, rawCount, _ := strings.Cut(suffix, ".")
		var err error
		cutoff, err = strconv.ParseInt(rawTime, 10, 64)
		if err != nil || cutoff < 0 || !validID.MatchString(last) {
			return nil, "", errCheckCursor
		}
		count, err = strconv.Atoi(rawCount)
		seen := 0
		for _, r := range answers {
			if r.mailRow("").when <= cutoff {
				seen++
			}
		}
		if err != nil || count != seen {
			return nil, "", errCheckCursor
		}
	}
	done := func(id string) bool {
		reply, ok := answers[id]
		return ok && reply.mailRow("").when <= cutoff
	}
	slices.SortFunc(questions, func(a, b Entry) int {
		aDone, bDone := done(a.Message.ID), done(b.Message.ID)
		if aDone != bDone {
			if aDone {
				return 1
			}
			return -1
		}
		return b.mailRow("").compare(a.mailRow(""))
	})
	if last != "" {
		i := slices.IndexFunc(questions, func(q Entry) bool { return q.Message.ID == last })
		if i < 0 {
			return nil, "", errCheckCursor
		}
		questions = questions[i+1:]
	}
	if len(questions) <= 20 {
		return questions, "", nil
	}
	cursor := questions[19].Message.ID + "." + strconv.FormatInt(cutoff, 10) + "." + strconv.Itoa(count)
	return questions[:20], cursor, nil
}

func (p *Profile) checkPage(ctx context.Context, pair checkPair, before string) (checkList, bool, error) {
	questions, answers, err := p.readChecks(ctx, pair, "status", "")
	if err != nil {
		return checkList{}, false, err
	}
	// A contact page can contain questions in both directions. Wait for
	// incoming work across all pages, even if our own questions fill page one.
	pending := slices.ContainsFunc(questions, func(q Entry) bool {
		_, answered := answers[q.Message.ID]
		return q.Message.To == p.self.Name && !answered
	})
	questions, next, err := checkOrder(questions, answers, before)
	if err != nil {
		return checkList{}, false, err
	}
	view := checkList{Source: Notice, Checks: []checkItem{}, NextBefore: next}
	for _, q := range questions {
		item := checkItem{ID: q.Message.ID, Created: q.Message.Created, Role: "reviewer", Text: q.Message.Text, State: "pending", Previous: q.Message.Check.Previous}
		if q.Route == "" || q.Route == "local" {
			item.Staged = p.isStagedQuestion(q.Message, pair.pin)
		}
		asking := q.Message.From == p.self.Name
		if asking {
			item.Role = "asker"
			item.Delivery = p.deliveryState(q)
			if item.Delivery != "delivered" {
				item.State = item.Delivery
			}
		}
		if r, ok := answers[q.Message.ID]; ok {
			item.Reply = r.Message.ID
			item.State = "answered"
			if !asking {
				item.Delivery = p.deliveryState(r)
				if item.Delivery != "delivered" {
					item.State = item.Delivery
				}
			}
		}
		view.Checks = append(view.Checks, item)
	}
	return view, pending, nil
}

// If the writer was killed between saving a check and publishing its
// outbox entry there is no automatic retry. Do not invent queue entries or
// recreate an approval. A concurrently collected receipt wins the race.
func (p *Profile) checkQueueState(e Entry) string {
	if e.Handoff != nil {
		if state := p.laterState(e); state != "awaiting_receipt" {
			return state
		}
		return ""
	}
	id := e.Message.ID
	var q Pending
	if p.regularMessage("outbox", id) && readJSON(p.file("outbox", id), &q) == nil && q.ID == id && q.Direction == e.outboxDirection() && q.Peer == e.Message.To && q.Digest == e.Digest {
		return ""
	}
	if fresh, ok := p.directRecord("sent", id, e.Message.To, e.PeerFingerprint); ok && fresh.Digest == e.Digest && (fresh.State == "delivered" || fresh.State == "refused") {
		return fresh.State
	}
	if p.isCancelled(id) {
		return "cancelled"
	}
	return "interrupted"
}

func (p *Profile) reuseCheck(e Entry) (checkWrite, error) {
	if p.deliveryState(e) == "interrupted" {
		return checkWrite{}, errCheckStopped
	}
	return checkWrite{Entry: e, reused: true}, nil
}
