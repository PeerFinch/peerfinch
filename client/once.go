package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var (
	errOnceInput     = errors.New("use once ask --lang en|zh, read, reply, result [--wait 1..300] or forget with --approved last. Supply only that operation's JSON fields on stdin")
	errOnceText      = errors.New("use an approved one-line summary of 1 to 4096 UTF-8 bytes. Leave out codes, secrets, paths and pasted changes")
	errOnceLocal     = errors.New("cannot verify this local question. Check the original chat, local code and 24-hour access period")
	errOnceStore     = errors.New("cannot use the private local question folder")
	errOnceDone      = errors.New("this question already has an answer. Check the result in the original chat")
	errOnceOutput    = errors.New("could not return the local question receipt. The same chat can use read or result again with the original code")
	errOnceRemoved   = errors.New("could not return the invitation. The new question was removed. Discard any partial output")
	errOnceKept      = errors.New("could not confirm the invitation receipt. The question may still be saved. Do not repeat ask. Use the original result code if available")
	errOnceReplied   = errors.New("the answer was saved but the receipt failed. Do not repeat reply. Ask the original chat to check the result")
	errOnceForgotten = errors.New("the local record was deleted but the receipt failed. No further action is needed")

	// Guard against common copy mistakes. Only the owner can determine
	// whether the summary itself is safe for the other chat.
	oncePrivateText = regexp.MustCompile(`(?i)[0-9a-f]{32}|pf1\.|PFH-[A-Z0-9]{4}(-[A-Z0-9]{4}){2}|` +
		`-----BEGIN [A-Z ]*PRIVATE KEY-----|bearer\s+\S+|AKIA[A-Z0-9]{16}|` +
		`(?:api[-_ ]?key|token|password|passwd|secret|密码|密钥|令牌)["']?\s*[:=：]|` +
		`\b(?:sk-|gh[pousr]_|github_pat_|xox[baprs]-)[a-z0-9_-]{8,}`)
)

type onceRequest struct {
	op, lang, actor, dir         string
	text, result, review, answer string
}

type onceResult struct {
	State      string `json:"state"`
	Invitation string `json:"invitation,omitempty"`
	ResultCode string `json:"result_code,omitempty"`
	Text       string `json:"text,omitempty"`
	AnswerCode string `json:"answer_code,omitempty"`
	ExpiresAt  int64  `json:"expires_at,omitempty"`
}

func onceInvitation(lang, review string) string {
	const guide = "https://peerfinch.com/once-review.md"
	if lang == "zh" {
		return "请按 " + guide + " 用本机码 " + review + " 只看这道题，直接回一次，指出一个风险和验证办法。不查文件，不转发此码。"
	}
	return "Use " + guide + " with local code " + review + " to read this one question and reply once with a risk and a check. Use only the question. No files. Keep the code private."
}

func validOnceText(text string) bool {
	return validPatchText(text, nil) && strings.IndexFunc(text, func(r rune) bool { return !unicode.IsGraphic(r) }) < 0 &&
		!strings.Contains(text, "```") && !oncePrivateText.MatchString(text)
}

// No codes or text on the command line. Reject malformed flags and
// missing approval before reading anything from stdin.
func onceFlags(args []string) (string, time.Duration, error) {
	if len(args) < 2 || args[len(args)-1] != "--approved" {
		return "", 0, errOnceInput
	}
	switch args[0] {
	case "ask":
		if len(args) == 4 && args[1] == "--lang" && (args[2] == "en" || args[2] == "zh") {
			return args[2], 0, nil
		}
	case "read", "reply", "result", "forget":
		if len(args) == 2 {
			return "", 0, nil
		}
		if args[0] == "result" && len(args) == 4 && args[1] == "--wait" {
			n, err := strconv.Atoi(args[2])
			if err == nil && n >= 1 && n <= 300 && strconv.Itoa(n) == args[2] {
				return "", time.Duration(n) * time.Second, nil
			}
		}
	}
	return "", 0, errOnceInput
}

func (q *onceRequest) parse(in io.Reader) error {
	const limit = 6*patchTextLimit + 1024
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	var v map[string]string
	f := strictInputFields(data, limit, &v)
	if err != nil || f == nil {
		return errOnceInput
	}
	switch q.op {
	case "ask":
		if len(f) != 1 || !f.only("text") {
			return errOnceInput
		}
		q.result = "PFOR-" + randomID()
	case "read":
		if len(f) != 1 || !f.only("review_code") || !validPatchCode(v["review_code"], "PFOQ-") {
			return errOnceInput
		}
		q.review = v["review_code"]
	case "reply":
		if len(f) != 2 || !f.only("answer_code", "text") || !validPatchCode(v["answer_code"], "PFOA-") {
			return errOnceInput
		}
		q.answer = v["answer_code"]
	case "result", "forget":
		if len(f) != 1 || !f.only("result_code") || !validPatchCode(v["result_code"], "PFOR-") {
			return errOnceInput
		}
		q.result = v["result_code"]
	}
	q.text = v["text"]
	if (q.op == "ask" || q.op == "reply") && !validOnceText(q.text) {
		return errOnceText
	}
	// The narrow codes locate the same record without exposing the
	// result code. An answer also requires a claim saved by read.
	if q.result != "" {
		q.review = "PFOQ-" + hash([]byte("PeerFinch once review v1\n" + q.result))[:32]
	}
	if q.review != "" {
		q.answer = "PFOA-" + hash([]byte("PeerFinch once answer v1\n" + q.review))[:32]
	}
	return nil
}

// UUID spelling must not turn a chat into its own reviewer.
func onceActor() string {
	chat, state := inspectChat("")
	if state == sessionNone {
		return patchUnbound
	}
	if state != sessionSingle {
		return ""
	}
	chat.Session = strings.ToLower(chat.Session)
	return chat.digest()
}

func onceCommand(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	lang, wait, err := onceFlags(args)
	if err != nil || in == nil || out == nil {
		return errOnceInput
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	q := onceRequest{op: args[0], lang: lang, actor: onceActor()}
	if q.actor == "" {
		return errOnceLocal
	}
	if err := q.parse(in); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if q.actor != onceActor() {
		return errOnceLocal
	}
	q.dir, err = onceDir(q.op == "ask")
	if err != nil {
		return err
	}
	result, err := q.run(ctx, wait)
	if err != nil {
		return err
	}
	data, err := json.Marshal(result)
	if err != nil {
		return q.lostReceipt(result, false)
	}
	if n, err := writeOnceReceipt(out, append(data, '\n')); err != nil || n != len(data)+1 {
		// Even without the newline the caller can have a usable receipt.
		return q.lostReceipt(result, n >= len(data))
	}
	return nil
}

func (q onceRequest) lostReceipt(result onceResult, complete bool) error {
	if q.actor != onceActor() {
		return errOnceLocal
	}
	switch q.op {
	case "ask":
		if !complete && q.removeUnclaimed(result) {
			return errOnceRemoved
		}
		return errOnceKept
	case "reply":
		return errOnceReplied
	case "forget":
		return errOnceForgotten
	default:
		return errOnceOutput
	}
}
