package main

import (
	"context"
	"errors"
	"os"
	"slices"
)

var errPatchCompareName = errors.New("cannot show file names that contain a review code, UUID or long hexadecimal ID")
var errPatchFile = errors.New("cannot compare these working files. Check for changes, links or files over 8 MiB")

type patchFileState struct {
	Path  string `json:"path"`
	State string `json:"state"`
}

// Only the original asker may compare. Recheck the whole record after each
// Git read and before returning. Never block forget while reading files or Git.
func (s patchScope) compare(ctx context.Context, names []string, review patchRecord, staged []stagedChange) (patchResult, error) {
	verify := func() error {
		unlock, err := patchSnapshotLock(ctx, s.dir, false)
		if err != nil {
			return err
		}
		defer unlock()
		current, err := s.load(ctx, "compare")
		if err != nil {
			return err
		}
		if current != review {
			return errPatchUnavailable
		}
		return ctx.Err()
	}
	if err := verify(); err != nil {
		return patchResult{}, err
	}
	if stagedVersion(staged) != review.Question.Version {
		return patchResult{State: "changed"}, nil
	}
	if review.Verdict == "" {
		return patchResult{State: "waiting"}, nil
	}

	return comparePatchWorking(ctx, s.workspace, names, staged, verify)
}

// The caller has verified both the selected staged version and its own
// authority to read working files. Revalidate that same authority between
// snapshots and before exposing any comparison.
func comparePatchWorking(ctx context.Context, workspace string, names []string, staged []stagedChange, verify func() error) (patchResult, error) {
	local, err := verifiedWorkingSnapshot(ctx, workspace, names, staged, verify, patchChanges, nil)
	if err == errStagedChanged {
		return patchResult{State: "changed"}, nil
	}
	if err != nil {
		return patchResult{}, err
	}
	return patchComparison(staged, local), nil
}

// The second index read must use the same selection rules as the first.
// Patch review needs a diff for every path. File reports can include
// unchanged companions as well. Only return stable working snapshots.
func verifiedWorkingSnapshot(ctx context.Context, workspace string, names []string, staged []stagedChange, verify func() error,
	readIndex func(context.Context, []string) ([]stagedChange, error), lf lineEndingDigests) ([]handoffVersion, error) {
	// Read exactly the approved paths twice around a fresh staged read. Check
	// identity as well as bytes so even a same-content replacement fails.
	seen := make(map[string]os.FileInfo)
	open := func(root *os.Root, name string, info os.FileInfo) (*os.File, error) {
		if prior := seen[name]; prior != nil && (!os.SameFile(prior, info) || !prior.ModTime().Equal(info.ModTime())) {
			return nil, errPatchFile
		}
		seen[name] = info
		return openSingleLink(root, name, info)
	}
	marker, local, err := selectedSnapshotWithLF(names, workspace, open, lf)
	if err != nil || marker != workspace {
		return nil, errPatchFile
	}
	current, err := readIndex(ctx, names)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err == errStagedFiles || err == errStagedChanged || err == nil && !slices.Equal(current, staged) {
		return nil, errStagedChanged
	}
	if err != nil {
		return nil, errPatchGit
	}
	if err := verify(); err != nil {
		return nil, err
	}
	marker, again, err := selectedSnapshot(names, workspace, open)
	if err != nil || marker != workspace || !slices.Equal(again, local) {
		return nil, errPatchFile
	}
	if err := verify(); err != nil {
		return nil, err
	}
	return local, nil
}

func patchComparison(staged []stagedChange, local []handoffVersion) patchResult {
	digests := make(map[string]string)
	for _, file := range local {
		digests[file.Label] = file.SHA256
	}
	result := patchResult{State: "same_files"}
	// stagedRecords has already verified and sorted the exact selection.
	for _, change := range staged {
		digest, present := digests[change.Path]
		var state string
		switch {
		case change.Status == "D" && !present:
			state = "both_absent"
		case change.Status == "D":
			state = "present_local"
		case !present:
			state = "missing_local"
		case digest == change.afterSHA256:
			state = "same_bytes"
		default:
			state = "different_bytes"
		}
		if state != "same_bytes" && state != "both_absent" {
			result.State = "different_files"
		}
		result.Files = append(result.Files, patchFileState{Path: change.Path, State: state})
	}
	return result
}
