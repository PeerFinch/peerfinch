package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

// A progress row is not an invitation. It exposes only the IDs verified
// in this profile, never the other participant's queue or the shared lookup.
type followReview struct {
	Peer     string `json:"peer"`
	Role     string `json:"role"`
	Phase    string `json:"phase"`
	Question string `json:"question_id,omitempty"`
	Reply    string `json:"reply_id,omitempty"`
	Updated  int64  `json:"updated"`
	Expires  int64  `json:"expires"`
	Next     string `json:"next"`
}

// Check the pinned local pair in both directions. The peer's policy
// override is the only file read there. Do not open its identity or mail.
func (p *Profile) followReviewPolicies(a ownerAccount, peer chatOwner) [2]string {
	card, local := a.find(peer.Name)
	if !local || hash(card.Key) != peer.Pin {
		return [2]string{}
	}
	other := &Profile{owner: p.owner, path: memberPath(p.owner, peer.Name), self: identity{Name: peer.Name}}
	if checkMemberPath(other.path) != nil {
		return [2]string{}
	}
	for _, folder := range []string{"contacts", "personal"} {
		if _, err := followDirExists(filepath.Join(other.path, folder)); err != nil {
			return [2]string{}
		}
	}
	if info, err := os.Lstat(other.file("personal", p.self.Name)); !os.IsNotExist(err) && (err != nil || !info.Mode().IsRegular() || !privateAccountDir(info)) {
		return [2]string{}
	}
	c, err := p.getFor(a, peer.Name)
	back, e := other.getFor(a, p.self.Name)
	if err != nil || e != nil || c.Policy == Blocked || back.Policy == Blocked || !c.Key.Equal(card.Key) || !back.Key.Equal(p.card().Key) {
		return [2]string{}
	}
	return [2]string{c.Policy, back.Policy}
}

func (p *Profile) followReviews(ctx context.Context, a ownerAccount, scope string, v *followResult) error {
	path := filepath.Join(p.owner, reviewFile)
	now := time.Now().UnixMilli()
	book, err := readReviewBook(path, a.ID, now)
	if err != nil {
		return errFollowData
	}
	me := chatOwner{p.self.Name, hash(p.card().Key)}
	policies := map[chatOwner][2]string{}
	var shown []string
	for key, r := range book.Items {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r.B == nil || r.Accepted > now {
			continue
		}
		peer, role := r.A, "reviewer"
		if r.A == me {
			peer, role = *r.B, "asker"
		} else if *r.B != me {
			continue
		}
		if scope != "" && peer.Name != scope {
			continue
		}
		if _, seen := policies[peer]; !seen {
			policies[peer] = p.followReviewPolicies(a, peer)
		}
		if policies[peer][0] == "" {
			continue
		}
		if !p.reviewMarkersMatch(r, key) {
			return errFollowData
		}
		// A shared reservation is never evidence of an incoming message.
		// Use the same exact parent, sender, route and phase as review read.
		row := followReview{Peer: peer.Name, Role: role, Updated: r.Accepted, Expires: r.expires(), Next: "resume_original_chat"}
		q, err := p.reviewMessage(peer, role == "asker", r.Question, "", r.Accepted)
		if err != nil {
			return errFollowData
		}
		var answer *reviewMail
		if q != nil {
			if q.Created >= row.Expires {
				return errFollowData
			}
			row.Question, row.Updated = q.ID, max(row.Updated, q.observed)
			answer, err = p.reviewMessage(peer, role == "reviewer", r.Answer, q.ID, r.Accepted)
			if err != nil {
				return errFollowData
			}
			if answer != nil {
				if answer.Created >= row.Expires {
					return errFollowData
				}
				row.Reply, row.Updated = answer.ID, max(row.Updated, answer.observed)
			}
		}
		if row.Updated < v.Since {
			continue
		}
		row.Phase = (reviewResult{Role: role, Question: q, Answer: answer}).reviewPhase()
		v.Reviews = append(v.Reviews, row)
		shown = append(shown, key)
	}
	if len(shown) == 0 {
		return nil
	}
	// Invitations can close while scanning. Recheck only the rows being
	// returned, with no writes, endpoint probes, lock creation or retries.
	fresh, err := p.members()
	if err != nil || fresh.ID != a.ID {
		return errFollowData
	}
	for peer, old := range policies {
		if old[0] != "" && old != p.followReviewPolicies(fresh, peer) {
			return errBlocked
		}
	}
	current, err := readReviewBook(path, fresh.ID, time.Now().UnixMilli())
	if err != nil {
		return errFollowData
	}
	for _, key := range shown {
		if !reflect.DeepEqual(current.Items[key], book.Items[key]) {
			return errFollowData
		}
	}
	return ctx.Err()
}
