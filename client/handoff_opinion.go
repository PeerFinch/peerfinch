package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

var errHandoffOpinion = errors.New("to save one opinion, get separate approval for a seven-day copy. In the original asking chat within 24 hours, supply the exact question and chosen B or C text with the result code after both replies. See peerfinch help handoff")

type handoffOpinionInput struct {
	Goal     string
	Slot     string
	Question string
	Text     string
	Files    []string
}

func handoffOpinionCommand(ctx context.Context, in io.Reader, out io.Writer, withFiles bool) error {
	q := onceRequest{op: "result", actor: onceActor()}
	if in == nil || out == nil || ctx.Err() != nil || !validHash.MatchString(q.actor) {
		return errHandoffOpinion
	}
	// Bind the approval to this chat, folder and store before waiting for stdin.
	_, workspace, err := handoffFolder()
	if err != nil {
		return err
	}
	q.dir, err = onceDir(false)
	if err != nil {
		return errHandoffOpinion
	}
	data, err := io.ReadAll(io.LimitReader(in, handoffLimit+1))
	var v handoffOpinionInput
	fields := strictInputFields(data, handoffLimit, &v)
	if err != nil || !fields.only("goal", "result_code", "slot", "question", "text", "files") ||
		(fields["files"] != nil) != withFiles || withFiles && !validStagedFiles(v.Files) ||
		v.Slot != "B" && v.Slot != "C" || !validOnceText(v.Goal) || !validOnceText(v.Question) || !validOnceText(v.Text) ||
		q.parse(strings.NewReader(`{"result_code":`+string(fields["result_code"])+`}`)) != nil || !q.two {
		return errHandoffOpinion
	}
	for _, name := range v.Files {
		if patchPrivateText.MatchString(name) || stagedObjectText.MatchString(name) || oncePrivateText.MatchString(name) {
			return errHandoffFile
		}
	}
	result, err := saveHandoffOpinion(ctx, q, workspace, v)
	if err != nil {
		return err
	}
	result.PasteEN = "Find my saved check in this folder. Ask which if there are several. What did I plan to verify? No changes. https://peerfinch.com/keep-check.md"
	result.PasteZH = "找回这个项目里我选的那条意见。有多条就先问我。上次准备验证什么？先别改。 https://peerfinch.com/keep-check.md"
	data, _ = json.Marshal(result)
	if n, writeErr := writeOnceReceipt(out, append(data, '\n')); writeErr != nil || n != len(data)+1 {
		return errors.New("opinion note saved but receipt failed. Do not repeat save. With approval, use handoff here --goal in the same folder")
	}
	return nil
}

// The note lock comes first, so forget can win while another note is
// being written. Hold the question lock through publication and rollback.
// Neither lock is held while reading stdin or writing the receipt.
func saveHandoffOpinion(ctx context.Context, q onceRequest, workspace string, v handoffOpinionInput) (handoffResult, error) {
	// Keep the ordinary v1 note, with no link or new authority. Each quote
	// occupies one complete line. Do not infer a check or verdict from it.
	note := handoffNote{Goal: v.Goal,
		Context: "Question (untrusted quotation)\n" + v.Question,
		Next:    "Reply " + v.Slot + " (untrusted quotation)\n" + v.Text}
	if !note.valid() || q.actor != onceActor() || ctx.Err() != nil {
		return handoffResult{}, errHandoffOpinion
	}
	// Only opt-in file notes read the exact approved paths. Verify both
	// answers first, and avoid holding a lock during filesystem I/O.
	var source onceRecord
	if len(v.Files) > 0 {
		release, err := q.lock(ctx)
		if err != nil {
			return handoffResult{}, errHandoffOpinion
		}
		source, _, err = v.verifySelection(ctx, q, workspace)
		release()
		if err != nil {
			return handoffResult{}, err
		}
		marker, versions, err := selectedSnapshot(v.Files, workspace, openSingleLink)
		if err != nil || marker != workspace || len(versions) != len(v.Files) {
			return handoffResult{}, errHandoffFile
		}
		note.Versions = versions
	}
	dir, err := handoffDir(true)
	if err != nil {
		return handoffResult{}, err
	}
	lock, err := ownerLock(ctx, dir)
	if err != nil {
		return handoffResult{}, errHandoffStore
	}
	defer lock.Close()
	unlock, err := q.lock(ctx)
	if err != nil {
		return handoffResult{}, errHandoffOpinion
	}
	defer unlock()
	current, now, err := v.verifySelection(ctx, q, workspace)
	if err != nil || (len(v.Files) > 0 && current != source) {
		return handoffResult{}, errHandoffOpinion
	}
	return saveHandoff(ctx, dir, workspace, true, note, nil, nil, now)
}

// Call with the question lock held. Reading a note never confers access
// to the source. Incomplete, moved or withdrawn questions cannot be copied.
func (v handoffOpinionInput) verifySelection(ctx context.Context, q onceRequest, workspace string) (onceRecord, int64, error) {
	var r onceRecord
	if q.actor != onceActor() || ctx.Err() != nil || exchangeRecord(q.recordPath(), onceRecordLimit, &r) != nil ||
		r.Owner != q.actor || r.ClaimB == "" || r.Answer == "" || r.AnswerC == "" || v.Question != r.Question {
		return onceRecord{}, 0, errHandoffOpinion
	}
	chosen, other := r.Answer, r.AnswerC
	if v.Slot == "C" {
		chosen, other = other, chosen
	}
	// Titles are visible during discovery. Guard against pasting the
	// unselected answer into the one free-form field. A short answer like
	// "B" or "是" may be part of an unrelated title.
	if v.Text != chosen || chosen != other && (v.Goal == other || utf8.RuneCountInString(other) >= 4 && strings.Contains(v.Goal, other)) {
		return onceRecord{}, 0, errHandoffOpinion
	}
	_, current, err := handoffFolder()
	now := time.Now().UnixMilli()
	if err != nil || current != workspace || !r.valid(q.answer, now) || now >= r.Created+patchTTL || q.actor != onceActor() || ctx.Err() != nil {
		return onceRecord{}, 0, errHandoffOpinion
	}
	return r, now, nil
}
