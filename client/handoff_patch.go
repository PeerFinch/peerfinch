package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Use the same optional attachment slot as mail links. Older clients can
// still open the ordinary summary and delete both files. They cannot use a
// staged marker as a mail link or mistake it for a working-file hash.
const handoffPatchGuide = "https://peerfinch.com/patch-tomorrow.md"

var errHandoffPatch = errors.New("save from the original asking chat with a verified answer and the same staged selection. For a recheck include the matching round. Check the saved selection in the original project folder. Use handoff save --here --patch or handoff check CODE --patch with fresh approval")

type handoffPatchRequest struct {
	Files      []string
	ResultCode string
	Round      uint32
}

func validHandoffPatchFields(fields historyFields, round uint32) bool {
	if _, present := fields["round"]; present {
		return round >= 2 && len(fields) == 6 && fields.only("goal", "context", "next", "files", "result_code", "round")
	}
	return len(fields) == 5 && fields.only("goal", "context", "next", "files", "result_code")
}

// Only the new summary and a snapshot survive independently. No link
// back to the 24-hour review, no verdict, no answer and no hunk.
type handoffPatchSnapshot struct {
	Files   []string `json:"patch_files"`
	Version string   `json:"staged_version"`
	Digest  string   `json:"digest"`
}

func (p handoffPatchSnapshot) digest(code string, rec handoffRecord) string {
	rec.Reports = nil
	p.Digest = ""
	raw, _ := json.Marshal(p)
	return hash(append([]byte("PeerFinch staged handoff v1\n"+rec.digest(code)+"\n"), raw...))
}

func validPatchSummary(n handoffNote, files []string) bool {
	if len(n.Versions) != 0 || !n.valid() || !validStagedFiles(files) {
		return false
	}
	for _, name := range files {
		if patchPrivateText.MatchString(name) {
			return false
		}
	}
	return validPatchText(n.Goal, files) && validPatchText(n.Context, files) && validPatchText(n.Next, files)
}

func saveHandoffPatch(ctx context.Context, dir, code string, rec handoffRecord, req handoffPatchRequest) error {
	if !rec.Here || !validPatchSummary(rec.Note, req.Files) || !validPatchCode(req.ResultCode, "PFR-") {
		return errHandoffPatch
	}
	patches, err := patchDir(false)
	if err != nil {
		return errHandoffPatch
	}
	s := patchScope{actor: patchActor(), workspace: rec.Workspace, dir: patches, answer: patchAnswerCode(patchReviewCode(req.ResultCode)), round: req.Round}
	selection := patchSelection(req.Files)
	var previous patchRecord
	for range patchCaptureAttempts {
		r, err := s.selectRecord(ctx, "result", selection, 0)
		if err != nil || r.Verdict == "" || r.Question.Selection != selection || previous.Question.Created != 0 && previous != r {
			return errHandoffPatch
		}
		if err := captureHandoffPatch(ctx, dir, code, rec, req, s, r); err != errPatchSnapshot {
			return err
		}
		previous = r
	}
	return errHandoffPatch
}

func captureHandoffPatch(ctx context.Context, dir, code string, rec handoffRecord, req handoffPatchRequest, s patchScope, r patchRecord) error {
	if ctx.Err() != nil {
		return errHandoffPatch
	}
	// Do not grant the new chat the old chat's read capability. Compare
	// the selected index entries now, not the files on disk or a PIN.
	changes, err := patchChanges(ctx, req.Files)
	if err != nil || stagedVersion(changes) != r.Question.Version {
		return errHandoffPatch
	}
	// A concurrent owner may have forgotten the review during Git reads.
	// This lock comes after the note lock. No patch operation takes the
	// note lock. Neither lock is held while reading stdin.
	unlock, err := patchSnapshotLock(ctx, s.dir, false)
	if err == errPatchSnapshot {
		return err
	}
	if err != nil {
		return errHandoffPatch
	}
	defer unlock()
	if current, err := s.load(ctx, "result"); err != nil || current != r || ctx.Err() != nil {
		return errHandoffPatch
	}
	snapshot := handoffPatchSnapshot{Files: req.Files, Version: r.Question.Version}
	snapshot.Digest = snapshot.digest(code, rec)
	if writeJSON(handoffReplyPath(dir, code), snapshot) != nil {
		return errHandoffStore
	}
	return nil
}

func loadHandoffPatch(dir, code string, rec handoffRecord) (handoffPatchSnapshot, bool) {
	var p handoffPatchSnapshot
	if !rec.Here || laterLoad(handoffReplyPath(dir, code), handoffLimit, &p) != nil ||
		!validHash.MatchString(p.Version) || !validPatchSummary(rec.Note, p.Files) || p.Digest != p.digest(code, rec) {
		return handoffPatchSnapshot{}, false
	}
	return p, true
}

func checkHandoffPatch(ctx context.Context, dir, code string, names []string, now int64) (handoffResult, error) {
	rec, err := readHandoff(dir, code, now)
	if err != nil || now >= rec.Expires || !rec.Here || !validStagedFiles(names) {
		return handoffResult{}, errHandoffPatch
	}
	p, ok := loadHandoffPatch(dir, code, rec)
	if !ok || patchSelection(p.Files) != patchSelection(names) {
		return handoffResult{}, errHandoffPatch
	}
	here := func() bool {
		_, marker, err := handoffFolder()
		return err == nil && marker == rec.Workspace && ctx.Err() == nil && time.Now().UnixMilli() < rec.Expires
	}
	if !here() {
		return handoffResult{}, errHandoffPatch
	}
	changes, readErr := patchChanges(ctx, names)
	if !here() || readErr != nil && readErr != errStagedChanged && readErr != errStagedFiles {
		return handoffResult{}, errHandoffPatch
	}
	if current, err := readHandoff(dir, code, time.Now().UnixMilli()); err != nil || current.Digest != rec.Digest {
		return handoffResult{}, errHandoffPatch
	}
	if current, ok := loadHandoffPatch(dir, code, rec); !ok || current.Digest != p.Digest || !here() {
		return handoffResult{}, errHandoffPatch
	}
	if readErr != nil || stagedVersion(changes) != p.Version {
		return handoffResult{State: "changed", Notice: "The selected staged changes no longer match or cannot all be verified. Treat the note as historical. Ask before starting a new review."}, nil
	}
	return handoffResult{State: "same_staged_changes", Notice: "Only these selected staged changes matched. The working files, other paths and tests were not checked. This is not a review verdict."}, nil
}
