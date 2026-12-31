package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const patchTextLimit = 4096

var (
	errPatchInput       = errors.New("use patch ask, invite, read, reply, result, compare or forget with --approved and only that operation's JSON fields on stdin")
	errPatchText        = errors.New("rephrase the text field to describe the behavior in 1 to 4096 UTF-8 bytes. Put file names only in the files array. Leave out paths, API routes, snippets, hashes, codes and secrets")
	errPatchUnavailable = errors.New("cannot verify this local review. Check the original chat, code, folder and expiry")
	errPatchStore       = errors.New("cannot use the private local patch review folder")
	errPatchDone        = errors.New("this review already has an answer")
	errPatchOutput      = errors.New("could not return the local patch review result")
	// Catch common pasted identifiers and paths, including Markdown quotes
	// and paths next to Chinese text. Ordinary alternatives like read/write
	// and 读/写 are still allowed. This cannot detect every sensitive detail.
	patchPrivateText = regexp.MustCompile(`(?i)PF[APR]-[0-9a-f]{32}|[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)
	patchPastedPath  = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])(/[^[:space:]]|[a-z]:[\\/]|\\\\)|\p{Han}(/[a-z0-9._-]|/[^[:space:]/]+/|[a-z]:[\\/]|\\\\)`)
)

type patchInput struct {
	Files      []string `json:"files,omitempty"`
	Text       string   `json:"text,omitempty"`
	Verdict    string   `json:"verdict,omitempty"`
	ReviewCode string   `json:"review_code,omitempty"`
	AnswerCode string   `json:"answer_code,omitempty"`
	ResultCode string   `json:"result_code,omitempty"`
}

type patchResult struct {
	State      string           `json:"state"`
	ReviewCode string           `json:"review_code,omitempty"`
	AnswerCode string           `json:"answer_code,omitempty"`
	ResultCode string           `json:"result_code,omitempty"`
	ExpiresAt  int64            `json:"expires_at,omitempty"`
	Text       string           `json:"text,omitempty"`
	Verdict    string           `json:"verdict,omitempty"`
	Changes    []stagedChange   `json:"changes,omitempty"`
	Nearby     bool             `json:"nearby,omitempty"`
	Files      []patchFileState `json:"files,omitempty"`
}

func validPatchText(text string, files []string) bool {
	if len(text) > patchTextLimit || strings.TrimSpace(text) == "" || !stagedText([]byte(text)) || strings.ContainsRune(text, utf8.RuneError) ||
		strings.HasPrefix(text, groupPrefix) || stagedObjectText.MatchString(text) ||
		patchPrivateText.MatchString(text) || patchPastedPath.MatchString(text) ||
		strings.Contains(strings.ToLower(text), "diff --git ") || strings.Contains(text, "@@ -") {
		return false
	}
	for _, file := range files {
		if stagedMentions(strings.ToLower(text), file) {
			return false
		}
	}
	return true
}

func validPatchCode(code, prefix string) bool {
	body, ok := strings.CutPrefix(code, prefix)
	return ok && validID.MatchString(body)
}

// An evidence gap is a final answer to the same matched selection.
func validPatchVerdict(verdict string) bool {
	return verdict == "pass" || verdict == "block" || verdict == "unverified"
}

func (in patchInput) validFields(op string, f historyFields) bool {
	if op == "forget" {
		return len(f) == 1 && f.only("result_code") && validPatchCode(in.ResultCode, "PFR-")
	}
	if !validStagedFiles(in.Files) {
		return false
	}
	switch op {
	case "ask":
		return len(f) == 2 && f.only("files", "text")
	case "read":
		return len(f) == 2 && f.only("files", "review_code") && validPatchCode(in.ReviewCode, "PFP-")
	case "reply":
		return len(f) == 4 && f.only("files", "answer_code", "text", "verdict") &&
			validPatchCode(in.AnswerCode, "PFA-") && validPatchVerdict(in.Verdict)
	case "result", "invite", "compare":
		return len(f) == 2 && f.only("files", "result_code") && validPatchCode(in.ResultCode, "PFR-")
	}
	return false
}

// Only fixed operation flags go in argv. All codes and paths arrive on stdin.
// A missing approval must not even consume stdin.
func patchCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) < 2 || args[len(args)-1] != "--approved" || in == nil || out == nil ||
		!slices.Contains([]string{"ask", "invite", "read", "reply", "result", "compare", "forget"}, args[0]) {
		return errPatchInput
	}
	op := args[0]
	var wait time.Duration
	var nearby bool
	if op == "invite" {
		if (len(args) != 4 && len(args) != 5) || args[1] != "--lang" || (args[2] != "en" && args[2] != "zh") ||
			len(args) == 5 && args[3] != "--share-paths" {
			return errPatchInput
		}
	} else if len(args) == 3 && (op == "ask" || op == "read") && args[1] == "--nearby" {
		nearby = true
	} else if len(args) == 4 && op == "result" && args[1] == "--wait" {
		n, err := strconv.Atoi(args[2])
		if err != nil || n < 1 || n > 300 || strconv.Itoa(n) != args[2] {
			return errPatchInput
		}
		wait = time.Duration(n) * time.Second
	} else if len(args) != 2 {
		return errPatchInput
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	actor := patchActor()
	_, workspace, err := handoffFolder()
	if actor == "" || err != nil {
		return errPatchUnavailable
	}
	const limit = 6*patchTextLimit + 16384
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	var input patchInput
	fields := strictInputFields(data, limit, &input)
	if err != nil || fields == nil || !input.validFields(op, fields) {
		return errPatchInput
	}
	if op == "compare" {
		// Only comparison results echo the approved names to the asker.
		for _, name := range input.Files {
			if patchPrivateText.MatchString(name) || stagedObjectText.MatchString(name) {
				return errPatchCompareName
			}
		}
	}
	if (op == "ask" || op == "reply") && !validPatchText(input.Text, input.Files) {
		return errPatchText
	}
	var paths string
	if op == "invite" && len(args) == 5 {
		paths, err = patchInvitePaths(input.Files)
		if err != nil {
			return err
		}
	}
	scope := patchScope{actor: actor, workspace: workspace, nearby: nearby}
	result, err := scope.run(ctx, op, input, wait)
	if err != nil {
		return err
	}
	if op == "invite" {
		// A mismatching selection is a non-disclosing state for result.
		// It must never produce even a partial invitation on stdout.
		if result.State != "waiting" || !validPatchCode(result.ReviewCode, "PFP-") {
			return errPatchUnavailable
		}
		line := patchInviteSentence(args[2], result.ReviewCode, paths, result.Nearby)
		if err := scope.checkHere(ctx); err != nil {
			return err
		}
		if time.Now().UnixMilli() >= result.ExpiresAt {
			return errPatchUnavailable
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if n, err := io.WriteString(out, line); err != nil || n != len(line) {
			return errPatchOutput
		}
		return nil
	}
	if json.NewEncoder(out).Encode(result) != nil {
		return errPatchOutput
	}
	return nil
}
