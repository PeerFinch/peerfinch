package main

import (
	"errors"
	"strings"
)

// The name of an attachment is part of the conversation. Keep a staging
// name and any pinned digest local. Older peers receive ordinary attachments.
type shareItem struct {
	base   string
	local  string
	digest string
}

var errFileVersion = errors.New("shared file does not match the selected SHA-256. Check the approved version")

func parseShareItems(files []string) ([]shareItem, error) {
	if len(files) > 4 {
		return nil, errors.New("at most four attachments")
	}
	var items []shareItem
	for _, ref := range files {
		item := shareItem{base: ref, local: ref}
		if body, ok := strings.CutPrefix(ref, "sha256:"); ok {
			digest, base, found := strings.Cut(body, ":")
			if !found || !validHash.MatchString(digest) {
				return nil, errors.New("expected sha256:LOWERCASE_DIGEST:NAME")
			}
			// Flat under share/, never a path provided by a peer. The
			// prefix adds 68 bytes to the existing 160-byte basename cap.
			item = shareItem{base: base, local: "pf-" + digest + "-" + base, digest: digest}
		}
		if !safeName(item.base) {
			return nil, errors.New("expected a filename inside share/")
		}
		for _, existing := range items {
			if existing.base == item.base || existing.local == item.local {
				return nil, errors.New("use a distinct name for each attachment in one message")
			}
		}
		items = append(items, item)
	}
	return items, nil
}

func matchesShareItem(f FileView, i shareItem) bool {
	return f.Name == i.base && (i.digest == "" || f.SHA256 == i.digest)
}
