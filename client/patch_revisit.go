package main

import (
	"context"
	"errors"
	"time"
)

var (
	errPatchRevisit          = errors.New("cannot verify the prior staged selection. Check the project, original paths and expiry. Use an answered subagent review receipt in the original chat or a saved staged note. No invitation created")
	errPatchRevisitSelection = errors.New("each original path must still have a staged text change and be present in the index. For renamed or deleted files, confirm a new selection in a separate review. No invitation created")
)

func patchRevisitError(lang string, err error) error {
	if err == errPatchSelection {
		if lang == "zh" {
			return errors.New("未创建邀请。请核对原路径是否都还在暂存区并有文本改动。文件改名或删除后，请重新选择文件并单独发起复核。")
		}
		return errPatchRevisitSelection
	}
	if lang == "zh" && err == errPatchRevisit {
		return errors.New("未创建邀请。请核对原项目、全部所选路径和有效期。在原对话中可用已回答的子 Agent 复核回执，换对话后可用带暂存记录的项目笔记。")
	}
	return err
}

// Keep only what is needed to compare two reads across Git. Neither the old
// finding nor the contents of a project note supply the new question.
type patchRevisitSource struct {
	version, record, attachment string
}

// On success the caller holds one lock. A receipt requires the original
// asking chat. A project note has its own lifetime and needs no old receipt.
func (s patchScope) lockRevisit(ctx context.Context, in patchInput, noteDir string, final bool) (patchRevisitSource, func(), error) {
	if err := s.checkHere(ctx); err != nil {
		return patchRevisitSource{}, nil, err
	}
	selection := patchSelection(in.Files)
	if noteDir != "" {
		lock, err := handoffPatchReadLock(noteDir)
		if err != nil {
			return patchRevisitSource{}, nil, errPatchRevisit
		}
		rec, p, err := readHandoffPatchSelection(ctx, noteDir, in.NoteCode, selection, time.Now().UnixMilli())
		if err != nil || rec.Workspace != s.workspace {
			lock.Close()
			return patchRevisitSource{}, nil, errPatchRevisit
		}
		return patchRevisitSource{p.Version, rec.Digest, p.Digest}, func() { lock.Close() }, nil
	}

	unlock, err := acquirePatchLock(ctx, s.dir, false, final)
	if err != nil {
		return patchRevisitSource{}, nil, err
	}
	// Use a copy of the scope. The new worker never inherits this capability.
	s.helper = false
	s.answer = patchAnswerCode(patchReviewCode(in.ResultCode))
	r, err := s.load(ctx, "result")
	if err != nil || !r.Question.Helper || r.Verdict == "" || r.Question.Selection != selection {
		unlock()
		return patchRevisitSource{}, nil, errPatchRevisit
	}
	return patchRevisitSource{version: r.Question.Version, record: r.Digest}, unlock, nil
}

func (s *patchScope) revisit(ctx context.Context, in patchInput) (patchResult, error) {
	var noteDir string
	var err error
	if in.NoteCode != "" {
		noteDir, err = handoffDir(false)
		if err != nil || !patchOutsideCheckout(noteDir) {
			return patchResult{}, errPatchRevisit
		}
	} else {
		s.dir, err = patchDir(false)
		if err != nil {
			return patchResult{}, errPatchRevisit
		}
	}
	before, unlock, err := s.lockRevisit(ctx, in, noteDir, false)
	if err != nil {
		return patchResult{}, err
	}
	unlock()

	// Forget must stay available during Git. Never retry against a different
	// fix after a stale read, an intervening edit or a contended final lock.
	question := patchInput{Files: in.Files, Text: in.Text}
	version, err := question.questionVersion(ctx, false, before.version)
	if err != nil {
		return patchResult{}, err
	}
	current, unlock, err := s.lockRevisit(ctx, in, noteDir, true)
	if err != nil {
		return patchResult{}, err
	}
	defer unlock()
	if current != before {
		return patchResult{}, errPatchRevisit
	}
	if version == before.version {
		return patchResult{State: "unchanged"}, nil
	}
	if noteDir != "" {
		// Same order as handoff save. Hold the note lock through creation.
		return s.startQuestion(ctx, question, version)
	}
	// Already under the patch lock. Leave the source record untouched.
	return s.createQuestion(ctx, question, version)
}
