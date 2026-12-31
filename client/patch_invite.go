package main

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

var (
	errPatchInvitePath = errors.New("cannot include these file names in a chat message. Omit --share-paths and confirm the exact selection separately")
	// The general staged reader permits more names than are appropriate
	// in a sentence pasted into a second chat. Keep a small display alphabet
	// and never transform a name into a different path.
	patchPathDisplay = regexp.MustCompile("^[a-zA-Z0-9_./ \u4e00-\u9fff-]+$")
	patchPathCode    = regexp.MustCompile("(?i)pf[a-z]-|[0-9a-f]{32}")
)

func patchInvitePaths(files []string) (string, error) {
	for _, name := range files {
		if !patchPathDisplay.MatchString(name) || patchPrivateText.MatchString(name) || patchPathCode.MatchString(name) ||
			strings.HasPrefix(name, "-") || strings.Contains(name, "/-") || strings.Contains(name, "..") ||
			strings.Contains(name, "  ") {
			return "", errPatchInvitePath
		}
	}
	data, err := json.Marshal(files)
	if err != nil {
		return "", errPatchInvitePath
	}
	return string(data), nil
}

// Only the review capability and, by explicit request, a JSON array can
// enter the pasteable line. No access to either private code or the diff.
func patchInviteSentence(lang, review, paths string) string {
	const guide = "https://peerfinch.com/patch-review.md"
	if lang == "zh" {
		which := "要检查的文件"
		if paths != "" {
			which = "这些文件名 " + paths
		}
		return "请先和我确认" + which + "，再按 " + guide + " 使用 " + review + " 复核暂存的改动。\n"
	}
	which := "the exact files"
	if paths != "" {
		which = "these file names " + paths
	}
	return "Please use " + guide + " with " + review + " to review my staged changes after confirming " + which + " with me.\n"
}
