package main

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
)

// Store results with the original so a single atomic replacement commits a
// revision. Forget and expiry apply to the note and every result together.
const handoffArchiveLimit = 256 << 10

var (
	errHandoffPin       = errors.New("a file report requires expected_snapshot from handoff check CODE --pin --approved before verification")
	errHandoffChanged   = errors.New("file versions or task no longer match the pre-check snapshot. No report saved. Review the changes and verify again before attaching files")
	errHandoffWorkspace = errors.New("return to the original project folder to record progress")
	errHandoffReport    = errors.New("report needs an original folder handoff, an exact after revision, done, evidence, remaining and next. Confirm the text before saving")
	errHandoffConflict  = errors.New("the saved progress differs. Reopen this task and review what changed before adding another result")
	errHandoffFull      = errors.New("this handoff is full. Save a separate approved note to continue. The original remains available until expiry")
)

type handoffReport struct {
	Revision   int              `json:"revision"`
	ReportedAt int64            `json:"reported_at"`
	Done       string           `json:"done"`
	Evidence   string           `json:"evidence"`
	Remaining  string           `json:"remaining"`
	Next       string           `json:"next"`
	Versions   []handoffVersion `json:"versions,omitempty"`
}

// A pin binds a file report to the bytes seen before verification and
// the exact history the reviewer saw. It is an optimistic consistency
// check, not proof a command ran or permission to run one.
type handoffPin struct {
	After            int    `json:"after"`
	ExpectedSnapshot string `json:"expected_snapshot"`
}

// Versions must be in the original selection order. The note digest
// covers the code, workspace, lifetime and all preceding results. Rebuild
// it on retry from the prefix that preceded the accepted result.
func (r handoffRecord) snapshotID(code string, versions []handoffVersion) string {
	raw, _ := json.Marshal(versions)
	return hash(append([]byte("PeerFinch handoff file snapshot v1\n"+r.digest(code)+"\n"), raw...))
}

type handoffReportInput struct {
	ExpectedSnapshot string   `json:"expected_snapshot"`
	After            int      `json:"after"`
	Done             string   `json:"done"`
	Evidence         string   `json:"evidence"`
	Remaining        string   `json:"remaining"`
	Next             string   `json:"next"`
	Files            []string `json:"files"`
}

type handoffReportComparison struct {
	Revision     int                 `json:"revision"`
	VersionState string              `json:"version_state"`
	Versions     []handoffComparison `json:"versions,omitempty"`
}

func validReportText(done, evidence, remaining, next string) bool {
	if len(done)+len(evidence)+len(remaining)+len(next) > 8192 {
		return false
	}
	for _, s := range []string{done, evidence, remaining, next} {
		if strings.TrimSpace(s) == "" {
			return false
		}
	}
	return true
}

// Require the same explicit selection for a result and any later comparison.
// Both inputs have already passed validHandoffPaths, including uniqueness.
func sameHandoffFiles(saved []handoffVersion, names []string) bool {
	if len(saved) == 0 || len(names) != len(saved) {
		return false
	}
	for _, v := range saved {
		if !slices.Contains(names, v.Label) {
			return false
		}
	}
	return true
}

func (r handoffRecord) validReports(now int64) bool {
	previous := r.Created
	for i, v := range r.Reports {
		if !r.Here || v.Revision != i+1 || v.ReportedAt < previous || v.ReportedAt >= r.Expires || v.ReportedAt > now ||
			!validReportText(v.Done, v.Evidence, v.Remaining, v.Next) {
			return false
		}
		if len(v.Versions) > 0 {
			names := handoffLabels(v.Versions)
			if !validHandoffPaths(names) || !sameHandoffFiles(r.Note.Versions, names) {
				return false
			}
		}
		previous = v.ReportedAt
	}
	return true
}

func parseHandoffReport(in io.Reader, withFiles bool) (handoffReportInput, error) {
	var input handoffReportInput
	if in == nil {
		return input, errHandoffReport
	}
	data, err := io.ReadAll(io.LimitReader(in, handoffLimit+1))
	if err != nil {
		return input, errHandoffReport
	}
	fields := strictInputFields(data, handoffLimit, &input)
	if fields["after"] == nil || input.After < 0 || !fields.only("after", "done", "evidence", "remaining", "next", "files", "expected_snapshot") ||
		!validReportText(input.Done, input.Evidence, input.Remaining, input.Next) {
		return input, errHandoffReport
	}
	if withFiles != (fields["files"] != nil) || withFiles && !validHandoffPaths(input.Files) {
		return input, errHandoffVersions
	}
	if withFiles != (fields["expected_snapshot"] != nil) || withFiles && !validHash.MatchString(input.ExpectedSnapshot) {
		return input, errHandoffPin
	}
	return input, nil
}

// Called with the same lock as save and forget. No request can select a
// second task implicitly. Treat a retry as a read of the original receipt,
// even if another result has since arrived or a selected file disappeared.
func appendHandoffReport(dir, code string, input handoffReportInput, now int64) (handoffResult, error) {
	empty := handoffResult{}
	record, err := readHandoff(dir, code, now)
	if err != nil {
		return empty, err
	}
	if now >= record.Expires {
		return empty, errHandoffExpired
	}
	if !record.Here {
		return empty, errHandoffReport
	}
	_, marker, err := handoffFolder()
	if err != nil {
		return empty, err
	}
	if marker != record.Workspace {
		return empty, errHandoffWorkspace
	}
	if len(input.Files) > 0 && !sameHandoffFiles(record.Note.Versions, input.Files) {
		return empty, errHandoffVersions
	}
	if input.After > len(record.Reports) {
		return empty, errHandoffConflict
	}
	if input.After < len(record.Reports) {
		saved := record.Reports[input.After]
		if input.Done != saved.Done || input.Evidence != saved.Evidence || input.Remaining != saved.Remaining || input.Next != saved.Next ||
			len(saved.Versions) != len(input.Files) {
			return empty, errHandoffConflict
		}
		if len(saved.Versions) > 0 {
			prefix := record
			prefix.Reports = record.Reports[:input.After]
			if prefix.snapshotID(code, saved.Versions) != input.ExpectedSnapshot {
				return empty, errHandoffConflict
			}
		}
		return handoffResult{State: "already_reported", Revision: saved.Revision, ReportedAt: saved.ReportedAt, Expires: record.Expires,
			Notice: "This result was already saved. No files rechecked. Open the note to see the latest progress."}, nil
	}
	entry := handoffReport{Revision: input.After + 1, ReportedAt: now, Done: input.Done, Evidence: input.Evidence,
		Remaining: input.Remaining, Next: input.Next}
	if len(input.Files) > 0 {
		// Persist in the original order. Reject missing files rather than
		// silently taking a snapshot of fewer than the approved set.
		names := handoffLabels(record.Note.Versions)
		folder, versions, err := handoffSnapshot(names, record.Workspace)
		if err != nil {
			return empty, err
		}
		if folder != record.Workspace {
			return empty, errHandoffWorkspace
		}
		if len(versions) != len(names) {
			return empty, errHandoffFile
		}
		if record.snapshotID(code, versions) != input.ExpectedSnapshot {
			return empty, errHandoffChanged
		}
		entry.Versions = versions
	}
	record.Reports = append(record.Reports, entry)
	record.Digest = record.digest(code)
	raw, err := json.Marshal(record)
	if err != nil {
		return empty, errHandoffStore
	}
	if len(raw) > handoffArchiveLimit {
		return empty, errHandoffFull
	}
	if writeJSON(handoffPath(dir, code), record) != nil {
		return empty, errHandoffStore
	}
	return handoffResult{State: "reported", Revision: entry.Revision, ReportedAt: entry.ReportedAt, Expires: record.Expires}, nil
}
