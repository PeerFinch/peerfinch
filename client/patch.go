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
	errPatchInput       = errors.New("use patch ask, revisit, invite, status, next, recheck, read, reply, result, compare or forget with --approved and only that operation's JSON fields on stdin. Next requires --wait 1..300. For a recheck include round 2 or later. A later reply needs both review_code and the matching answer_code")
	errPatchText        = errors.New("rephrase the text field to describe the behavior in 1 to 4096 UTF-8 bytes. Put file names only in the files array. Leave out paths, API routes, snippets, hashes, codes and secrets")
	errPatchUnavailable = errors.New("cannot verify this local review. Check the original chat, code, folder and expiry")
	errPatchStore       = errors.New("cannot use the private local patch review folder")
	errPatchDone        = errors.New("this review already has an answer. Ask the original chat to check the answered round before continuing")
	errPatchOutput      = errors.New("could not return the local patch review result. A write may have succeeded. Check patch status for a paired review or patch result in the asking chat before trying again")
	errPatchRemoved     = errors.New("could not return the patch review receipt. The new review was removed. Discard any partial output")
	errPatchKept        = errors.New("could not confirm the patch review receipt. The review may still be saved. Do not repeat ask. Use the original result code if available")
	// Catch common pasted identifiers and paths, including Markdown quotes
	// and paths next to Chinese text. Ordinary alternatives like read/write
	// and 读/写 are still allowed. This cannot detect every sensitive detail.
	patchPrivateText = regexp.MustCompile(`(?i)PF[APR]-[0-9a-f]{32}|[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)
	patchPastedPath  = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}_])(/[^[:space:]]|[a-z]:[\\/]|\\\\)|\p{Han}(/[a-z0-9._-]|/[^[:space:]/]+/|[a-z]:[\\/]|\\\\)`)
)

type patchInput struct {
	Base       string   `json:"base,omitempty"`
	Files      []string `json:"files,omitempty"`
	Text       string   `json:"text,omitempty"`
	Verdict    string   `json:"verdict,omitempty"`
	ReviewCode string   `json:"review_code,omitempty"`
	AnswerCode string   `json:"answer_code,omitempty"`
	ResultCode string   `json:"result_code,omitempty"`
	NoteCode   string   `json:"note_code,omitempty"`
	Round      uint32   `json:"round,omitempty"`
}

type patchResult struct {
	Invitation     string               `json:"invitation,omitempty"`
	State          string               `json:"state"`
	ReviewCode     string               `json:"review_code,omitempty"`
	AnswerCode     string               `json:"answer_code,omitempty"`
	ResultCode     string               `json:"result_code,omitempty"`
	ExpiresAt      int64                `json:"expires_at,omitempty"`
	Text           string               `json:"text,omitempty"`
	Verdict        string               `json:"verdict,omitempty"`
	Changes        []stagedChange       `json:"changes,omitempty"`
	CitedFile      *patchCitedFile      `json:"cited_file,omitempty"`
	Nearby         bool                 `json:"nearby,omitempty"`
	Files          []patchFileState     `json:"files,omitempty"`
	Round          uint32               `json:"round,omitempty"`
	SameQuestion   bool                 `json:"same_question,omitempty"`
	PendingContext *patchContextRequest `json:"pending_context,omitempty"`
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

func (in patchInput) validFields(op string, f historyFields, sameQuestion bool) bool {
	if sameQuestion {
		if in.Round < 2 || !validStagedFiles(in.Files) || len(f) != 3 {
			return false
		}
		return op == "recheck" && f.only("files", "result_code", "round") && validPatchCode(in.ResultCode, "PFR-") ||
			op == "read" && f.only("files", "review_code", "round") && validPatchCode(in.ReviewCode, "PFP-")
	}
	if op == "forget" {
		return len(f) == 1 && f.only("result_code") && validPatchCode(in.ResultCode, "PFR-")
	}
	if !validStagedFiles(in.Files) {
		return false
	}
	if _, present := f["round"]; present {
		if in.Round < 2 {
			return false
		}
		switch op {
		case "recheck":
			return len(f) == 4 && f.only("files", "result_code", "round", "text") && validPatchCode(in.ResultCode, "PFR-")
		case "read", "next":
			return len(f) == 3 && f.only("files", "review_code", "round") && validPatchCode(in.ReviewCode, "PFP-")
		case "reply":
			return len(f) == 6 && f.only("files", "review_code", "answer_code", "round", "text", "verdict") &&
				validPatchCode(in.ReviewCode, "PFP-") && validPatchCode(in.AnswerCode, "PFA-") && validPatchVerdict(in.Verdict)
		case "result", "compare":
			return len(f) == 3 && f.only("files", "result_code", "round") && validPatchCode(in.ResultCode, "PFR-")
		}
		return false
	}
	switch op {
	case "ask":
		return len(f) == 2 && f.only("files", "text")
	case "revisit":
		return len(f) == 3 && (f.only("files", "text", "result_code") && validPatchCode(in.ResultCode, "PFR-") ||
			f.only("files", "text", "note_code") && handoffCode.MatchString(in.NoteCode))
	case "status":
		return len(f) == 2 && (f.only("files", "result_code") && validPatchCode(in.ResultCode, "PFR-") ||
			f.only("files", "review_code") && validPatchCode(in.ReviewCode, "PFP-"))
	case "read", "next":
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
	return reviewCommand(ctx, args, in, out, false)
}

func reviewCommand(ctx context.Context, args []string, in io.Reader, out io.Writer, branch bool) error {
	if len(args) < 2 || args[len(args)-1] != "--approved" || in == nil || out == nil ||
		!slices.Contains([]string{"ask", "revisit", "invite", "status", "next", "recheck", "read", "reply", "result", "compare", "forget"}, args[0]) {
		return errPatchInput
	}
	op := args[0]
	newQuestion := op == "ask" || op == "revisit"
	if op == "revisit" && (branch || args[1] != "--helper") {
		return errPatchInput
	}
	// This optional local view is always the final flag before approval.
	fileNumbers := len(args) >= 3 && args[len(args)-2] == "--file-numbers"
	if fileNumbers {
		if op != "read" && op != "result" {
			return errPatchInput
		}
		args = append(slices.Clone(args[:len(args)-2]), "--approved")
	}
	var wait time.Duration
	var nearby, sharePaths, sameQuestion, replacePending, helper bool
	var invitationLang string
	if newQuestion && args[1] == "--helper" {
		if len(args) != 5 || (args[2] != "en" && args[2] != "zh") || args[3] != "--share-paths" {
			return errPatchInput
		}
		helper, sharePaths, invitationLang = true, true, args[2]
	} else if (op == "read" || op == "reply") && len(args) == 3 && args[1] == "--helper" {
		helper = true
	} else if op == "ask" {
		// Validate the complete request before touching stdin, Git or
		// storage. Never save a question if a requested invite is invalid.
		flags := args[1 : len(args)-1]
		if len(flags) > 0 && flags[0] == "--nearby" {
			nearby = true
			flags = flags[1:]
		}
		if len(flags) > 0 {
			if (len(flags) != 2 && len(flags) != 3) || flags[0] != "--invite" ||
				(flags[1] != "en" && flags[1] != "zh") || len(flags) == 3 && flags[2] != "--share-paths" {
				return errPatchInput
			}
			invitationLang = flags[1]
			sharePaths = len(flags) == 3
		}
	} else if op == "invite" {
		if (len(args) != 4 && len(args) != 5) || args[1] != "--lang" || (args[2] != "en" && args[2] != "zh") ||
			len(args) == 5 && args[3] != "--share-paths" {
			return errPatchInput
		}
		sharePaths = len(args) == 5
	} else if op == "recheck" && args[1] == "--replace-pending" {
		replacePending = true
		if len(args) == 4 && args[2] == "--nearby" {
			nearby = true
		} else if len(args) != 3 {
			return errPatchInput
		}
	} else if len(args) == 3 && (op == "recheck" || op == "read") && args[1] == "--nearby" {
		nearby = true
	} else if len(args) == 4 && (op == "recheck" || op == "read") && args[1] == "--same-question" && args[2] == "--nearby" {
		nearby, sameQuestion = true, true
	} else if len(args) == 4 && (op == "result" || op == "next") && args[1] == "--wait" {
		n, err := strconv.Atoi(args[2])
		if err != nil || n < 1 || n > 300 || strconv.Itoa(n) != args[2] {
			return errPatchInput
		}
		wait = time.Duration(n) * time.Second
	} else if len(args) != 2 || op == "next" {
		return errPatchInput
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	actor := patchActor()
	if branch && !validHash.MatchString(actor) {
		return errBranchChat
	}
	if helper && !validHash.MatchString(actor) {
		return errPatchHelperChat
	}
	_, workspace, err := handoffFolder()
	if actor == "" || err != nil {
		return errPatchUnavailable
	}
	const limit = 6*patchTextLimit + 16384
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	var input patchInput
	fields := strictInputFields(data, limit, &input)
	if err != nil || fields == nil || !input.validSource(branch, op, fields) || !input.validFields(op, fields, sameQuestion) || helper && input.Round != 0 {
		return errPatchInput
	}
	if op == "compare" {
		// Comparisons echo every name. A numbered result filters its single citation separately.
		for _, name := range input.Files {
			if patchPrivateText.MatchString(name) || stagedObjectText.MatchString(name) {
				return errPatchCompareName
			}
		}
	}
	if newQuestion || op == "reply" || op == "recheck" && !sameQuestion {
		// A revisit may be drafted from a note. Keep its private code out of the question.
		if !validPatchText(input.Text, input.Files) || op == "revisit" && oncePrivateText.MatchString(input.Text) {
			return errPatchText
		}
	}
	var paths string
	if sharePaths {
		paths, err = patchInvitePaths(input.Files)
		if err != nil {
			if helper {
				return errPatchHelperPath
			}
			return err
		}
	}
	scope := patchScope{
		actor: actor, workspace: workspace, nearby: nearby, helper: helper, branch: branch,
		sameQuestion: sameQuestion, replacePending: replacePending, fileNumbers: fileNumbers,
	}
	if op == "status" || op == "next" {
		status, err := scope.status(ctx, input, wait)
		if err != nil {
			return err
		}
		return scope.writeJSON(out, status)
	}
	result, err := scope.run(ctx, op, input, wait)
	if op == "revisit" && err != nil {
		return patchRevisitError(invitationLang, err)
	}
	if !branch && err == errPatchSelection && invitationLang == "zh" {
		return errors.New("未创建邀请。所选文件都要有已暂存的文本改动。请在编辑器的源代码管理中核对文件和暂存内容。如果只是保存了文件，请自己暂存要复核的改动，再发起复核。")
	}
	if err != nil {
		return err
	}
	if op == "revisit" && result.State == "unchanged" {
		if err := scope.checkHere(ctx); err != nil {
			return err
		}
		return scope.writeJSON(out, result)
	}
	if newQuestion && (scope.check(ctx) != nil || time.Now().UnixMilli() >= result.ExpiresAt || ctx.Err() != nil) {
		return scope.lostReceipt(false)
	}
	if invitationLang != "" {
		// The initial read already verified the requested snapshot. Emit a
		// shareable sentence along with the private receipt, without an
		// extra trip through an on-disk file or shell JSON processor.
		if result.State != "waiting" || !validPatchCode(result.ReviewCode, "PFP-") || !validPatchCode(result.ResultCode, "PFR-") {
			return scope.lostReceipt(false)
		}
		if branch {
			result.Invitation = branchInvitation(invitationLang, result.ReviewCode, input.Base, paths, helper)
		} else if helper {
			result.Invitation = patchHelperInvitation(invitationLang, result.ReviewCode, paths)
		} else {
			result.Invitation = strings.TrimSuffix(patchInviteSentence(invitationLang, result.ReviewCode, paths, result.Nearby), "\n")
		}
		result.ReviewCode = ""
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
		if n, err := writeOnceReceipt(out, []byte(line)); err != nil || n != len(line) {
			return errPatchOutput
		}
		return nil
	}
	return scope.writeJSON(out, result)
}

func (s patchScope) writeJSON(out io.Writer, result any) error {
	data, err := json.Marshal(result)
	if err != nil {
		return s.lostReceipt(false)
	}
	if n, err := writeOnceReceipt(out, append(data, '\n')); err != nil || n != len(data)+1 {
		// A complete JSON value without the newline is still usable.
		return s.lostReceipt(n >= len(data))
	}
	return nil
}
