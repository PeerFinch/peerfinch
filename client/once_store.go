package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Four approved lines may each expand sixfold in JSON (e.g. '&').
const onceRecordLimit = 4*6*patchTextLimit + 2048

// Store only approved plaintext, timestamps and digests. An empty reviewer
// means unclaimed. The explicit unbound marker requires a code and the same
// absence of a host session on later calls. Never downgrade a bound role.
type onceRecord struct {
	Created  int64  `json:"created"`
	Owner    string `json:"owner"`
	Question string `json:"question"`
	Reviewer string `json:"reviewer,omitempty"`
	Answer   string `json:"answer,omitempty"`
	// In two-reviewer mode Reviewer and Answer belong to B. Optional
	// fields keep ordinary and follow-up records byte-for-byte compatible.
	// Omitted for all existing invitations. A helper must use the
	// role assigned in its native task, even if handed a valid other code.
	Helpers   bool   `json:"helpers,omitempty"`
	ClaimB    string `json:"claim_b,omitempty"`
	ClaimC    string `json:"claim_c,omitempty"`
	ReviewerC string `json:"reviewer_c,omitempty"`
	AnswerC   string `json:"answer_c,omitempty"`
	// Omit the entire extension for original one-question records, including
	// when calculating their original digest. Old readers reject new fields.
	Pair           bool   `json:"pair,omitempty"`
	Waited         bool   `json:"waited,omitempty"`
	FollowAt       int64  `json:"follow_at,omitempty"`
	FollowQuestion string `json:"follow_question,omitempty"`
	FollowRead     bool   `json:"follow_read,omitempty"`
	FollowAnswer   string `json:"follow_answer,omitempty"`
	// Bind opt-in to the ordinary role-checked digest. Old readers reject
	// these records. Keep ordinary questions byte-for-byte compatible.
	KeepHere   bool   `json:"keep_here,omitempty"`
	HereDigest string `json:"here_digest,omitempty"`
	Digest     string `json:"digest,omitempty"`
}

func (r onceRecord) digest(answer string) string {
	r.Digest, r.HereDigest = "", ""
	data, _ := json.Marshal(r)
	return hash(append([]byte("PeerFinch once record v1\n"+answer+"\n"), data...))
}

func (r onceRecord) valid(answer string, now int64) bool {
	if r.Digest != r.digest(answer) || !r.validContent(now) {
		return false
	}
	if r.KeepHere {
		return r.HereDigest == r.hereDigest(onceRecordID(answer))
	}
	return r.HereDigest == ""
}

func (r onceRecord) validContent(now int64) bool {
	actor := func(id string) bool { return id == patchUnbound || validHash.MatchString(id) }
	return r.Created > 0 && r.Created <= now && (!r.KeepHere || r.Owner != patchUnbound) &&
		actor(r.Owner) && validOnceText(r.Question) &&
		(r.Reviewer == "" || actor(r.Reviewer) && (r.Reviewer == patchUnbound || r.Reviewer != r.Owner)) &&
		(r.Answer == "" || r.Reviewer != "" && validOnceText(r.Answer)) && r.validPair(now) && r.validTwo()
}

func (r onceRecord) permits(op, actor string) bool {
	switch op {
	case "read":
		if r.Pair && actor == patchUnbound {
			return false
		}
		return (actor == patchUnbound || actor != r.Owner) && (r.Reviewer == "" || r.Reviewer == actor)
	case "reply", "next":
		return r.Reviewer != "" && r.Reviewer == actor
	case "result", "follow", "forget":
		return r.Owner == actor
	}
	return false
}

func onceDir(create bool) (string, error) {
	path, err := defaultPath()
	if err != nil {
		return "", errOnceStore
	}
	root := filepath.Dir(path)
	dir := filepath.Join(root, "once-v1")
	for _, d := range []string{root, dir} {
		if create && os.MkdirAll(d, 0700) != nil {
			return "", errOnceStore
		}
		if ok, err := followDirExists(d); err != nil || !ok {
			return "", errOnceStore
		}
	}
	physical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", errOnceStore
	}
	return physical, nil
}

// Only ask creates a directory or lock. Recheck the private directory on
// each attempt, including after contention or a foreground wait.
func (q onceRequest) lock(ctx context.Context) (func(), error) {
	path := filepath.Join(q.dir, ".lock")
	flags := os.O_RDONLY
	if q.op == "ask" {
		flags = os.O_CREATE | os.O_RDWR
	}
	valid := func(s os.FileInfo) bool { return s.Mode().IsRegular() && s.Size() == 0 && privateAccountDir(s) }
	unlock, err := waitWriteLock(ctx, func() (func(), error) {
		if dir, err := onceDir(false); err != nil || dir != q.dir {
			return nil, errOnceStore
		}
		if s, err := os.Lstat(path); !os.IsNotExist(err) && (err != nil || !valid(s)) {
			return nil, errOnceStore
		}
		f, err := os.OpenFile(path, flags, 0600)
		if err != nil {
			return nil, errOnceStore
		}
		if err := lockEndpoint(f); err != nil {
			f.Close()
			return nil, err
		}
		current, err := os.Lstat(path)
		opened, statErr := f.Stat()
		if err != nil || statErr != nil || !valid(current) || !os.SameFile(current, opened) {
			f.Close()
			return nil, errOnceStore
		}
		return func() { f.Close() }, nil
	})
	if err != nil {
		// The CLI treats plain context cancellation as a clean listener
		// shutdown. A waiting writer has no receipt and must fail.
		if err == errWriteCanceled && q.op != "result" {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errOnceStore
	}
	return unlock, nil
}

func onceRecordID(answer string) string {
	return hash([]byte("PeerFinch once path v1\n" + answer))
}

func (q onceRequest) recordPath() string {
	return filepath.Join(q.dir, onceRecordID(q.answer)+".json")
}

func (r *onceRecord) seal(answer string) {
	r.Digest = r.digest(answer)
	if r.KeepHere {
		r.HereDigest = r.hereDigest(onceRecordID(answer))
	}
}

// Output runs without the store lock. Only remove the exact, still unclaimed
// record we just created. Never recreate a missing lock or follow a new home.
func (q onceRequest) removeUnclaimed(result onceResult) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	q.op = "forget"
	unlock, err := q.lock(ctx)
	if err != nil {
		return false
	}
	defer unlock()
	want := q.newRecord(result.ExpiresAt - patchTTL)
	want.seal(q.answer)
	path := q.recordPath()
	var stored onceRecord
	return q.actor == onceActor() && exchangeRecord(path, onceRecordLimit, &stored) == nil &&
		stored == want && q.removeQuestion(stored, onceRecordID(q.answer)) == nil
}

func (q onceRequest) removeQuestion(r onceRecord, id string) error {
	if !validHash.MatchString(id) || os.Remove(filepath.Join(q.dir, id+".json")) != nil {
		return errOnceStore
	}
	// The adjacent session digests cannot be used without the question.
	if r.ClaimB == "" {
		path := filepath.Join(q.dir, id+".sessions")
		if s, err := os.Lstat(path); err == nil && s.Mode().IsRegular() {
			_ = os.Remove(path)
		}
	}
	// A damaged index must never prevent deletion. A stale pointer alone
	// has no text and can never return a question.
	if r.KeepHere {
		_ = q.updateHereIndex(onceHereItem{ID: id, CreatedAt: r.Created}, false)
	}
	return nil
}

func onceAnswerState(answer string, opened bool) string {
	if answer != "" {
		return "answered"
	}
	if opened {
		return "opened"
	}
	return "waiting"
}

func (q onceRequest) step(ctx context.Context) (onceResult, error) {
	unlock, err := q.lock(ctx)
	if err != nil {
		return onceResult{}, err
	}
	defer unlock()
	if q.actor != onceActor() {
		return onceResult{}, errOnceLocal
	}
	path := q.recordPath()
	var r onceRecord
	if q.op == "ask" {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return onceResult{}, errOnceStore
		}
		r = q.newRecord(time.Now().UnixMilli())
	} else if exchangeRecord(path, onceRecordLimit, &r) != nil || !r.valid(q.answer, time.Now().UnixMilli()) ||
		q.two != (r.ClaimB != "") || (!q.two && !r.permits(q.op, q.actor)) {
		return onceResult{}, errOnceLocal
	}
	if (q.op == "read" || q.op == "next") && q.followUp != r.Pair {
		return onceResult{}, errOnceLocal
	}
	if err := ctx.Err(); err != nil {
		return onceResult{}, err
	}
	expires := r.Created + patchTTL
	if q.op != "forget" && time.Now().UnixMilli() >= expires {
		return onceResult{}, errOnceLocal
	}
	if q.two {
		return q.stepTwo(r, expires)
	}
	if (q.op == "read" || q.op == "reply" && q.followCode == "") && r.Answer != "" {
		// A returning reviewer may repeat read instead of next. Give the
		// same hint before and after a follow-up, without opening one.
		if q.op == "read" && r.Pair {
			return onceResult{}, errOnceFirstDone
		}
		return onceResult{}, errOnceDone
	}
	before := r
	var result onceResult
	switch q.op {
	case "ask":
		invite := onceInvitation(q.lang, q.review)
		if r.Pair {
			invite = oncePairInvitation(q.lang, q.review)
		}
		if r.KeepHere {
			invite = hereInvitation(q.lang, invite)
		}
		result = onceResult{State: "waiting", Invitation: invite, ResultCode: q.result, ExpiresAt: expires}
	case "read":
		result = onceResult{State: "question", Text: r.Question, AnswerCode: q.answer, ExpiresAt: expires}
		r.Reviewer = q.actor
	case "reply":
		if q.followCode != "" {
			if !r.FollowRead || q.followCode != r.secondReceipt(q.answer) {
				return onceResult{}, errOnceLocal
			}
			if r.FollowAnswer != "" {
				return onceResult{}, errOnceFollowDone
			}
			r.FollowAnswer = q.text
		} else {
			r.Answer = q.text
		}
		result.State = "answered"
	case "follow", "next":
		if !r.Pair || r.Answer == "" {
			return onceResult{}, errOncePair
		}
		result, err = q.advance(&r, expires)
		if err != nil {
			return onceResult{}, err
		}
	case "forget":
		if q.removeQuestion(r, onceRecordID(q.answer)) != nil {
			return onceResult{}, errOnceStore
		}
		return onceResult{State: "forgotten"}, nil
	case "result":
		// Keep the original deadline until run has rechecked access after
		// releasing the lock. A suspended process may resume after expiry.
		question, answer, opened := r.Question, r.Answer, r.Reviewer != ""
		if q.followUp {
			if r.FollowQuestion == "" {
				return onceResult{}, errOncePair
			}
			question, answer, opened = r.FollowQuestion, r.FollowAnswer, r.FollowRead
		}
		result = onceResult{State: onceAnswerState(answer, opened), Text: answer, ExpiresAt: expires}
		if q.withQuestion {
			result.Question = question
		}
		// A resumed chat may have only the original receipt. Keep the first
		// answer stable and label its round. A second answer still takes an
		// explicit --follow-up read. Ordinary invitations keep their exact shape.
		if r.Pair {
			if q.followUp {
				result.Round = 2
			} else {
				result.Round = 1
				if r.FollowQuestion != "" {
					result.FollowUpState = onceAnswerState(r.FollowAnswer, r.FollowRead)
				}
			}
		}
		return result, nil
	default:
		return onceResult{}, errOnceInput
	}
	if q.op != "ask" && r == before {
		return result, nil
	}
	saved, err := q.commitOnce(r, result)
	if err == nil {
		q.updateChats(before, r)
	}
	return saved, err
}

// The opt-in lookup and the question must agree even on an interrupted
// write. Both the single and two-reviewer flows hold this question lock.
func (q onceRequest) commitOnce(r onceRecord, result onceResult) (onceResult, error) {
	r.seal(q.answer)
	item := onceHereItem{ID: onceRecordID(q.answer), CreatedAt: r.Created}
	if q.op == "ask" && r.KeepHere {
		if err := q.updateHereIndex(item, true); err != nil {
			return onceResult{}, err
		}
	}
	if writeJSON(q.recordPath(), r) != nil {
		if q.op == "ask" && r.KeepHere {
			_ = q.updateHereIndex(item, false)
		}
		return onceResult{}, errOnceStore
	}
	return result, nil
}

// Poll just this question, releasing the lock between attempts. At the
// deadline take one last bounded read, never return a cached status.
func (q onceRequest) run(ctx context.Context, wait time.Duration) (onceResult, error) {
	deadline := time.Now().Add(wait)
	if wait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline.Add(50*time.Millisecond))
		defer cancel()
		if q.op == "next" {
			q.startWait, q.nextUntil = true, deadline
		}
	}
	for {
		result, err := q.step(ctx)
		if err != nil {
			return onceResult{}, err
		}
		q.startWait = false
		if err := ctx.Err(); err != nil {
			if q.op != "result" {
				return onceResult{}, q.lostReceipt(result, false)
			}
			return onceResult{}, err
		}
		if q.actor != onceActor() {
			return onceResult{}, errOnceLocal
		}
		if result.ExpiresAt != 0 && time.Now().UnixMilli() >= result.ExpiresAt {
			if q.op == "ask" {
				return onceResult{}, q.lostReceipt(result, false)
			}
			return onceResult{}, errOnceLocal
		}
		if left := time.Until(deadline); left <= 0 || result.State == "answered" || result.State == "question" {
			if q.op == "result" || q.op == "next" && result.State == "waiting" {
				result.ExpiresAt = 0
			}
			return result, nil
		}
		select {
		case <-ctx.Done():
			return onceResult{}, ctx.Err()
		case <-time.After(min(200*time.Millisecond, time.Until(deadline))):
		}
	}
}
