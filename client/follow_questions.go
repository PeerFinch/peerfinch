package main

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

// Only an explicit request to wait on a new question marks it. Never
// classify a note by punctuation, language, or whether anyone replied.
type followWaitedQuestion struct {
	Peer          string `json:"peer"`
	SentID        string `json:"sent_id"`
	SentAt        int64  `json:"sent_at"`
	State         string `json:"state"`
	LinkedReplies int    `json:"linked_reply_count"`
	LastReply     string `json:"latest_reply_id,omitempty"`
	LastReplyAt   int64  `json:"latest_reply_at,omitempty"`
}

const questionNotice = " The questions list covers only local sends with wait_for_reply from v0.33 onward, filtered by sent_at. Each row counts linked replies including files and older timestamps. Use questions_with_linked_reply for the number of questions with a reply, not the text-only linked_replies total. Zero counts may be omitted. A separate message may also answer. A receipt only confirms storage. Never resend on a miss."
const questionFolder = ".asked"

var errSaveQuestion = errors.New("could not record the question locally. Nothing queued")

// Keep the local lookup separate from the wire message and sent entry.
// An older receiver can rewrite that entry when it delivers the question.
func (p *Profile) questionStamp(e Entry) string {
	return hash([]byte("asked/v1/" + hash(p.card().Key) + "/" + e.PeerFingerprint + "/" + e.Digest))
}

func (p *Profile) recordQuestion(e Entry) (string, error) {
	dir := filepath.Join(p.path, questionFolder)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", errSaveQuestion
	}
	if exists, err := followDirExists(dir); err != nil || !exists {
		return "", errSaveQuestion
	}
	path := p.file(questionFolder, e.Message.ID)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return "", errSaveQuestion
	}
	if err := writeJSON(path, p.questionStamp(e)); err != nil {
		return "", errSaveQuestion
	}
	return path, nil
}

// When the clock moves back, an earlier receipt may answer a question
// inside the requested window. Keep only references until we know which
// original questions qualify. Never decode unrelated old attachments.
type earlierQuestionReply struct {
	mailRow
	digest string
}

type questionReplies struct {
	followLinkCount
	earlier []earlierQuestionReply
}

type questionIndex map[followLinkKey]questionReplies

func (q questionIndex) observe(e Entry, earlier bool) {
	m := e.Message
	if q == nil || m.ReplyTo == "" || m.Check != nil || m.NamedReview || e.Foreground || e.Handoff != nil {
		return
	}
	k := followLinkKey{m.From, m.ReplyTo}
	count := q[k]
	row := e.mailRow("inbox")
	if earlier {
		count.earlier = append(count.earlier, earlierQuestionReply{row, e.Digest})
	} else {
		count.add(row)
	}
	q[k] = count
}

// The sender publishes the marker before sent/. Look it up only after
// verifying that exact send, so a concurrent send cannot miss its marker.
func (p *Profile) addQuestion(ctx context.Context, q questionIndex, reader *verifiedMailReader, v *followResult, e Entry, state string) error {
	m := e.Message
	path := p.file(questionFolder, m.ID)
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	expected := p.questionStamp(e)
	// JSON string with quotes. The stamp is lowercase hex.
	if err != nil || !st.Mode().IsRegular() || !privateAccountDir(st) || st.Size() != int64(len(expected)+2) {
		return errFollowData
	}
	var stamp string
	if readJSON(path, &stamp) != nil || stamp != expected || !p.followPlain(e, false) || !p.ordinaryFollowText(e) {
		return errFollowData
	}
	r := followWaitedQuestion{Peer: m.To, SentID: m.ID, SentAt: m.Created, State: state}
	if e.canHaveFollowReplies(state) {
		answers := q[followLinkKey{m.To, m.ID}]
		for _, candidate := range answers.earlier {
			if err := ctx.Err(); err != nil {
				return err
			}
			answer, ok := reader.loadRow(p, candidate.mailRow)
			if !ok || answer.Digest != candidate.digest || answer.Message.ReplyTo != m.ID ||
				!p.directPair(answer, "inbox", candidate.id, m.To, e.PeerFingerprint) || answer.Foreground || answer.Handoff != nil ||
				answer.Message.Check != nil || answer.Message.NamedReview {
				return errFollowData
			}
			answers.add(candidate.mailRow)
		}
		r.LinkedReplies, r.LastReply, r.LastReplyAt = answers.count, answers.last.id, answers.last.when
	}
	v.Questions = append(v.Questions, r)
	return nil
}

func (v *followResult) summarizeQuestions() {
	v.Source += questionNotice
	slices.SortFunc(v.Questions, func(a, b followWaitedQuestion) int {
		return cmp.Or(cmp.Compare(b.SentAt, a.SentAt), cmp.Compare(a.Peer, b.Peer), cmp.Compare(a.SentID, b.SentID))
	})
	v.Totals.Questions = len(v.Questions)
	for _, q := range v.Questions {
		if q.LinkedReplies > 0 {
			v.Totals.QuestionsWithReply++
		} else if q.State == "delivered" {
			v.Totals.NoLinkedReply++
		}
	}
}
