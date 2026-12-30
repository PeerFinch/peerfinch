package main

import (
	"context"
	"path/filepath"
	"time"
)

// Older clients interpret a pair in the invitation book as acceptance.
// Keep requests separate so an offline reviewer returning on an older
// client cannot see a phantom invitation before the question arrives.
const reviewRequestFile = ".review-requests.json"

// The lookup key depends on the reserved ID, never on the approved words.
func namedReviewKey(question string) string {
	return hash([]byte("PeerFinch named summary review\n" + question))
}

func (r reviewInvitation) named() bool {
	return r.B != nil && r.Accepted == 0
}

func (r reviewInvitation) started() int64 {
	return max(r.Created, r.Accepted)
}

// Merge only for read-only progress and preview. Mutations always hold
// the owner lock and write just the selected, bounded book.
func (p *Profile) activeReviews(owner string, now int64) (reviewBook, error) {
	book, err := readReviewBook(filepath.Join(p.owner, reviewFile), owner, now)
	if err != nil {
		return reviewBook{}, err
	}
	requests, err := readReviewBook(filepath.Join(p.owner, reviewRequestFile), owner, now)
	if err != nil {
		return reviewBook{}, err
	}
	for key, r := range requests.Items {
		if _, exists := book.Items[key]; exists {
			return reviewBook{}, errReviewData
		}
		book.Items[key] = r
	}
	return book, nil
}

// A selector always comes from this chat's saved question. A reservation
// in the shared book cannot make an undelivered request visible to B, even
// for cancellation. An exchanged invitation can also resume by question.
func (p *Profile) questionKey(book reviewBook, self chatOwner, req reviewRequest) (string, error) {
	key := ""
	for k, r := range book.Items {
		if r.Answer == req.parent {
			return "", errReviewUnavailable
		}
		if r.Question == req.parent {
			if key != "" {
				return "", errReviewUnavailable
			}
			key = k
		}
	}
	r, ok := book.Items[key]
	if !ok || r.B == nil || r.A != self && *r.B != self {
		return "", errReviewUnavailable
	}
	peer := r.A
	if r.A == self {
		peer = *r.B
	}
	if peer.Name != req.peer || !p.reviewMarkersMatch(r, key) {
		return "", errReviewUnavailable
	}
	if req.op == "cancel" {
		// Cancellation can still stop our pending send after blocking.
		q, err := p.reviewMessage(peer, r.A == self, r.Question, "", r)
		if err != nil || q == nil {
			return "", errReviewUnavailable
		}
	}
	return key, nil
}

// Called under the owner, outbox and contact locks. Deduplicate only
// currently active named requests in this direction. Never pick by date,
// use the other profile's mail or merge two independent invitations.
func (p *Profile) namedRequest(ctx context.Context, book reviewBook, pair reviewInvitation, text string) (string, error) {
	found := ""
	for key, r := range book.Items {
		if r.A != pair.A || *r.B != *pair.B {
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if r.Created > time.Now().UnixMilli() || !p.reviewMarkersMatch(r, key) {
			return "", errReviewData
		}
		q, err := p.reviewMessage(*r.B, true, r.Question, "", r)
		if err != nil || q == nil {
			return "", errReviewStopped
		}
		if q.Text == text {
			if found != "" {
				return "", errReviewData
			}
			found = key
		}
	}
	if found == "" && len(book.Items) >= reviewLimit {
		return "", errReviewFull
	}
	return found, nil
}
