package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	hashio "hash"
	"io"
)

var errHandoffCompare = errors.New("confirm reading the Git index and 1–4 exact saved files in the same trusted checkout root. Use handoff compare --approved with only files on JSON stdin")

// Compare what is saved now with what would be included from the index.
// This route has no receipt, mail, identity or note. It cannot infer which
// bytes were tested. Old clients cannot mistake this for a history lookup.
func handoffCompareCommand(ctx context.Context, in io.Reader, out io.Writer) error {
	if ctx.Err() != nil || in == nil || out == nil {
		return errHandoffCompare
	}
	raw, err := io.ReadAll(io.LimitReader(in, handoffLimit+1))
	var request handoffFileCheck
	fields := strictInputFields(raw, handoffLimit, &request)
	if err != nil || len(fields) != 1 || !fields.only("files") || !validStagedFiles(request.Files) {
		return errHandoffCompare
	}
	for _, name := range request.Files {
		if patchPrivateText.MatchString(name) || oncePrivateText.MatchString(name) {
			return errPatchCompareName
		}
	}
	_, workspace, err := handoffFolder()
	if err != nil {
		return errHandoffCompare
	}
	verify := func() error {
		_, here, err := handoffFolder()
		if err != nil || here != workspace || ctx.Err() != nil {
			return errHandoffCompare
		}
		return nil
	}
	// The second pass still verifies the full raw bytes of both snapshots.
	// Keep the extra digests only for this comparison, outside saved records.
	indexLF, workingLF := make(lineEndingDigests), make(lineEndingDigests)
	index, err := readReportIndexWithLF(ctx, request.Files, indexLF)
	if verify() != nil {
		return errHandoffCompare
	}
	if err != nil || len(index) != len(request.Files) {
		return writeWaitOutput(out, handoffResult{State: "unverified", Notice: "Could not verify the entire selection in the Git index. Check exact paths, text and size limits. No working files read."})
	}
	local, err := verifiedWorkingSnapshot(ctx, workspace, request.Files, index, verify, readReportIndex, workingLF)
	if err != nil {
		return err
	}
	if len(local) != len(index) {
		return errPatchFile
	}
	comparison := patchComparison(index, local)
	result := handoffResult{
		State: comparison.State, WorkingFiles: comparison.Files,
		Notice: "Compared saved bytes with the Git index for the selected files only. No test history, edits, file modes or unsaved changes checked. This does not verify any commit.",
	}
	for _, file := range result.WorkingFiles {
		if digest := indexLF[file.Path]; file.State == "different_bytes" && digest != "" && digest == workingLF[file.Path] {
			result.LineEndingsOnly = append(result.LineEndingsOnly, file.Path)
		}
	}
	if len(result.LineEndingsOnly) != 0 {
		result.Notice += " For paths in line_endings_only, CRLF vs LF accounts for every byte difference."
	}
	return writeWaitOutput(out, result)
}

// Optional, local to handoff compare. An empty digest rules out the hint.
type lineEndingDigests map[string]string

type lfDigest struct {
	h         hashio.Hash
	pendingCR bool
	bareCR    bool
}

func newLFDigest() *lfDigest {
	return &lfDigest{h: sha256.New()}
}

// Drop only the CR of a CRLF pair, even across reads. A bare CR disables
// the hint without interrupting the raw hash of a possibly binary file.
func (d *lfDigest) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 && !d.bareCR {
		if d.pendingCR && p[0] != '\n' {
			d.bareCR = true
			break
		}
		var part []byte
		part, p, d.pendingCR = bytes.Cut(p, []byte{'\r'})
		d.h.Write(part)
	}
	return n, nil
}

func (d *lfDigest) sum() string {
	if d.bareCR || d.pendingCR {
		return ""
	}
	return hex.EncodeToString(d.h.Sum(nil))
}

func (c *stagedChange) setIndexHashes(raw []byte, lf lineEndingDigests) {
	c.afterSHA256 = hash(raw)
	if lf != nil {
		d := newLFDigest()
		d.Write(raw)
		lf[c.Path] = d.sum()
	}
}
