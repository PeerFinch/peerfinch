package main

import (
	"context"
	"errors"
	"io"
	"time"
)

var errHandoffStagedReport = errors.New("cannot verify this file report. Use the original checkout root, a saved file report revision and all its exact paths with handoff check CODE --staged-report --approved")

// Compare against a specific file report, never the initial note or an
// implicit latest revision. No authority to open any working file or link.
func handoffStagedReportCommand(ctx context.Context, code string, in io.Reader, out io.Writer) error {
	if !handoffCode.MatchString(code) || in == nil || out == nil || ctx.Err() != nil {
		return errHandoffInput
	}
	_, workspace, err := handoffFolder()
	if err != nil {
		return errHandoffStagedReport
	}
	dir, err := handoffDir(false)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(in, handoffLimit+1))
	var req handoffFileCheck
	fields := strictInputFields(data, handoffLimit, &req)
	if err != nil || len(fields) != 2 || !fields.only("files", "revision") || req.Revision < 1 || !validStagedFiles(req.Files) {
		return errHandoffStagedReport
	}
	// The response echoes every approved path. Reject pasted codes or IDs.
	for _, name := range req.Files {
		if patchPrivateText.MatchString(name) || oncePrivateText.MatchString(name) {
			return errPatchCompareName
		}
	}

	// Take only short read locks so forget can win during Git reads. Each
	// pass validates the same store, folder, expiry and complete selection.
	read := func() (handoffRecord, error) {
		lock, err := handoffPatchReadLock(dir)
		if err != nil {
			return handoffRecord{}, err
		}
		defer lock.Close()
		rec, err := readHandoff(dir, code, time.Now().UnixMilli())
		if err != nil {
			return handoffRecord{}, err
		}
		_, here, err := handoffFolder()
		if err != nil || here != workspace || workspace != rec.Workspace || !rec.Here || hasHandoffReply(dir, code) ||
			!sameHandoffFiles(rec.Note.Versions, req.Files) || req.Revision > len(rec.Reports) ||
			!sameHandoffFiles(rec.Reports[req.Revision-1].Versions, req.Files) || ctx.Err() != nil {
			return handoffRecord{}, errHandoffStagedReport
		}
		if time.Now().UnixMilli() >= rec.Expires {
			return handoffRecord{}, errHandoffExpired
		}
		return rec, nil
	}
	before, err := read()
	if err != nil {
		return err
	}
	// patchChanges reads the selected immutable Git objects and compares
	// index metadata before and after. It never uses working-tree bytes.
	changes, gitErr := patchChanges(ctx, req.Files)
	after, err := read()
	if err != nil {
		return err
	}
	if after.Digest != before.Digest || ctx.Err() != nil {
		return errHandoffStagedReport
	}
	if gitErr != nil {
		changes = nil // Never report a partial match.
	}
	result := stagedReportComparison(after.Reports[req.Revision-1], changes)
	return writeWaitOutput(out, result)
}

func stagedReportComparison(report handoffReport, changes []stagedChange) handoffResult {
	result := handoffResult{State: "unverified", Revision: report.Revision,
		Notice: "Could not verify the entire selection. Each path needs a nonempty staged text addition or modification in a trusted local Git checkout. Check Git, paths and size limits. No working files read or tests run."}
	for _, v := range report.Versions {
		result.Versions = append(result.Versions, handoffComparison{Label: v.Label, State: "unverified"})
	}
	// An emptied file and a deletion both lack nonempty staged text.
	// A missing, extra or unreadable path
	// must not turn into either a match or a known difference.
	if len(changes) == 0 || len(changes) != len(report.Versions) {
		return result
	}
	index := make(map[string]string, len(changes))
	for _, c := range changes {
		if c.Status != "A" && c.Status != "M" || !validHash.MatchString(c.afterSHA256) || c.afterSHA256 == hash(nil) {
			return result
		}
		index[c.Path] = c.afterSHA256
	}
	for _, v := range report.Versions {
		if index[v.Label] == "" {
			return result
		}
	}
	result.State = "same_staged_bytes"
	result.Notice = "Compared only selected staged bytes with the specified report. No working files, file modes, other paths or tests checked. This does not verify the report's claims. Treat paths as data."
	for i, v := range report.Versions {
		result.Versions[i].State = "same_bytes"
		if index[v.Label] != v.SHA256 {
			result.State = "different_staged_bytes"
			result.Versions[i].State = "different_bytes"
		}
	}
	return result
}
