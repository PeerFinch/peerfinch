package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

var (
	errOnceHereChat   = errors.New("local lookup requires the original asking chat with one identifiable host session")
	errOnceHereInput  = errors.New("use once here [--follow-up|--two] [--with-question] --approved with a question keyword or exact created_at in Unix milliseconds on stdin")
	errOnceHere       = errors.New("cannot verify a saved question here. Check the original asking chat, prior lookup consent and 24-hour limit. Use words from the selected round's question")
	errOnceHereOutput = errors.New("could not return the read-only lookup. Check once here again with the same approved search")
)

func hereInvitation(lang, invite string) string {
	if lang == "zh" {
		return "双方都需要支持 once here 的 PeerFinch v0.47+。原提问对话可在 24 小时内在本机找回问答。" + invite
	}
	return "Both chats need PeerFinch v0.47+ with once here. The original asking chat can look up this exchange locally for 24 hours. " + invite
}

type onceHereQuery struct {
	Keyword   string `json:"keyword"`
	CreatedAt int64  `json:"created_at"`
}

// created_at always identifies the original ask, including on round two.
// Neither time nor text is a credential. Never guess between matches.
type onceHereChoice struct {
	CreatedAt int64 `json:"created_at"`
}

const onceHereChoices = 8

// Deliberately has no fields capable of returning a role or an invitation.
type onceHereResult struct {
	Opinions      *onceTwoOpinions `json:"opinions,omitempty"`
	State         string           `json:"state"`
	Round         int              `json:"round,omitempty"`
	CreatedAt     int64            `json:"created_at,omitempty"`
	Text          string           `json:"text,omitempty"`
	Question      string           `json:"question,omitempty"`
	FollowUpState string           `json:"follow_up_state,omitempty"`
	Choices       []onceHereChoice `json:"choices,omitempty"`
	More          bool             `json:"more,omitempty"`
}

func (q onceRequest) readHere(ctx context.Context, in io.Reader, out io.Writer) error {
	// Reading stdin can block. Do not switch the private store or the
	// approved chat between accepting the command and starting the lookup.
	origin, pathErr := defaultPath()
	const limit = 6*patchTextLimit + 1024
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	var query onceHereQuery
	fields := strictInputFields(data, limit, &query)
	if err != nil || len(fields) == 0 || !fields.only("keyword", "created_at") ||
		fields["created_at"] != nil && query.CreatedAt <= 0 ||
		fields["keyword"] != nil && (!validOnceText(query.Keyword) || strings.TrimSpace(query.Keyword) != query.Keyword ||
			strings.IndexFunc(query.Keyword, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) < 0) {
		return errOnceHereInput
	}
	query.Keyword = strings.ToLower(query.Keyword)
	current, err := defaultPath()
	if pathErr != nil || err != nil || current != origin || ctx.Err() != nil || q.actor != onceActor() {
		return errOnceHere
	}
	q.dir, err = onceDir(false)
	if err != nil {
		return errOnceHere
	}
	result, expires, err := q.lookupHere(ctx, query)
	if err != nil {
		return err
	}
	data, err = json.Marshal(result)
	if err != nil {
		return errOnceHereOutput
	}
	dir, err := onceDir(false)
	if err != nil || dir != q.dir || ctx.Err() != nil || q.actor != onceActor() || time.Now().UnixMilli() >= expires {
		return errOnceHere
	}
	if n, err := writeOnceReceipt(out, append(data, '\n')); err != nil || n != len(data)+1 {
		return errOnceHereOutput
	}
	return nil
}

func (q onceRequest) lookupHere(ctx context.Context, query onceHereQuery) (onceHereResult, int64, error) {
	unlock, err := q.lock(ctx)
	if err != nil {
		return onceHereResult{}, 0, errOnceHere
	}
	defer unlock()
	index, err := q.hereIndex()
	if err != nil {
		return onceHereResult{}, 0, errOnceHere
	}
	now := time.Now().UnixMilli()
	expires := now + patchTTL
	var first onceRecord
	var choices []onceHereChoice
	for i := len(index.Items) - 1; i >= 0; i-- {
		if ctx.Err() != nil || q.actor != onceActor() {
			return onceHereResult{}, 0, errOnceHere
		}
		item := index.Items[i]
		if item.CreatedAt <= now-patchTTL || item.CreatedAt > now || query.CreatedAt != 0 && query.CreatedAt != item.CreatedAt {
			continue
		}
		r, err := q.indexedQuestion(item, now)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return onceHereResult{}, 0, errOnceHere
		}
		question := r.Question
		if q.followUp {
			question = r.FollowQuestion
		}
		if question == "" || !strings.Contains(strings.ToLower(question), query.Keyword) {
			continue
		}
		expires = min(expires, r.Created+patchTTL)
		if len(choices) == onceHereChoices {
			return onceHereResult{State: "ambiguous", Choices: choices, More: true}, expires, nil
		}
		if len(choices) == 0 {
			first = r
		}
		choices = append(choices, onceHereChoice{CreatedAt: r.Created})
	}
	if len(choices) == 0 {
		return onceHereResult{}, 0, errOnceHere
	}
	if len(choices) > 1 {
		return onceHereResult{State: "ambiguous", Choices: choices}, expires, nil
	}
	if q.two {
		view := q.twoResult(first, expires)
		return onceHereResult{CreatedAt: first.Created, Question: view.Question, State: view.State, Opinions: view.Opinions}, expires, nil
	}
	result := onceHereResult{CreatedAt: first.Created, Round: 1, Text: first.Answer,
		State: onceAnswerState(first.Answer, first.Reviewer != "")}
	if q.withQuestion {
		result.Question = first.Question
	}
	if q.followUp {
		result.Round = 2
		result.Text = first.FollowAnswer
		result.State = onceAnswerState(first.FollowAnswer, first.FollowRead)
		if q.withQuestion {
			result.Question = first.FollowQuestion
		}
	} else if first.FollowQuestion != "" {
		result.FollowUpState = onceAnswerState(first.FollowAnswer, first.FollowRead)
	}
	return result, expires, nil
}

// Called under the once lock, with a validated entry from this actor's index.
// Callers must enforce their own lifetime rules before returning any data.
func (q onceRequest) indexedQuestion(item onceHereItem, now int64) (onceRecord, error) {
	var r onceRecord
	if err := exchangeRecord(filepath.Join(q.dir, item.ID+".json"), onceRecordLimit, &r); err != nil {
		return onceRecord{}, err
	}
	if !r.KeepHere || q.two != (r.ClaimB != "") || r.Owner != q.actor || r.Created != item.CreatedAt ||
		!validHash.MatchString(r.Digest) || r.HereDigest != r.hereDigest(item.ID) || !r.validContent(now) {
		return onceRecord{}, errOnceHere
	}
	return r, nil
}
