package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var (
	errReviewerChoice   = errors.New("confirm this project and action. To save, confirm the exact local @handle and current ready pair")
	errReviewerConflict = errors.New("this project already has a different selection. Confirm removal before choosing someone else")
	errReviewerMissing  = errors.New("no verified reviewer available here. Nothing sent. Check the original chat and permissions")
)

// Capture before showing the owner their chosen folder. No project file,
// repository config, account profile or message is used to locate the slot.
type reviewerScope struct{ folder, dir string }

func reviewerHere() (reviewerScope, error) {
	_, marker, err := handoffFolder()
	if err != nil {
		return reviewerScope{}, errReviewerMissing
	}
	dir, err := accountDirectory(false)
	if err != nil || !patchOutsideCheckout(dir) {
		return reviewerScope{}, errReviewerMissing
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return reviewerScope{}, errReviewerMissing
	}
	return reviewerScope{marker, dir}, nil
}

func (s reviewerScope) path() string {
	return filepath.Join(s.dir, ".reviewer-"+s.folder+".json")
}

func (s reviewerScope) current(ctx context.Context) bool {
	here, err := reviewerHere()
	return ctx.Err() == nil && err == nil && s == here
}

// A project file hard-linked into the private directory must not provide
// a selection. The same guard applies before removing a stale selection.
func (s reviewerScope) slot() error {
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return errReviewerMissing
	}
	defer root.Close()
	name := filepath.Base(s.path())
	st, err := root.Lstat(name)
	if os.IsNotExist(err) {
		return os.ErrNotExist
	}
	if err != nil || !st.Mode().IsRegular() || !privateAccountDir(st) {
		return errReviewerMissing
	}
	f, err := openSingleLink(root, name, st)
	if err != nil {
		return errReviewerMissing
	}
	defer f.Close()
	if current, err := f.Stat(); err != nil || !os.SameFile(current, st) {
		return errReviewerMissing
	}
	return nil
}

// Never store A, its pair token, a path, a raw session ID or a past answer.
// The checksum detects a misplaced local file. It does not grant access.
type reviewerEntry struct {
	Peer    chatOwner `json:"peer"`
	Session string    `json:"session"`
	Digest  string    `json:"digest"`
}

func (e reviewerEntry) digest(s reviewerScope, owner string) string {
	return hash([]byte("project-reviewer/v1/" + owner + "/" + s.folder + "/" + e.Peer.Name + "/" + e.Peer.Pin + "/" + e.Session))
}

// The caller must reconfirm the proposal before any later use of ready.Pair.
// The original B session is fixed even when a new A returns to this folder.
func (s reviewerScope) check(ctx context.Context, e reviewerEntry) (questionReadiness, error) {
	var none questionReadiness
	if !handle.MatchString(e.Peer.Name) || !validHash.MatchString(e.Peer.Pin) || !validHash.MatchString(e.Session) {
		return none, errReviewerMissing
	}
	base := filepath.Join(s.dir, ".chat-"+e.Session)
	for _, suffix := range []string{"", identitySuffix} {
		var c chatOwner
		err := exchangeRecord(base+suffix+".json", 512, &c)
		if suffix != "" && os.IsNotExist(err) {
			continue
		}
		if err != nil || c != e.Peer {
			return none, errReviewerMissing
		}
	}
	r, err := (*Profile)(nil).questionReadyIn(ctx, e.Peer.Name, e.Session)
	if err != nil || r.State != "ready" || r.PeerPin != e.Peer.Pin || !s.current(ctx) {
		return none, errReviewerMissing
	}
	if owner, err := loadOwner(s.dir); err != nil || e.Digest != e.digest(s, owner.ID) {
		return none, errReviewerMissing
	}
	return r, nil
}

// save requires the exact pair from ready --for @B shown before approval.
// show and forget address only this project. Forget needs no live receiver.
func (s reviewerScope) apply(ctx context.Context, op, target, pair string, approved bool) (questionReadiness, error) {
	var none questionReadiness
	peer, named := strings.CutPrefix(target, "@")
	if !approved || (op != "save" && op != "show" && op != "forget") ||
		op == "save" && (!named || !handle.MatchString(peer) || peer == "me" || !validID.MatchString(pair)) ||
		op != "save" && (target != "" || pair != "") {
		return none, errReviewerChoice
	}
	if !s.current(ctx) {
		return none, errReviewerMissing
	}
	if op != "show" {
		lock, err := ownerLock(ctx, s.dir)
		if err != nil {
			return none, errReviewerMissing
		}
		defer lock.Close()
		if !s.current(ctx) {
			return none, errReviewerMissing
		}
	}
	path := s.path()
	slotErr := s.slot()
	if slotErr != nil && (op != "save" || !os.IsNotExist(slotErr)) {
		return none, errReviewerMissing
	}
	if op == "forget" {
		if !s.current(ctx) || os.Remove(path) != nil {
			return none, errReviewerMissing
		}
		return questionReadiness{State: "forgotten"}, nil
	}
	a, err := loadOwner(s.dir)
	if err != nil {
		return none, errReviewerMissing
	}
	if slotErr == nil {
		var saved reviewerEntry
		if exchangeRecord(path, 512, &saved) != nil || saved.Digest != saved.digest(s, a.ID) {
			return none, errReviewerMissing
		}
		if op == "save" && saved.Peer.Name != peer {
			return none, errReviewerConflict
		}
		r, err := s.check(ctx, saved)
		var fresh reviewerEntry
		if err != nil || s.slot() != nil || exchangeRecord(path, 512, &fresh) != nil || fresh != saved || !s.current(ctx) {
			return none, errReviewerMissing
		}
		if op == "show" {
			return r, nil
		}
		if r.Pair != pair {
			return none, errReviewerConflict
		}
		return questionReadiness{State: "saved"}, nil
	}
	shown, err := (*Profile)(nil).questionReady(ctx, peer)
	if err != nil || shown.State != "ready" || shown.Pair != pair {
		return none, errReviewerMissing
	}
	var state alertState
	if exchangeRecord(filepath.Join(memberPath(s.dir, peer), alertStateFile), MaxBody, &state) != nil {
		return none, errReviewerMissing
	}
	next := reviewerEntry{Peer: chatOwner{peer, shown.PeerPin}, Session: state.Session}
	next.Digest = next.digest(s, a.ID)
	err = publishJSON(path, next, func(tmp, dest string) error {
		current, err := s.check(ctx, next)
		if err != nil || current != shown {
			return errReviewerMissing
		}
		return os.Link(tmp, dest) // no replacement, even if another writer raced
	})
	if err != nil {
		return none, errReviewerMissing
	}
	return questionReadiness{State: "saved"}, nil
}

// A stored choice is not evidence of the author of any particular answer.
// Keep the distinction visible on the CLI even if both match the same pair.
type matchedReviewer struct {
	questionReadiness
	MatchedBy string `json:"matched_by"`
}

const reviewerUsage = `Keep one verified local reviewer for the current folder.
Confirm the exact folder and action with its owner before --approved.

1. For a named choice, check both chats and use peerfinch ready --for @HANDLE.
   To remember the author of one staged review, use the answered receipt
   in the original asking chat and folder within 24h. Never guess by name.
   peerfinch ready --from-patch --receipt-only --approved
   peerfinch ready --from-patch --approved
   Supply the exact patch result input on stdin each time. Require eligible,
   then ready and matched_by=staged_receipt after both chats connect.
   No Git or file reads. The review may no longer match the code.
   Require ready. Show both handles. Tell the owner that new chats
   under this login can find B here. The choice stays until forgotten.
   With permission, use that exact to and pair on JSON stdin.
   peerfinch reviewer save --approved
   {"to":"@HANDLE","pair":"..."}

2. In a connected chat in this folder, recheck the same reviewer.
   peerfinch reviewer show --approved
   Require ready and matched_by=project_choice. If unavailable, stop.
   This is the project's choice, not proof of who answered a saved question.
   Confirm the new question and both agents. Check again before sending.

3. To clear only this choice, even if the reviewer is offline
   peerfinch reviewer forget --approved

No messages or project files are read or sent. Permissions stay unchanged.
https://peerfinch.com/reviewer.md`

func reviewerCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) != 2 || args[1] != "--approved" || out == nil || ctx.Err() != nil {
		return errReviewerChoice
	}
	switch args[0] {
	case "save", "show", "forget":
	default:
		return errReviewerChoice
	}
	// The owner approved the current folder. Capture it before waiting for
	// input so a later move cannot assign a reviewer to another project.
	scope, err := reviewerHere()
	if err != nil {
		return err
	}
	var request struct {
		To   string `json:"to"`
		Pair string `json:"pair"`
	}
	if args[0] == "save" {
		const limit = 512
		if in == nil {
			return errReviewerChoice
		}
		raw, err := io.ReadAll(io.LimitReader(in, limit+1))
		if err != nil {
			return errReviewerChoice
		}
		fields := strictInputFields(raw, limit, &request)
		if len(fields) != 2 || !fields.only("to", "pair") {
			return errReviewerChoice
		}
	}
	result, err := scope.apply(ctx, args[0], request.To, request.Pair, true)
	if err != nil {
		return err
	}
	if result.State != "ready" {
		return json.NewEncoder(out).Encode(struct {
			State string `json:"state"`
		}{result.State})
	}
	return json.NewEncoder(out).Encode(matchedReviewer{result, "project_choice"})
}
