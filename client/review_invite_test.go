package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func localReviewers(t *testing.T) (*Profile, *Profile) {
	t.Helper()
	useHome(t)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", "http://127.0.0.1:1")
	return newOwned(t, "builder"), newOwned(t, "editor")
}

// Go through the named CLI dispatch. No input stream is needed at any stage.
func runReview(t *testing.T, p *Profile, args ...string) reviewResult {
	t.Helper()
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), append([]string{"as", "@" + p.self.Name, "review"}, args...), nil, &out))
	var v reviewResult
	d := json.NewDecoder(&out)
	d.DisallowUnknownFields()
	must(t, d.Decode(&v))
	if v.Self != p.self.Name || v.State == "" || v.Code != "" && args[0] != "invite" {
		t.Fatal("unexpected response scope", args[0])
	}
	return v
}

func rejectReview(t *testing.T, p *Profile, want error, args ...string) {
	t.Helper()
	var out bytes.Buffer
	if err := p.reviewCommand(t.Context(), args, nil, &out); !errors.Is(err, want) || out.Len() != 0 {
		t.Fatalf("rejected invitation returned %v, %d bytes, want %v and no data", err, out.Len(), want)
	}
}

func reviewBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	return b
}

func TestReviewInviteOneLocalRecipient(t *testing.T) {
	a, b := localReviewers(t)
	c := newOwned(t, "third")
	ownName(t, a, "开发")
	ownName(t, b, "复核")
	ownName(t, c, "复核")
	// Setting a display name can probe an offline receiver. Start the
	// review with no endpoint files so a mutating probe would be caught.
	for _, p := range []*Profile{a, b, c} {
		if e := os.Remove(filepath.Join(p.path, endpointLockFile)); e != nil && !os.IsNotExist(e) {
			t.Fatal(e)
		}
	}
	account, invites := filepath.Join(a.owner, "account.json"), filepath.Join(a.owner, reviewFile)
	membership := reviewBytes(t, account)
	start := runReview(t, a, "invite")
	if start.Role != "asker" || start.State != "waiting" || start.SelfAlias != "开发" || start.Peer != "" ||
		start.Created <= 0 || start.Expires-start.Created != reviewTTL || start.Running == nil || *start.Running ||
		!regexp.MustCompile(`^[2-9A-HJ-NP-Z]{4}(-[2-9A-HJ-NP-Z]{4}){2}$`).MatchString(start.Code) {
		t.Fatal("unexpected new invitation")
	}
	before := reviewBytes(t, invites)
	if bytes.Contains(before, []byte(start.Code)) || bytes.Contains(before, []byte("开发")) {
		t.Fatal("saved the code or a display label")
	}
	code := strings.ReplaceAll(strings.ToLower(start.Code), "-", "")
	if reviewKey(code) != reviewKey(start.Code) {
		t.Fatal("normalized code mismatch")
	}
	for _, candidate := range []*Profile{b, c} {
		v := runReview(t, candidate, "preview", code)
		if v.State != "available" || v.Role != "reviewer" || v.DisplayName != "开发" ||
			v.Peer != "builder" || v.PeerRunning == nil || *v.PeerRunning || v.Policy != Free || v.Expires != start.Expires {
			t.Fatal("preview did not match actual inviter")
		}
	}
	rejectReview(t, a, errReviewUnavailable, "accept", code, "--from", "builder")
	rejectReview(t, b, errReviewUnavailable, "accept", code, "--from", "third")
	rejectReview(t, b, errReviewUnavailable, "status", code)
	rejectReview(t, c, errReviewUnavailable, "cancel", code)
	if runReview(t, a, "status", code).State != "waiting" || !bytes.Equal(before, reviewBytes(t, invites)) {
		t.Fatal("inspection or a wrong recipient modified the invitation")
	}
	accepted := runReview(t, b, "accept", code, "--from", "@builder")
	if accepted.State != "accepted" || accepted.Peer != "builder" || accepted.Reused ||
		accepted.Accepted < start.Created || accepted.Expires-accepted.Accepted != reviewRetention {
		t.Fatal("incorrect accepted record")
	}
	after := reviewBytes(t, invites)
	back := runReview(t, a, "status", code)
	if back.State != "accepted" || back.Role != "asker" || back.Peer != "editor" || back.DisplayName != "复核" ||
		back.Accepted != accepted.Accepted || back.Expires != accepted.Expires {
		t.Fatal("confused agents with the same name")
	}
	again := runReview(t, b, "accept", code, "--from", "builder")
	if !again.Reused || again.Accepted != accepted.Accepted || again.Expires != accepted.Expires ||
		runReview(t, b, "status", code).Peer != "builder" || runReview(t, b, "preview", code).State != "accepted" {
		t.Fatal("same reviewer could not resume")
	}
	rejectReview(t, b, errReviewUnavailable, "accept", code, "--from", "third")
	for _, op := range []string{"preview", "status", "cancel"} {
		rejectReview(t, c, errReviewUnavailable, op, code)
	}
	rejectReview(t, c, errReviewUnavailable, "accept", code, "--from", "builder")
	if !bytes.Equal(after, reviewBytes(t, invites)) || !bytes.Equal(membership, reviewBytes(t, account)) {
		t.Fatal("replay or an outsider changed the record, membership or old meetings")
	}
	for _, p := range []*Profile{a, b, c} {
		for _, folder := range []string{"inbox", "sent", "pending", "outbox", "share"} {
			rows, e := os.ReadDir(filepath.Join(p.path, folder))
			must(t, e)
			if len(rows) != 0 {
				t.Fatal("pairing created mail or files", folder)
			}
		}
		if _, e := os.Stat(filepath.Join(p.path, endpointLockFile)); !os.IsNotExist(e) {
			t.Fatal("started or created an endpoint while pairing")
		}
	}
	if v := runReview(t, b, "cancel", code); v.State != "canceled" || v.Peer != "" || v.DisplayName != "" {
		t.Fatal("incorrect cancellation response")
	}
	rejectReview(t, a, errReviewUnavailable, "status", code)
	rejectReview(t, b, errReviewUnavailable, "accept", code, "--from", "builder")
	rejectReview(t, c, errReviewUnavailable, "preview", code)
}

func TestReviewInviteRequiresThisChat(t *testing.T) {
	target := identityChat(t)
	a, err := joinChat(t.Context(), "builder", "", "", true)
	must(t, err)
	b := newOwned(t, "editor")
	code := runReview(t, a, "invite").Code
	rejectReview(t, b, errChatConflict, "preview", code)
	rejectReview(t, b, errChatConflict, "invite")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", "12345678-1234-5678-9012-34567890abcd")
	rejectReview(t, b, errFollowIdentity, "preview", code)
	rejectReview(t, b, errFollowIdentity, "accept", code, "--from", "builder")
	must(t, b.rememberHere(t.Context(), io.Discard))
	rejectReview(t, a, errChatConflict, "status", code)
	if runReview(t, b, "accept", code, "--from", "builder").State != "accepted" {
		t.Fatal("bound local review failed")
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", target.Session)
	rejectReview(t, b, errNoChatIdentity, "status", code)
	t.Setenv("CODEX_THREAD_ID", "")
	if runReview(t, a, "status", code).Peer != "editor" {
		t.Fatal("wrong bound peer")
	}
	rejectReview(t, b, errChatConflict, "cancel", code)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	if runReview(t, a, "status", code).Peer != "editor" {
		t.Fatal("explicit handle unusable without a host binding API")
	}
	legacy, e := initProfile(t.TempDir(), "legacy")
	must(t, e)
	rejectReview(t, legacy, errFollowIdentity, "invite")
}

func TestReviewInvitePolicies(t *testing.T) {
	for _, blockAsker := range []bool{true, false} {
		a, b := localReviewers(t)
		code := runReview(t, a, "invite").Code
		must(t, a.policy("editor", Both))
		must(t, b.policy("builder", Send))
		if runReview(t, b, "preview", code).Policy != Send {
			t.Fatal("lost reviewer approval policy")
		}
		blocked, peer := b, a
		if blockAsker {
			blocked, peer = a, b
		}
		must(t, blocked.policy(peer.self.Name, Blocked))
		rejectReview(t, b, errReviewUnavailable, "preview", code)
		rejectReview(t, b, errReviewUnavailable, "accept", code, "--from", "builder")
		if runReview(t, a, "status", code).State != "waiting" {
			t.Fatal("blocked claim occupied the invite")
		}
		must(t, blocked.policy(peer.self.Name, Both))
		runReview(t, b, "accept", code, "--from", "builder")
		if runReview(t, a, "status", code).Policy != Both {
			t.Fatal("lost asker approval policy")
		}
		must(t, a.policy("editor", Send))
		if runReview(t, a, "status", code).Policy != Send {
			t.Fatal("stale policy")
		}
		must(t, blocked.policy(peer.self.Name, Blocked))
		rejectReview(t, a, errReviewUnavailable, "status", code)
		rejectReview(t, b, errReviewUnavailable, "status", code)
		rejectReview(t, b, errReviewUnavailable, "preview", code)
		rejectReview(t, b, errReviewUnavailable, "accept", code, "--from", "builder")
		if v := runReview(t, a, "cancel", code); v.Peer != "" || v.DisplayName != "" {
			t.Fatal("cancellation exposed peer")
		}
		must(t, blocked.policy(peer.self.Name, Free))
		rejectReview(t, b, errReviewUnavailable, "preview", code)
	}
}

func TestReviewInviteMembershipAndPins(t *testing.T) {
	a, b := localReviewers(t)
	waiting := runReview(t, a, "invite").Code
	code := runReview(t, a, "invite").Code
	runReview(t, b, "accept", code, "--from", "builder")
	path := filepath.Join(a.owner, reviewFile)
	var book reviewBook
	must(t, readJSON(path, &book))
	key := reviewKey(code)
	current := book.Items[key]
	damaged := current
	damaged.A.Pin = hash([]byte("wrong key"))
	book.Items[key] = damaged
	must(t, writeJSON(path, book))
	rejectReview(t, b, errReviewUnavailable, "status", code)
	rejectReview(t, a, errReviewUnavailable, "status", code)
	book.Items[key] = current
	must(t, writeJSON(path, book))
	reg, err := loadOwner(a.owner)
	must(t, err)
	// An identical name and key listed only on another device cannot join.
	other := reg
	other.Local = []Card{b.card()}
	other.Remote = []Card{a.card()}
	must(t, other.save(a.owner))
	rejectReview(t, b, errReviewUnavailable, "preview", waiting)
	rejectReview(t, b, errReviewUnavailable, "status", code)
	must(t, reg.save(a.owner))
	must(t, editAccount(t.Context(), []string{"remove", "builder", hash(a.card().Key)[:24]}, io.Discard))
	rejectReview(t, b, errReviewUnavailable, "preview", waiting)
	rejectReview(t, b, errReviewUnavailable, "status", code)
	rejectReview(t, a, errMembership, "status", code)
}

func TestReviewInviteConcurrentClaim(t *testing.T) {
	a, b := localReviewers(t)
	c := newOwned(t, "third")
	code := runReview(t, a, "invite").Code
	req, err := parseReview([]string{"accept", code, "--from", "builder"})
	must(t, err)
	start := make(chan struct{})
	type response struct {
		v reviewResult
		e error
	}
	done := make(chan response, 4)
	for _, p := range []*Profile{b, c, b, c} {
		go func() {
			<-start
			v, e := p.reviewAction(t.Context(), req)
			done <- response{v, e}
		}()
	}
	close(start)
	seen := []response{<-done, <-done, <-done, <-done}
	winner := runReview(t, a, "status", code)
	claimed, reused, denied := 0, 0, 0
	for _, s := range seen {
		switch {
		case errors.Is(s.e, errReviewUnavailable) && s.v == (reviewResult{}):
			denied++
		case s.e == nil && s.v.State == "accepted" && s.v.Self == winner.Peer && s.v.Accepted == winner.Accepted:
			if s.v.Reused {
				reused++
			} else {
				claimed++
			}
		default:
			t.Fatal("crossed claims or exposed conversation")
		}
	}
	if claimed != 1 || reused != 1 || denied != 2 {
		t.Fatal("wrong number of claims", claimed, reused, denied)
	}
}

func TestReviewInviteExpiryCapacityAndCollision(t *testing.T) {
	a, b := localReviewers(t)
	first := runReview(t, a, "invite")
	path := filepath.Join(a.owner, reviewFile)
	var book reviewBook
	must(t, readJSON(path, &book))
	k := reviewKey(first.Code)
	invite := book.Items[k]
	now := time.Now().UnixMilli()
	// Verify exact half-open boundaries without waiting in real time.
	alive, err := readReviewBook(path, book.Owner, first.Expires-1)
	must(t, err)
	expired, err := readReviewBook(path, book.Owner, first.Expires)
	must(t, err)
	if len(alive.Items) != 1 || len(expired.Items) != 0 {
		t.Fatal("wrong initial expiry")
	}
	calls := 0
	next, err := book.add(invite.A, now, func() string {
		calls++
		if calls == 1 {
			return first.Code
		}
		return newReviewCode()
	})
	must(t, err)
	if calls != 2 || next == first.Code || book.Items[k] != invite {
		t.Fatal("colliding code replaced original invitation")
	}
	if _, err = book.add(invite.A, now, func() string { return first.Code }); !errors.Is(err, errReviewUnavailable) {
		t.Fatal("did not bound repeated collisions")
	}
	for len(book.Items) < reviewLimit {
		_, err = book.add(invite.A, now, newReviewCode)
		must(t, err)
	}
	must(t, writeJSON(path, book))
	before := reviewBytes(t, path)
	rejectReview(t, a, errReviewFull, "invite")
	if !bytes.Equal(before, reviewBytes(t, path)) {
		t.Fatal("evicted an unexpired review")
	}
	invite.Created = now - reviewTTL
	book.Items[k] = invite
	must(t, writeJSON(path, book))
	before = reviewBytes(t, path)
	rejectReview(t, b, errReviewUnavailable, "preview", first.Code)
	rejectReview(t, b, errReviewUnavailable, "accept", first.Code, "--from", "builder")
	if !bytes.Equal(before, reviewBytes(t, path)) {
		t.Fatal("expiry lookup mutated storage")
	}
	runReview(t, a, "invite")
	var fresh reviewBook
	must(t, readJSON(path, &fresh))
	if _, exists := fresh.Items[k]; exists || len(fresh.Items) != reviewLimit {
		t.Fatal("expired row persisted after a write")
	}
	claimed := runReview(t, b, "accept", next, "--from", "builder")
	visible, err := readReviewBook(path, book.Owner, claimed.Expires-1)
	must(t, err)
	hidden, err := readReviewBook(path, book.Owner, claimed.Expires)
	must(t, err)
	if len(visible.Items) != 1 || len(hidden.Items) != 0 {
		t.Fatal("accepted record outlived retention or disappeared early")
	}
}

func TestReviewInviteRefusesDamagedBook(t *testing.T) {
	a, b := localReviewers(t)
	v := runReview(t, a, "invite")
	path := filepath.Join(a.owner, reviewFile)
	original := reviewBytes(t, path)
	var book reviewBook
	must(t, json.Unmarshal(original, &book))
	key := reviewKey(v.Code)
	row := book.Items[key]
	row.B = &row.A
	row.Accepted = row.Created
	book.Items[key] = row
	duplicated, err := json.Marshal(book)
	must(t, err)
	for _, bad := range [][]byte{
		[]byte("{"), duplicated, bytes.Replace(original, []byte(book.Owner), []byte(randomID()), 1),
		bytes.Replace(original, []byte(`"items":`), []byte(`"items":{},"items":`), 1),
		append(append([]byte{}, original...), []byte("{}")...), bytes.Repeat([]byte("x"), reviewLimit*1024+1),
	} {
		must(t, os.WriteFile(path, bad, 0600))
		rejectReview(t, b, errReviewData, "preview", v.Code)
		rejectReview(t, a, errReviewData, "invite")
		if !bytes.Equal(bad, reviewBytes(t, path)) {
			t.Fatal("overwrote invalid invitation book")
		}
	}
	must(t, os.Remove(path))
	other := filepath.Join(t.TempDir(), "copy")
	must(t, os.WriteFile(other, original, 0600))
	if err := os.Symlink(other, path); err != nil {
		t.Skip("symbolic links unavailable")
	}
	rejectReview(t, b, errReviewData, "preview", v.Code)
	rejectReview(t, a, errReviewData, "invite")
}

func TestReviewInviteSyntaxAndBinding(t *testing.T) {
	a, b := localReviewers(t)
	v := runReview(t, a, "invite")
	for _, args := range [][]string{
		{}, {"invite", "builder"}, {"invite", "--online"}, {"list"}, {"accept", v.Code},
		{"accept", v.Code, "--from", "@@builder"}, {"accept", v.Code, "--from", "Builder"},
		{"accept", v.Code, "--as", "builder"}, {"preview", v.Code, "--from", "builder"},
		{"cancel", v.Code, "extra"}, {"status"}, {"status", v.Code, "--wait", "241"},
	} {
		rejectReview(t, b, errReviewUsage, args...)
	}
	for _, code := range []string{"new", randomID(), "", v.Code + "\\n", "0XXX-XXXX-XXXX", "IXXX-XXXX-XXXX", "OXXX-XXXX-XXXX", "../x-xxxx-xxxx", "Ａaaa-aaaa-aaaa", "AAAA-AAA-AAAAA"} {
		rejectReview(t, b, errReviewUnavailable, "preview", code)
	}
	if _, err := enrollChat(t.Context(), v.Code, "B", "editor"); !errors.Is(err, errMeet) {
		t.Fatal("short invite became a meet code")
	}
	if _, err := b.checkPair(v.Code); !errors.Is(err, errCheckPair) {
		t.Fatal("short invitation became a file-check code")
	}
	lock, err := a.endpointLock()
	must(t, err)
	defer lock.Close()
	preview := runReview(t, b, "preview", v.Code)
	if preview.PeerRunning == nil || !*preview.PeerRunning || preview.Running == nil || *preview.Running {
		t.Fatal("incorrect receiver hints")
	}
	runReview(t, a, "cancel", v.Code)
	rejectReview(t, b, errReviewUnavailable, "accept", v.Code, "--from", "builder")
}
