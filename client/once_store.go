package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Store only approved plaintext, timestamps and digests. An empty reviewer
// means unclaimed. The explicit unbound marker requires a code and the same
// absence of a host session on later calls. Never downgrade a bound role.
type onceRecord struct {
	Created  int64  `json:"created"`
	Owner    string `json:"owner"`
	Question string `json:"question"`
	Reviewer string `json:"reviewer,omitempty"`
	Answer   string `json:"answer,omitempty"`
	Digest   string `json:"digest,omitempty"`
}

func (r onceRecord) digest(answer string) string {
	r.Digest = ""
	data, _ := json.Marshal(r)
	return hash(append([]byte("PeerFinch once record v1\n"+answer+"\n"), data...))
}

func (r onceRecord) valid(answer string, now int64) bool {
	actor := func(id string) bool { return id == patchUnbound || validHash.MatchString(id) }
	return r.Created > 0 && r.Created <= now && r.Digest == r.digest(answer) &&
		actor(r.Owner) && validOnceText(r.Question) &&
		(r.Reviewer == "" || actor(r.Reviewer) && (r.Reviewer == patchUnbound || r.Reviewer != r.Owner)) &&
		(r.Answer == "" || r.Reviewer != "" && validOnceText(r.Answer))
}

func (r onceRecord) permits(op, actor string) bool {
	switch op {
	case "read":
		return (actor == patchUnbound || actor != r.Owner) && (r.Reviewer == "" || r.Reviewer == actor)
	case "reply":
		return r.Reviewer != "" && r.Reviewer == actor
	case "result", "forget":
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

func (q onceRequest) recordPath() string {
	return filepath.Join(q.dir, hash([]byte("PeerFinch once path v1\n"+q.answer))+".json")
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
	want := onceRecord{Created: result.ExpiresAt - patchTTL, Owner: q.actor, Question: q.text}
	want.Digest = want.digest(q.answer)
	path := q.recordPath()
	var stored onceRecord
	return q.actor == onceActor() && exchangeRecord(path, handoffLimit, &stored) == nil &&
		stored == want && os.Remove(path) == nil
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
		r = onceRecord{Created: time.Now().UnixMilli(), Owner: q.actor, Question: q.text}
	} else if exchangeRecord(path, handoffLimit, &r) != nil || !r.valid(q.answer, time.Now().UnixMilli()) || !r.permits(q.op, q.actor) {
		return onceResult{}, errOnceLocal
	}
	if err := ctx.Err(); err != nil {
		return onceResult{}, err
	}
	expires := r.Created + patchTTL
	if q.op != "forget" && time.Now().UnixMilli() >= expires {
		return onceResult{}, errOnceLocal
	}
	if (q.op == "read" || q.op == "reply") && r.Answer != "" {
		return onceResult{}, errOnceDone
	}
	var result onceResult
	switch q.op {
	case "ask":
		result = onceResult{State: "waiting", Invitation: onceInvitation(q.lang, q.review), ResultCode: q.result, ExpiresAt: expires}
	case "read":
		result = onceResult{State: "question", Text: r.Question, AnswerCode: q.answer, ExpiresAt: expires}
		if r.Reviewer != "" {
			return result, nil
		}
		r.Reviewer = q.actor
	case "reply":
		r.Answer = q.text
		result.State = "answered"
	case "forget":
		if os.Remove(path) != nil {
			return onceResult{}, errOnceStore
		}
		return onceResult{State: "forgotten"}, nil
	case "result":
		// Keep the original deadline until run has rechecked access after
		// releasing the lock. A suspended process may resume after expiry.
		result = onceResult{State: "waiting", ExpiresAt: expires}
		if r.Answer != "" {
			result.State, result.Text = "answered", r.Answer
		} else if r.Reviewer != "" {
			result.State = "opened"
		}
		return result, nil
	default:
		return onceResult{}, errOnceInput
	}
	r.Digest = r.digest(q.answer)
	if writeJSON(path, r) != nil {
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
	}
	for {
		result, err := q.step(ctx)
		if err != nil {
			return onceResult{}, err
		}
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
		if left := time.Until(deadline); left <= 0 || result.State == "answered" {
			if q.op == "result" {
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
