package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
	// When both locks are needed, always take the note lock first.
	// Neither lock is held while reading stdin.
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
	return checkHandoffPatchSelection(ctx, dir, code, names, now, false)
}

func checkHandoffPatchWorking(ctx context.Context, dir, code string, names []string, now int64) (handoffResult, error) {
	return checkHandoffPatchSelection(ctx, dir, code, names, now, true)
}

// Use the same lock as save, report and forget. Never create it or
// wait out a writer with a possibly stale Git or working snapshot.
func handoffPatchReadLock(dir string) (*os.File, error) {
	const name = ".members.lock"
	if current, err := handoffDir(false); err != nil || current != dir {
		return nil, errHandoffStore
	}
	profile := Profile{path: dir}
	f, err := profile.openProfileLock(name, os.O_RDONLY)
	if err != nil {
		return nil, errHandoffStore
	}
	info, pathErr := os.Lstat(filepath.Join(dir, name))
	opened, statErr := f.Stat()
	if pathErr != nil || statErr != nil || !info.Mode().IsRegular() || !privateAccountDir(info) || !os.SameFile(info, opened) {
		f.Close()
		return nil, errHandoffStore
	}
	return f, nil
}

// Caller holds the handoff lock. Both checking and revisiting use the same
// folder, lifetime and exact selection rules, independent of the old review.
func readHandoffPatchSelection(ctx context.Context, dir, code, selection string, at int64) (handoffRecord, handoffPatchSnapshot, error) {
	rec, err := readHandoff(dir, code, at)
	if err != nil || at >= rec.Expires || !rec.Here {
		return handoffRecord{}, handoffPatchSnapshot{}, errHandoffPatch
	}
	p, ok := loadHandoffPatch(dir, code, rec)
	if !ok || patchSelection(p.Files) != selection {
		return handoffRecord{}, handoffPatchSnapshot{}, errHandoffPatch
	}
	_, marker, err := handoffFolder()
	if err != nil || marker != rec.Workspace || ctx.Err() != nil || time.Now().UnixMilli() >= rec.Expires {
		return handoffRecord{}, handoffPatchSnapshot{}, errHandoffPatch
	}
	return rec, p, nil
}

func checkHandoffPatchSelection(ctx context.Context, dir, code string, names []string, now int64, working bool) (handoffResult, error) {
	if !validStagedFiles(names) {
		return handoffResult{}, errHandoffPatch
	}
	selection := patchSelection(names)
	read := func(at int64) (handoffRecord, handoffPatchSnapshot, error) {
		// The original staged-only command already holds ownerLock.
		if working {
			lock, err := handoffPatchReadLock(dir)
			if err != nil {
				return handoffRecord{}, handoffPatchSnapshot{}, err
			}
			defer lock.Close()
		}
		return readHandoffPatchSelection(ctx, dir, code, selection, at)
	}
	rec, p, err := read(now)
	if err != nil {
		return handoffResult{}, err
	}
	// Recheck both records after Git and disk reads. A replacement can be
	// individually valid but refer to a different note or staged selection.
	verify := func() error {
		current, snapshot, err := read(time.Now().UnixMilli())
		if err != nil || current.Digest != rec.Digest || snapshot.Digest != p.Digest {
			return errHandoffPatch
		}
		return nil
	}
	changes, readErr := patchChanges(ctx, names)
	if verify() != nil || readErr != nil && readErr != errStagedChanged && readErr != errStagedFiles {
		return handoffResult{}, errHandoffPatch
	}
	changed := handoffResult{State: "changed", Notice: "The selected staged changes no longer match or cannot all be verified. Treat the note as historical. Ask before starting a new review."}
	if readErr != nil || stagedVersion(changes) != p.Version {
		return changed, nil
	}
	if !working {
		return handoffResult{State: "same_staged_changes", Notice: "Only these selected staged changes matched. The working files, other paths and tests were not checked. This is not a review verdict."}, nil
	}
	match, err := comparePatchWorking(ctx, rec.Workspace, names, changes, verify)
	if err != nil {
		return handoffResult{}, err
	}
	if match.State == "changed" {
		if err := verify(); err != nil {
			return handoffResult{}, err
		}
		return changed, nil
	}
	return handoffResult{
		State: "same_staged_changes", WorkingState: match.State, WorkingFiles: match.Files,
		Notice: "The selected staged changes match the saved snapshot. The working comparison checks saved bytes or absence only. Unsaved edits, other files and tests were not checked. This is not a review verdict.",
	}, nil
}
