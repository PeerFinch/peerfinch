package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	errOnceCleanup       = errors.New("cannot verify this cleanup choice. Preview cleanup again in the original asking chat and confirm a single unchanged item")
	errOnceCleanupInput  = errors.New("for once forget --here --approved supply one confirmed cleanup choice with created_at, expired and selection on stdin")
	errOnceCleanupOutput = errors.New("could not return the cleanup preview. No question was deleted")
)

// No text, role, handle or record filename is part of a cleanup choice.
// An ambiguous timestamp cannot be confirmed, even for expired questions.
type onceCleanupChoice struct {
	CreatedAt int64  `json:"created_at"`
	Expired   bool   `json:"expired"`
	Selection string `json:"selection,omitempty"`
	Ambiguous bool   `json:"ambiguous,omitempty"`
}

type onceCleanupPreview struct {
	State      string              `json:"state"`
	Choices    []onceCleanupChoice `json:"choices"`
	NextBefore int64               `json:"next_before,omitempty"`
}

const (
	onceCleanupLifetime = int64(5 * time.Minute / time.Millisecond)
	onceCleanupPageSize = 8
)

// Like a handoff snapshot, this is a consistency check, not authority.
// Bind the preview to this private store, version and full record, including
// both rounds. The original asking chat is checked independently under lock.
func (q onceRequest) cleanupChoice(r onceRecord, at int64) onceCleanupChoice {
	stamp := strconv.FormatInt(at, 10)
	snapshot := hash([]byte("PeerFinch once cleanup v1\n" + version + "\n" + stamp + "\n" + q.actor + "\n" + r.HereDigest + "\n" + q.dir))
	return onceCleanupChoice{CreatedAt: r.Created, Expired: r.Created <= at-patchTTL, Selection: stamp + "." + snapshot}
}

func (q onceRequest) cleanupCurrent(ctx context.Context) bool {
	dir, err := onceDir(false)
	return err == nil && dir == q.dir && ctx.Err() == nil && q.actor == onceActor()
}

func (q onceRequest) cleanupHere(ctx context.Context, in io.Reader, out io.Writer) error {
	dir, err := onceDir(false)
	if err != nil {
		return errOnceCleanup
	}
	q.dir = dir
	var confirmed *onceCleanupChoice
	if q.op == "forget-here" {
		const limit = 1024
		data, err := io.ReadAll(io.LimitReader(in, limit+1))
		confirmed = &onceCleanupChoice{}
		fields := strictInputFields(data, limit, confirmed)
		if err != nil || len(fields) != 3 || !fields.only("created_at", "expired", "selection") ||
			confirmed.CreatedAt <= 0 || confirmed.Selection == "" {
			return errOnceCleanupInput
		}
	}
	preview, err := q.cleanupLocked(ctx, confirmed)
	if err != nil {
		return err
	}
	// Never hold the lock while writing to the host. A failed deletion
	// receipt must not tell the caller to repeat an already committed write.
	var data []byte
	if confirmed != nil {
		data, err = json.Marshal(onceResult{State: "forgotten"})
	} else {
		data, err = json.Marshal(preview)
		if !q.cleanupCurrent(ctx) {
			return errOnceCleanup
		}
	}
	if err == nil {
		if n, err := writeOnceReceipt(out, append(data, '\n')); err == nil && n == len(data)+1 {
			return nil
		}
	}
	if confirmed != nil {
		return errOnceForgotten
	}
	return errOnceCleanupOutput
}

func (q onceRequest) cleanupLocked(ctx context.Context, confirmed *onceCleanupChoice) (*onceCleanupPreview, error) {
	unlock, err := q.lock(ctx)
	if err != nil {
		return nil, errOnceCleanup
	}
	defer unlock()
	index, err := q.hereIndex()
	if err != nil {
		return nil, errOnceCleanup
	}
	// Count before picking an item. A second entry at this timestamp,
	// even one whose file disappeared, makes the user's choice uncertain.
	counts := make(map[int64]int)
	for _, item := range index.Items {
		counts[item.CreatedAt]++
	}
	if confirmed != nil && counts[confirmed.CreatedAt] != 1 {
		return nil, errOnceCleanup
	}
	// Sort the private index in memory. Wall-clock adjustments can put an
	// older question at the end. Never open the next page to create a cursor.
	now := time.Now().UnixMilli()
	if q.cleanupBefore > now {
		return nil, errOnceCleanup
	}
	preview := &onceCleanupPreview{State: "cleanup", Choices: []onceCleanupChoice{}}
	if confirmed == nil {
		slices.SortFunc(index.Items, func(a, b onceHereItem) int { return cmp.Compare(a.CreatedAt, b.CreatedAt) })
	}
	for i := len(index.Items) - 1; i >= 0; i-- {
		item := index.Items[i]
		if item.CreatedAt > now || q.cleanupBefore != 0 && item.CreatedAt >= q.cleanupBefore {
			continue
		}
		if confirmed != nil && confirmed.CreatedAt != item.CreatedAt || counts[item.CreatedAt] == 0 {
			continue
		}
		if ctx.Err() != nil || q.actor != onceActor() {
			return nil, errOnceCleanup
		}
		if len(preview.Choices) == onceCleanupPageSize {
			preview.NextBefore = preview.Choices[onceCleanupPageSize-1].CreatedAt
			break
		}
		r, err := q.indexedQuestion(item, now)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, errOnceCleanup
		}
		if confirmed != nil {
			stamp, _, _ := strings.Cut(confirmed.Selection, ".")
			at, err := strconv.ParseInt(stamp, 10, 64)
			current := time.Now().UnixMilli()
			if err != nil || at < r.Created || at > current || current-at >= onceCleanupLifetime ||
				*confirmed != q.cleanupChoice(r, at) || confirmed.Expired != (r.Created <= current-patchTTL) || !q.cleanupCurrent(ctx) {
				return nil, errOnceCleanup
			}
			return nil, q.removeQuestion(r, item.ID)
		}
		choice := q.cleanupChoice(r, now)
		if counts[item.CreatedAt] > 1 {
			choice.Selection = ""
			choice.Ambiguous = true
			counts[item.CreatedAt] = 0
		}
		preview.Choices = append(preview.Choices, choice)
	}
	if confirmed != nil {
		return nil, errOnceCleanup
	}
	return preview, nil
}
