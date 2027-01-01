package main

import (
	"fmt"
	"strings"
)

// Use ordinary approved text so older clients can still read the review.
// The citation records a reviewer's claim. It never authorizes a file read.
const patchNumberRequest = "File N of M (UTF-8 order)"

type patchCitedFile struct {
	Number int    `json:"number"`
	Count  int    `json:"count"`
	Path   string `json:"path"`
}

// Call only after verifying the exact selection, staged version and round.
// stagedRecords already put the full approved names in UTF-8 byte order.
// Use the same list for both views, regardless of invitation or input order.
func (s patchScope) fileLabels(q patchQuestion, changes []stagedChange) []string {
	if !s.fileNumbers || len(changes) < 2 || strings.Count(q.Text, patchNumberRequest) != 1 {
		return nil
	}
	labels, files := make([]string, len(changes)), make([]string, len(changes))
	for i, c := range changes {
		if patchPrivateText.MatchString(c.Path) || stagedObjectText.MatchString(c.Path) {
			return nil
		}
		files[i] = c.Path
		labels[i] = fmt.Sprintf("File %d of %d (UTF-8 order).", i+1, len(changes))
	}
	// Even a number may match a basename. Keep the usual reply safeguards.
	if !validPatchText(strings.Join(labels, " "), files) {
		return nil
	}
	return labels
}

func (s patchScope) citedFile(r patchRecord, changes []stagedChange) *patchCitedFile {
	if r.Verdict == "" || strings.Count(r.Text, "(UTF-8 order)") != 1 {
		return nil
	}
	for i, label := range s.fileLabels(r.Question, changes) {
		// Recognize a single exact prefix followed by a finding.
		reason, ok := strings.CutPrefix(r.Text, label+" ")
		if ok && strings.TrimSpace(reason) != "" {
			return &patchCitedFile{Number: i + 1, Count: len(changes), Path: changes[i].Path}
		}
	}
	return nil
}
