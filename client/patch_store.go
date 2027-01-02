package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	patchTTL     = int64(24 * time.Hour / time.Millisecond)
	patchUnbound = "unbound"
)

func patchActor() string {
	chat, state := inspectChat("")
	switch state {
	case sessionNone:
		return patchUnbound
	case sessionSingle:
		return chat.digest()
	}
	return ""
}

// The result code starts with 128 random bits. Each narrower capability
// selects the same path without containing the broader capability.
// A reply also needs the claim written by a matching read.
func patchReviewCode(result string) string {
	return "PFP-" + hash([]byte("PeerFinch patch review v1\n" + result))[:32]
}

func patchAnswerCode(review string) string {
	return "PFA-" + hash([]byte("PeerFinch patch answer v1\n" + review))[:32]
}

func patchPath(dir, answer string) string {
	return filepath.Join(dir, hash([]byte("PeerFinch patch path v1\n"+answer))+".json")
}

func patchSelection(files []string) string {
	names := slices.Clone(files)
	slices.Sort(names)
	data, _ := json.Marshal(names)
	return hash(append([]byte("PeerFinch patch paths v1\n"), data...))
}

// Paths, hunks, host IDs and role codes never enter the saved object.
type patchQuestion struct {
	Workspace string `json:"workspace"`
	Selection string `json:"selection"`
	Version   string `json:"version"`
	Owner     string `json:"owner"`
	Text      string `json:"text"`
	Created   int64  `json:"created"`
	Expires   int64  `json:"expires"`
	Nearby    bool   `json:"nearby,omitempty"`
	Round     uint32 `json:"round,omitempty"` // Zero preserves the original record and digest.
	// Reserved before B consents. Keep this marker on later fixes, so a
	// pre-context client cannot read, replace or erase an upgraded record.
	ContextRound   uint32 `json:"context_round,omitempty"`
	ContextSkipped bool   `json:"context_skipped,omitempty"`
	Branch         bool   `json:"branch,omitempty"` // Local committed history, never the index.
	Helper         bool   `json:"helper,omitempty"` // Optional so manual reviews keep their original digest.
}

type patchRecord struct {
	Question  patchQuestion `json:"question"`
	Reviewer  string        `json:"reviewer,omitempty"`
	Verdict   string        `json:"verdict,omitempty"`
	Text      string        `json:"text,omitempty"`
	RoundRead bool          `json:"round_read,omitempty"`
	Digest    string        `json:"digest,omitempty"`
}

// Bind the complete record to the capability, independently of the
// filename. Copying another review into this slot cannot authorize it.
func (r patchRecord) digest(answer string) string {
	r.Digest = ""
	raw, _ := json.Marshal(r)
	return hash(append([]byte("PeerFinch patch record v1\n"+answer+"\n"), raw...))
}

func (r patchRecord) valid(answer string, now int64) bool {
	q := r.Question
	actor := func(id string) bool { return id == patchUnbound || validHash.MatchString(id) }
	if q.Created <= 0 || q.Created > now || q.Expires <= q.Created || q.Expires-q.Created != patchTTL ||
		!validHash.MatchString(q.Workspace) || !validHash.MatchString(q.Selection) || !validHash.MatchString(q.Version) ||
		!actor(q.Owner) || !validPatchText(q.Text, nil) || !r.validRound() || r.Digest != r.digest(answer) {
		return false
	}
	if r.Reviewer != "" && (!actor(r.Reviewer) || r.Reviewer == q.Owner && q.Owner != patchUnbound) {
		return false
	}
	if (q.Helper || q.Branch) && (q.Owner == patchUnbound || r.Reviewer == patchUnbound || q.Nearby || q.Round != 0 || q.ContextRound != 0) {
		return false
	}
	if r.Verdict == "" {
		return r.Text == ""
	}
	return r.Reviewer != "" && validPatchVerdict(r.Verdict) && validPatchText(r.Text, nil)
}

// A single-use helper is never a continuing pair, including for reviewer lookup.
func (r patchRecord) paired() bool {
	return !r.Question.Branch && !r.Question.Helper && r.Question.Owner != patchUnbound && r.Reviewer != "" && r.Reviewer != patchUnbound
}

func (r patchRecord) permits(op, actor string, helper bool) bool {
	if r.Question.Branch && op != "read" && op != "reply" && op != "result" && op != "forget" {
		return false
	}
	// Recheck the mode at every load, including after Git and lock waits.
	// Only the original asker can use the ordinary receipt operations.
	if helper || r.Question.Helper {
		switch op {
		case "read", "reply":
			if !helper || !r.Question.Helper || !validHash.MatchString(actor) {
				return false
			}
		case "result", "compare", "forget":
			return !helper && actor == r.Question.Owner
		default:
			return false
		}
	}
	switch op {
	case "invite":
		return actor == r.Question.Owner && r.Reviewer == "" && r.Verdict == ""
	case "status":
		return r.paired() && (actor == r.Question.Owner || actor == r.Reviewer)
	case "recheck", "result", "compare", "forget":
		return actor == r.Question.Owner
	case "read":
		return (r.Reviewer == "" || actor == r.Reviewer) && (actor == patchUnbound || actor != r.Question.Owner)
	case "reply":
		return r.Reviewer != "" && r.Reviewer == actor
	}
	return false
}

// Check before creating even a parent directory. The configuration location
// can be missing or reached through a symlink into the selected checkout.
func patchOutsideCheckout(path string) bool {
	here, err := os.Stat(".")
	if err != nil {
		return false
	}
	for {
		_, err := os.Lstat(path)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) || path == filepath.Dir(path) {
			return false
		}
		path = filepath.Dir(path)
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	for {
		info, err := os.Stat(path)
		// A linked worktree's Git administration can be outside its root.
		if err != nil || os.SameFile(here, info) || strings.EqualFold(filepath.Base(path), ".git") {
			return false
		}
		parent := filepath.Dir(path)
		if path == parent {
			return true
		}
		path = parent
	}
}

func patchDir(create bool) (string, error) {
	path, err := defaultPath()
	if err != nil {
		return "", errPatchStore
	}
	root := filepath.Dir(path)
	dir := filepath.Join(root, "patches-v1")
	if !patchOutsideCheckout(dir) {
		return "", errPatchStore
	}
	for _, d := range []string{root, dir} {
		if create && os.MkdirAll(d, 0700) != nil {
			return "", errPatchStore
		}
		if ok, err := followDirExists(d); err != nil || !ok {
			return "", errPatchStore
		}
	}
	physical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", errPatchStore
	}
	return physical, nil
}

// Only the short read/modify/write step uses this store's lock. No profile,
// account or Git lock is taken. Waiting for a reply never occupies the lock.
func patchLock(ctx context.Context, dir string) (func(), error) {
	return openPatchLock(ctx, dir, true)
}

func openPatchLock(ctx context.Context, dir string, create bool) (func(), error) {
	return acquirePatchLock(ctx, dir, create, false)
}

// A snapshot may go out of date during lock contention. Wait for the writer
// before retrying, then discard the old Git and working-file reads. Never
// hold the store lock while running Git or opening the owner's files.
func patchSnapshotLock(ctx context.Context, dir string, create bool) (func(), error) {
	return acquirePatchLock(ctx, dir, create, true)
}

func acquirePatchLock(ctx context.Context, dir string, create, snapshot bool) (func(), error) {
	contended := false
	// Invite, compare and status may lock an existing store but never recreate a
	// missing lock file, including when the requested review is unknown.
	flags := os.O_RDONLY
	if create {
		flags = os.O_CREATE | os.O_RDWR
	}
	path := filepath.Join(dir, ".lock")
	unlock, err := waitWriteLock(ctx, func() (func(), error) {
		// Recheck a previously resolved directory before creating a lock.
		// It may have moved during a wait or a Git invocation.
		if current, err := patchDir(false); err != nil || current != dir {
			return nil, errPatchStore
		}
		valid := func(s os.FileInfo) bool { return s.Mode().IsRegular() && privateAccountDir(s) }
		if s, err := os.Lstat(path); !os.IsNotExist(err) && (err != nil || !valid(s)) {
			return nil, errPatchStore
		}
		file, err := os.OpenFile(path, flags, 0600)
		if err != nil {
			return nil, errPatchStore
		}
		if err = lockEndpoint(file); err != nil {
			contended = contended || err == errBusy
			file.Close()
			return nil, err
		}
		current, err := os.Lstat(path)
		opened, statErr := file.Stat()
		if err != nil || statErr != nil || !valid(current) || !os.SameFile(current, opened) {
			file.Close()
			return nil, errPatchStore
		}
		return func() { file.Close() }, nil
	})
	if ctx.Err() != nil {
		if unlock != nil {
			unlock()
		}
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errPatchStore
	}
	if snapshot && contended {
		unlock()
		return nil, errPatchSnapshot
	}
	return unlock, nil
}

type patchScope struct {
	actor, workspace, dir, answer string
	created                       *patchQuestion // Only this command's newly saved question, until its receipt is written.
	nearby                        bool           // Approved in this command, never inferred from a stored record.
	branch                        bool           // Match the selected source on every load and save.
	helper                        bool           // Explicit worker mode, checked against the original question.
	fileNumbers                   bool           // Local output only. Never persisted or passed to Git.
	sameQuestion                  bool
	replacePending                bool // An explicit replacement can never displace an answer.
	round                         uint32
}

func (s patchScope) path() string {
	return patchPath(s.dir, s.answer)
}

func (s patchScope) checkHere(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	_, workspace, err := handoffFolder()
	if err != nil || s.workspace != workspace || s.actor == "" || s.actor != patchActor() {
		return errPatchUnavailable
	}
	return nil
}

func (s patchScope) check(ctx context.Context) error {
	if err := s.checkHere(ctx); err != nil {
		return err
	}
	if dir, err := patchDir(false); err != nil || dir != s.dir {
		return errPatchStore
	}
	return nil
}

func (s patchScope) load(ctx context.Context, op string) (patchRecord, error) {
	var r patchRecord
	if err := s.check(ctx); err != nil {
		return r, err
	}
	// The existing private-record reader bounds the input, checks the open
	// file and rejects duplicate, unknown and noncanonical fields.
	if exchangeRecord(s.path(), handoffLimit, &r) != nil {
		return patchRecord{}, errPatchUnavailable
	}
	now := time.Now().UnixMilli()
	if s.branch != r.Question.Branch || !r.valid(s.answer, now) || r.Question.Workspace != s.workspace || !r.permits(op, s.actor, s.helper) ||
		op != "forget" && now >= r.Question.Expires {
		return patchRecord{}, errPatchUnavailable
	}
	if err := s.checkRound(op, r); err != nil {
		return patchRecord{}, err
	}
	// Expose an unanswered successor only to an exact-round lookup or
	// B's separately approved read. The disk record still holds the prior
	// answer. Only a matching read may commit the successor and its claim.
	if r.Question.pendingContext() && s.round == r.Question.ContextRound && (op == "read" || op == "result" || op == "compare") {
		r.Question.Round = s.round
		r.RoundRead, r.Verdict, r.Text = false, "", ""
	}
	return r, nil
}

func (s patchScope) save(ctx context.Context, r patchRecord) error {
	if err := s.check(ctx); err != nil {
		return err
	}
	r.Digest = r.digest(s.answer)
	now := time.Now().UnixMilli()
	if s.branch != r.Question.Branch || !r.valid(s.answer, now) || now >= r.Question.Expires || r.Question.Workspace != s.workspace {
		return errPatchUnavailable
	}
	if writeJSON(s.path(), r) != nil {
		return errPatchStore
	}
	return nil
}
