package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

var (
	errReviewEntryUsage   = errors.New("use review invite or review accept CODE --from HANDLE, with --require-version VERSION and optionally --create-if-missing or --new-unbound NEW_HANDLE. Only accept supports --foreground SECONDS. A dedicated interactive terminal can add --reply-once-approved for one authorized answer")
	errReviewEntryVersion = errors.New("unexpected PeerFinch version. Verify the approved client before proceeding")
	errReviewUnbound      = errors.New("no stable host session. Use only this chat's own verified as HANDLE. For an approved new identity, explicitly use --new-unbound NEW_HANDLE once")
	errReviewInProgress   = errors.New("a previous review is still open. Resume its original code in this chat. Use as SELF review invite only for a deliberately separate question")
)

// A reserved answer ID can still mean waiting for permission, or the
// connection dropped before the last frame. A fresh invitation using the
// shortcut is safe only after this asker received the exact linked reply.
// Check this profile's own mail. Never ask the reviewer for delivery state.
func (p *Profile) receivedReviewAnswer(r reviewInvitation, key string) bool {
	if r.B == nil || r.Question == "" || r.Answer == "" || !p.reviewMarkersMatch(r, key) {
		return false
	}
	answer, err := p.reviewMessage(*r.B, false, r.Answer, r.Question, r)
	if err != nil || answer == nil || answer.State != "received" {
		return false
	}
	question, err := p.reviewMessage(*r.B, true, r.Question, "", r)
	return err == nil && question != nil
}

// Only the CLI can enter this path. A single interactive reply needs its
// own explicit flag, a stable chat and an exact question received here.
type reviewEntryOptions struct {
	request   reviewRequest
	create    bool
	replyOnce bool
	unbound   string
	wait      time.Duration
}

func parseReviewEntry(args []string) (reviewEntryOptions, error) {
	var opts reviewEntryOptions
	n := 1
	if len(args) > 0 && args[0] == "accept" {
		n = 4
	}
	if len(args) < n || args[0] != "invite" && args[0] != "accept" {
		return opts, errReviewEntryUsage
	}
	r, err := parseReview(args[:n])
	if err != nil {
		return opts, err
	}
	opts.request = r
	var checked bool
	for tail := args[n:]; len(tail) > 0; {
		switch {
		case tail[0] == "--require-version" && !checked && len(tail) >= 2:
			if tail[1] != version {
				return opts, errReviewEntryVersion
			}
			checked = true
			tail = tail[2:]
		case tail[0] == "--reply-once-approved" && r.op == "accept" && !opts.replyOnce:
			opts.replyOnce = true
			tail = tail[1:]
		case tail[0] == "--create-if-missing" && !opts.create:
			opts.create = true
			tail = tail[1:]
		case tail[0] == "--new-unbound" && !opts.create && len(tail) >= 2 && handle.MatchString(tail[1]) && tail[1] != "me":
			opts.create = true
			opts.unbound = tail[1]
			tail = tail[2:]
		case tail[0] == "--foreground" && r.op == "accept" && opts.wait == 0 && len(tail) >= 2:
			read, err := parseReview([]string{"read", args[1], "--foreground", tail[1]})
			if err != nil {
				return opts, err
			}
			opts.wait = read.foreground
			tail = tail[2:]
		default:
			return opts, errReviewEntryUsage
		}
	}
	if !checked || opts.replyOnce && (opts.wait == 0 || opts.unbound != "") {
		return opts, errReviewEntryUsage
	}
	return opts, nil
}

type reviewEnrollment struct {
	target    chatTarget
	staged    bool
	published bool
}

// Prepare and flush the invitation before publishing a new identity. A
// rejected claim or failure to prepare the book leaves no new membership.
func (e *reviewEnrollment) publish(ctx context.Context, p *Profile, a ownerAccount, v reviewResult, path string, book reviewBook) error {
	if e == nil {
		return writeJSON(path, book)
	}
	return publishJSON(path, book, func(draft, dst string) error {
		if err := e.commit(ctx, p, a, v); err != nil {
			return err
		}
		return os.Rename(draft, dst)
	})
}

// The member lock is still held. The first call never starts or takes
// over an existing receiver, even when its version happens to match.
func (e *reviewEnrollment) commit(ctx context.Context, p *Profile, a ownerAccount, v reviewResult) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if v.Running == nil || *v.Running || v.Peer != "" && (v.PeerRunning == nil || *v.PeerRunning) {
		return errReviewForegroundBusy
	}
	if !e.staged {
		return p.followIdentity()
	}
	// Publishing is ordered. A saved invitation must never point at a
	// missing or unbound new profile. Never replace a pre-existing path.
	path := memberPath(p.owner, p.self.Name)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return errNameTaken
	}
	if err := os.Rename(p.path, path); err != nil {
		return err
	}
	stage := p.path
	p.path = path
	// Register the new chat pointer first. A process killed before the
	// account commit can leave an unverifiable pointer, never an invisible
	// extra member that would silently be duplicated by --create-if-missing.
	err := e.target.saveIdentity(p)
	if err == nil {
		err = a.save(p.owner)
		if id := e.target.digest(); err != nil && id != "" {
			pointer := filepath.Join(p.owner, ".chat-"+id+identitySuffix+".json")
			if value, readErr := readChatOwner(pointer); readErr == nil && value == (chatOwner{p.self.Name, hash(p.card().Key)}) {
				_ = os.Remove(pointer)
			}
		}
	}
	if err != nil {
		if moveErr := os.Rename(path, stage); moveErr != nil {
			return fmt.Errorf("could not register @%s. Inspect this new identity before retrying: %w", p.self.Name, err)
		}
		return err
	}
	e.published = true
	return p.followIdentity()
}

// Serialise current, any explicitly allowed creation, and the claim.
// Unbound callers must choose an unused name and cannot reuse it by retry.
func (o reviewEntryOptions) begin(ctx context.Context, t chatTarget) (*Profile, reviewResult, bool, error) {
	var none reviewResult
	create := o.create && o.request.op == "invite"
	dir, err := accountDirectory(create)
	if os.IsNotExist(err) {
		if o.request.op == "accept" {
			return nil, none, false, errReviewUnavailable
		}
		return nil, none, false, errFollowIdentity
	}
	if err != nil {
		return nil, none, false, err
	}
	lock, err := ownerLock(ctx, dir)
	if err != nil {
		return nil, none, false, err
	}
	defer lock.Close()
	if err = ctx.Err(); err != nil {
		return nil, none, false, err
	}
	p, err := t.identity()
	if err != nil {
		return nil, none, false, err
	}
	enrollment := reviewEnrollment{target: t}
	var a ownerAccount
	if p != nil {
		if t.otherListener(p) {
			return nil, none, false, errAlreadyAlerting
		}
		if err = p.followIdentity(); err != nil {
			return nil, none, false, err
		}
		a, err = p.members()
		if err != nil {
			return nil, none, false, err
		}
	} else {
		if !o.create {
			return nil, none, false, errFollowIdentity
		}
		a, err = loadOwner(dir)
		if os.IsNotExist(err) && create {
			a = ownerAccount{ID: randomID()}
		} else if err != nil {
			return nil, none, false, err
		}
		if o.request.op == "accept" {
			// Inspect only private, same-account metadata first. A wrong
			// sender, used invitation or ordinary receiver creates nothing.
			now := time.Now().UnixMilli()
			book, err := readReviewBook(filepath.Join(dir, reviewFile), a.ID, now)
			if err != nil {
				return nil, none, false, err
			}
			inv, ok := book.Items[o.request.key]
			if !ok || inv.Created > now || inv.B != nil || inv.A.Name != o.request.from {
				return nil, none, false, errReviewUnavailable
			}
			card, local := a.find(inv.A.Name)
			other := &Profile{path: memberPath(dir, inv.A.Name)}
			if !local || hash(card.Key) != inv.A.Pin || checkMemberPath(other.path) != nil {
				return nil, none, false, errReviewUnavailable
			}
			if running := reviewRunning(other); running == nil || *running {
				return nil, none, false, errReviewForegroundBusy
			}
		}
		name := o.unbound
		if name == "" {
			name = "agent-" + randomID()[:8]
		}
		if err = a.beforeLocalJoin(dir); err != nil {
			return nil, none, false, err
		}
		if err = a.available(dir, Card{Name: name}); err != nil {
			return nil, none, false, err
		}
		stage, err := os.MkdirTemp(dir, ".review-new-")
		if err != nil {
			return nil, none, false, err
		}
		defer func() {
			if !enrollment.published {
				_ = os.RemoveAll(stage)
			}
		}()
		p, err = initProfile(stage, name)
		if err != nil {
			return nil, none, false, err
		}
		p.owner = dir
		a.Local = append(a.Local, p.card())
		enrollment.staged = true
	}
	v, err := p.reviewAsMember(ctx, o.request, a, &enrollment)
	if err != nil && enrollment.published {
		err = fmt.Errorf("local identity @%s was saved. Check this binding and keep the original code. Do not join again: %w", p.self.Name, err)
	}
	return p, v, enrollment.published, err
}

type reviewEntryResult struct {
	reviewResult
	AccountNotice   string      `json:"account_notice,omitempty"`
	Version         string      `json:"version"`
	Session         hostSession `json:"host_session"`
	CreatedIdentity bool        `json:"created_identity"`
}

func reviewEntry(ctx context.Context, args []string, out io.Writer) error {
	opts, err := parseReviewEntry(args)
	if err != nil {
		return err
	}
	t, state := inspectChat("")
	switch state {
	case sessionSingle:
		if opts.unbound != "" {
			return errChatConflict
		}
	case sessionNone:
		if opts.unbound == "" {
			return errReviewUnbound
		}
	default:
		return state.identityError()
	}
	if opts.replyOnce {
		if state != sessionSingle {
			return errReviewUnbound
		}
		tty, err := openReviewTerminal(os.Stdin)
		if err != nil {
			return err
		}
		return opts.interactive(ctx, t, tty, args[1], out)
	}
	return opts.receive(ctx, t, state, nil, "", out)
}

func (opts reviewEntryOptions) receive(ctx context.Context, t chatTarget, state hostSession, tty reviewTerminal, code string, out io.Writer) error {
	until := time.Now().Add(opts.wait)
	p, v, created, err := opts.begin(ctx, t)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%w: %w", errWriteCanceled, err)
		}
		return err
	}
	// A repeated claim returns the existing pairing only. Resuming a
	// previous exchange is a separate, explicit read of the original code.
	if opts.wait != 0 && !v.Reused {
		wait := opts.wait
		if tty != nil {
			// The invitation is already claimed. Report that fact before
			// waiting for the asker, separately from permission to write.
			if err := opts.reportPair(v, out); err != nil {
				return fmt.Errorf("accepted as @%s. Check this review in the same chat. Do not rejoin: %w", p.self.Name, err)
			}
			wait = time.Until(until)
		}
		if wait <= 0 {
			return errReviewReplyInput
		}
		v, err = p.runReview(ctx, reviewRequest{op: "read", key: opts.request.key, foreground: wait, questionOnly: true})
		if err != nil {
			return fmt.Errorf("accepted as @%s. Resume with as %s review read and the original code. Do not rejoin: %w", p.self.Name, p.self.Name, err)
		}
	}
	result := reviewEntryResult{reviewResult: v, Version: version, Session: state, CreatedIdentity: created}
	if created {
		if a, e := loadOwner(p.owner); e == nil {
			result.AccountNotice = p.enrollmentNotice(a)
		}
	}
	if tty != nil && opts.interactiveQuestion(result) {
		return opts.reply(ctx, t, p, tty, code, result, until, out)
	}
	return json.NewEncoder(out).Encode(result)
}
