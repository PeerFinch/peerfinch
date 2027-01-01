package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const handoffFileLimit = 8 << 20

var errHandoffFile = errors.New("cannot check a selected file. Choose visible regular files up to 8 MiB each with no symbolic links, or save without files")
var errHandoffRevision = errors.New("choose a report with file versions from handoff open CODE. Supply its revision and all original files to handoff check CODE --approved")

type handoffFileCheck struct {
	Files    []string `json:"files"`
	Revision int      `json:"revision"`
}

func validHandoffPaths(names []string) bool {
	if len(names) == 0 || len(names) > 4 {
		return false
	}
	seen := map[string]bool{}
	for _, name := range names {
		if len(name) > 512 || utf8.RuneCountInString(name) > 240 || !fs.ValidPath(name) || !filepath.IsLocal(name) {
			return false
		}
		normalized := norm.NFKC.String(name)
		if strings.Count(normalized, "/") != strings.Count(name, "/") || strings.ContainsAny(normalized, "\\:") || strings.ContainsRune(normalized, utf8.RuneError) ||
			strings.IndexFunc(normalized, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			return false
		}
		for part := range strings.SplitSeq(normalized, "/") {
			if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") || strings.TrimSpace(part) != part {
				return false
			}
		}
		key := cases.Fold().String(normalized)
		if seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

func handoffLabels(items []handoffVersion) []string {
	labels := make([]string, len(items))
	for i, item := range items {
		labels[i] = item.Label
	}
	return labels
}

// An approved path must stay a regular file in the chosen workspace.
// OpenRoot constrains resolution even if a path is replaced during the check.
func handoffLstat(root *os.Root, name string) (fs.FileInfo, error) {
	path := ""
	for part := range strings.SplitSeq(name, "/") {
		path = filepath.Join(path, part)
		info, err := root.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !handoffVisible(info) {
			return nil, errHandoffFile
		}
		if filepath.ToSlash(path) == name {
			if !info.Mode().IsRegular() || info.Size() > handoffFileLimit {
				return nil, errHandoffFile
			}
			return info, nil
		}
		if !info.IsDir() {
			return nil, errHandoffFile
		}
	}
	return nil, errHandoffFile
}

type snapshotOpener func(*os.Root, string, fs.FileInfo) (*os.File, error)

func hashHandoffFile(root *os.Root, name string, before fs.FileInfo, open snapshotOpener, lf lineEndingDigests) (string, error) {
	same := func(other fs.FileInfo) bool {
		return other != nil && handoffVisible(other) && other.Mode().IsRegular() && os.SameFile(before, other) && before.Size() == other.Size() && before.ModTime().Equal(other.ModTime())
	}
	f, err := open(root, filepath.FromSlash(name), before)
	if err != nil {
		return "", errHandoffFile
	}
	defer f.Close()
	if current, err := f.Stat(); err != nil || !same(current) {
		return "", errHandoffFile
	}
	h := sha256.New()
	var dest io.Writer = h
	var normalized *lfDigest
	if lf != nil {
		normalized = newLFDigest()
		dest = io.MultiWriter(h, normalized)
	}
	if n, err := io.Copy(dest, io.LimitReader(f, handoffFileLimit+1)); err != nil || n != before.Size() {
		return "", errHandoffFile
	}
	if current, err := f.Stat(); err != nil || !same(current) {
		return "", errHandoffFile
	}
	if after, err := handoffLstat(root, name); err != nil || !same(after) {
		return "", errHandoffFile
	}
	if lf != nil {
		lf[name] = normalized.sum()
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func handoffFolder() (string, string, error) {
	dir, identity, err := handoffDirectory()
	if err != nil {
		return "", "", errHandoffFile
	}
	original, err := os.Stat(dir)
	if err != nil {
		return "", "", errHandoffFile
	}
	current, err := os.Stat(".")
	if err != nil || !os.SameFile(original, current) {
		return "", "", errHandoffFile
	}
	marker := hash([]byte("PeerFinch handoff folder v1\n" + identity + "\n" + dir))
	return dir, marker, nil
}

// Store a marker for the physical directory path, never the absolute path.
// On a different checkout do not read even identically named project files.
func handoffSnapshot(names []string, expected string) (string, []handoffVersion, error) {
	return selectedSnapshot(names, expected, func(root *os.Root, name string, _ fs.FileInfo) (*os.File, error) {
		return root.Open(name)
	})
}

func selectedSnapshot(names []string, expected string, open snapshotOpener) (string, []handoffVersion, error) {
	return selectedSnapshotWithLF(names, expected, open, nil)
}

func selectedSnapshotWithLF(names []string, expected string, open snapshotOpener, lf lineEndingDigests) (string, []handoffVersion, error) {
	dir, marker, err := handoffFolder()
	if err != nil {
		return "", nil, err
	}
	if expected != "" && marker != expected {
		return marker, nil, nil
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		return "", nil, errHandoffFile
	}
	defer root.Close()
	here, err := root.Stat(".")
	if err != nil {
		return "", nil, errHandoffFile
	}
	if chosen, err := os.Stat(dir); err != nil || !os.SameFile(here, chosen) {
		return "", nil, errHandoffFile
	}
	var result []handoffVersion
	for _, name := range names {
		info, err := handoffLstat(root, name)
		if expected != "" && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", nil, errHandoffFile
		}
		digest, err := hashHandoffFile(root, name, info, open, lf)
		if err != nil {
			return "", nil, err
		}
		result = append(result, handoffVersion{Label: name, SHA256: digest})
	}
	return marker, result, nil
}

func compareHandoffFiles(record handoffRecord, check handoffFileCheck, code string, pin bool) (handoffResult, error) {
	saved := record.Note.Versions
	if !sameHandoffFiles(saved, check.Files) {
		return handoffResult{}, errHandoffVersions
	}
	if n := check.Revision; n != 0 {
		// Check the folder before disclosing whether this report exists.
		// Reject an unavailable selection before opening any project file.
		if _, marker, err := handoffFolder(); err != nil || marker != record.Workspace {
			return handoffResult{}, errHandoffVersions
		}
		if pin || !record.Here || n < 1 || n > len(record.Reports) || len(record.Reports[n-1].Versions) == 0 {
			return handoffResult{}, errHandoffRevision
		}
	}
	// Use saved order for a stable comparison, even if a different chat
	// supplied the exact same set in another order.
	marker, current, err := handoffSnapshot(handoffLabels(saved), record.Workspace)
	if err != nil {
		return handoffResult{}, err
	}
	if marker != record.Workspace {
		if pin {
			return handoffResult{}, errHandoffWorkspace
		}
		return handoffResult{State: "checked", VersionState: "different_folder", Notice: "This is a different workspace path. No selected files were read. Return to the original folder to check."}, nil
	}
	original, err := checkHandoff(saved, current)
	if err != nil {
		return handoffResult{}, err
	}
	if pin {
		if len(current) != len(saved) {
			return handoffResult{}, errHandoffFile
		}
		original.Pin = &handoffPin{After: len(record.Reports), ExpectedSnapshot: record.snapshotID(code, current)}
		original.Notice = "Use this pin only for a check starting now. A pin compares selected files at two points in time. It does not run tests, lock files or grant permission."
	}
	if len(record.Reports) == 0 {
		return original, nil
	}
	// Compare the same bytes each time. An explicitly chosen report never
	// changes the meaning of since_report, even after a text-only update.
	original.SinceReport, err = record.Reports[len(record.Reports)-1].compareFiles(current)
	if err != nil {
		return handoffResult{}, err
	}
	if n := check.Revision; n != 0 {
		original.SinceRevision, err = record.Reports[n-1].compareFiles(current)
		if err != nil {
			return handoffResult{}, err
		}
	}
	return original, nil
}

func (report handoffReport) compareFiles(current []handoffVersion) (*handoffReportComparison, error) {
	delta := &handoffReportComparison{Revision: report.Revision, VersionState: "not_recorded"}
	if len(report.Versions) > 0 {
		comparison, err := checkHandoff(report.Versions, current)
		if err != nil {
			return nil, err
		}
		delta.VersionState, delta.Versions = comparison.VersionState, comparison.Versions
	}
	return delta, nil
}
