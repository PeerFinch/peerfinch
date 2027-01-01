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

const onceConfigHint = " Check that all chats use the same computer, private login and configuration directory. Reinstalling cannot join different directories. Do not copy data, change permissions or resend"

var (
	errOnceInput        = errors.New("use once ask --lang en|zh [--helpers | --two | [--follow-up] [--keep-here]], read or reply [--helper B|C], follow, next [--wait 1..60], result [--follow-up] [--with-question] [--wait 1..300], here [--follow-up] [--with-question], cleanup [--before MS] or forget [--here] with --approved last. Use JSON stdin except for cleanup")
	errOnceText         = errors.New("use an approved one-line summary of 1 to 4096 UTF-8 bytes. Leave out codes, secrets, paths and pasted changes")
	errOnceLocal        = errors.New("cannot verify this local question. Check the original chat, local code and 24-hour access period." + onceConfigHint)
	errOnceStore        = errors.New("cannot use the private local question folder." + onceConfigHint)
	errOnceReviewCode   = errors.New("send only the private code from the invitation as review_code on JSON stdin. For once next use the code from the original two-question invitation")
	errOnceResultCode   = errors.New("use the asking chat's private result_code on JSON stdin. The invitation cannot replace it. A follow-up always needs that receipt. For previously approved lookup see peerfinch guide once-here. Do not repeat ask")
	errOncePairChat     = errors.New("each chat needs one stable host-provided chat ID for a follow-up. Check that Codex or Claude Code can identify each original chat. Do not copy or invent IDs")
	errOnceDone         = errors.New("this question already has an answer. Check the result in the original chat")
	errOnceFirstDone    = errors.New("the first question already has an answer. Do not reply again. On the owner's request check once next without --wait here with the original review_code")
	errOnceFollowDone   = errors.New("the follow-up already has an answer. Do not reply again. In the original asking chat check once result --follow-up without --wait")
	errOnceOutput       = errors.New("could not return the local question receipt. The same chat can use read or result again with the original code")
	errOnceRemoved      = errors.New("could not return the invitation. The new question was removed. Discard any partial output")
	errOnceKept         = errors.New("could not confirm the invitation receipt. The question may still be saved. Do not repeat ask. Use the original result code if available")
	errOnceReplied      = errors.New("the answer was saved but the receipt failed. Do not repeat reply. Ask the original chat to check the result")
	errOnceFollowed     = errors.New("the follow-up was saved but the receipt failed. Do not repeat follow. Check result --follow-up in the original chat")
	errOnceFollowReply  = errors.New("the follow-up answer was saved but the receipt failed. Do not repeat reply. Ask the original chat to check result --follow-up")
	errOnceFollowResult = errors.New("could not return the follow-up result. Check result --follow-up again in the original chat. Do not repeat follow")
	errOnceNext         = errors.New("could not return the follow-up receipt. On request check next without --wait in the original reviewing chat")
	errOnceWaited       = errors.New("the one foreground wait was already used. On request check next without --wait in the original reviewing chat")
	errOncePair         = errors.New("a follow-up needs a two-question invitation and a saved first answer in the original chats. A single question cannot be extended. Do not resend")
	errOnceDuplicate    = errors.New("a follow-up was already saved. Check result --follow-up in the original chat. Do not repeat follow")
	errOnceForgotten    = errors.New("the local record was deleted but the receipt failed. No further action is needed")

	// Guard against common copy mistakes. Only the owner can determine
	// whether the summary itself is safe for the other chat.
	oncePrivateText = regexp.MustCompile(`(?i)[0-9a-f]{32}|pf1\.|PFH-[A-Z0-9]{4}(-[A-Z0-9]{4}){2}|` +
		`-----BEGIN [A-Z ]*PRIVATE KEY-----|bearer\s+\S+|AKIA[A-Z0-9]{16}|` +
		`(?:api[-_ ]?key|token|password|passwd|secret|密码|密钥|令牌)["']?\s*[:=：]|` +
		`\b(?:sk-|gh[pousr]_|github_pat_|xox[baprs]-)[a-z0-9_-]{8,}`)
)

type onceRequest struct {
	op, lang, actor, dir         string
	session                      string // Exact host digest for optional matching. Never use it to grant access.
	text, result, review, answer string
	helpers                      bool   // Two new subagents requested in A. Distinct from pasted invitations.
	helperSlot                   string // Explicit assignment, checked before a helper can claim or answer.
	two                          bool   // One question and two strictly separate reviewer slots.
	slotCode                     string // Until reply only, never persisted.
	followUp                     bool   // --follow-up on ask/result, or the two-question review prefix
	keepHere                     bool   // Explicit permission at creation, never inferred from a later lookup.
	withQuestion                 bool   // Explicit result opt-in by the original identifiable asker.
	followCode                   string // Second reply only. Never persisted.
	startWait                    bool   // Consume the one optional reviewer wait under the record lock.
	nextUntil                    time.Time
	cleanupBefore                int64 // Exclusive first-question timestamp, only for cleanup previews.
}

type onceResult struct {
	// Only an invited reviewer sees their own B or C label on read and reply.
	Slot string `json:"slot,omitempty"`
	// Only the owner reads these fields, and only for paired questions.
	Round         int              `json:"round,omitempty"`
	FollowUpState string           `json:"follow_up_state,omitempty"`
	State         string           `json:"state"`
	Invitations   *onceTwoInvites  `json:"invitations,omitempty"`
	Opinions      *onceTwoOpinions `json:"opinions,omitempty"`
	Invitation    string           `json:"invitation,omitempty"`
	ResultCode    string           `json:"result_code,omitempty"`
	Question      string           `json:"question,omitempty"`
	Text          string           `json:"text,omitempty"`
	AnswerCode    string           `json:"answer_code,omitempty"`
	ExpiresAt     int64            `json:"expires_at,omitempty"`
}

func onceInvitation(lang, review string) string {
	const guide = "https://peerfinch.com/once-review.md"
	if lang == "zh" {
		return "请按已核验的 PeerFinch 内置指南（guide once-review）或 " + guide + " 用本机码 " + review + " 只看这道题，直接回一次，指出一个风险和验证办法。不查文件，不转发此码。"
	}
	return "Use guide once-review in a verified PeerFinch client or " + guide + " with local code " + review + " to read this one question and reply once with a risk and a check. Use only the question. No files. Keep the code private."
}

func validOnceText(text string) bool {
	return validPatchText(text, nil) && strings.IndexFunc(text, func(r rune) bool { return !unicode.IsGraphic(r) }) < 0 &&
		!strings.Contains(text, "```") && !oncePrivateText.MatchString(text)
}

// No codes or text on the command line. Reject malformed flags and
// missing approval before reading anything from stdin.
func onceFlags(args []string) (onceRequest, time.Duration, error) {
	if len(args) < 2 || args[len(args)-1] != "--approved" {
		return onceRequest{}, 0, errOnceInput
	}
	q := onceRequest{op: args[0]}
	args = args[1 : len(args)-1]
	switch q.op {
	case "ask":
		if len(args) > 0 && args[len(args)-1] == "--keep-here" {
			q.keepHere = true
			args = args[:len(args)-1]
		}
		if len(args) == 3 && args[2] == "--helpers" && !q.keepHere {
			q.two, q.helpers = true, true
			args = args[:2]
		} else if len(args) == 3 && args[2] == "--two" {
			q.two = true
			args = args[:2]
		} else if len(args) == 3 && args[2] == "--follow-up" {
			q.followUp = true
			args = args[:2]
		}
		if len(args) == 2 && args[0] == "--lang" && (args[1] == "en" || args[1] == "zh") {
			q.lang = args[1]
			return q, 0, nil
		}
	case "cleanup":
		if len(args) > 0 && args[0] == "--two" {
			q.two = true
			args = args[1:]
		}
		if len(args) == 0 {
			return q, 0, nil
		}
		if len(args) == 2 && args[0] == "--before" {
			before, err := strconv.ParseInt(args[1], 10, 64)
			if err == nil && before > 0 && before <= time.Now().UnixMilli() && strconv.FormatInt(before, 10) == args[1] {
				q.cleanupBefore = before
				return q, 0, nil
			}
		}
	case "result", "next", "here":
		maxWait := 300
		if q.op == "next" {
			maxWait = 60
		} else {
			if q.op == "here" && len(args) > 0 && args[0] == "--two" {
				q.two = true
				args = args[1:]
			} else if len(args) > 0 && args[0] == "--follow-up" {
				q.followUp = true
				args = args[1:]
			}
			if len(args) > 0 && args[0] == "--with-question" {
				q.withQuestion = true
				args = args[1:]
			}
			if q.op == "here" && len(args) > 0 {
				return onceRequest{}, 0, errOnceInput
			}
		}
		if len(args) == 2 && args[0] == "--wait" {
			n, err := strconv.Atoi(args[1])
			if err == nil && n >= 1 && n <= maxWait && strconv.Itoa(n) == args[1] {
				return q, time.Duration(n) * time.Second, nil
			}
		}
		fallthrough
	case "read", "reply", "follow", "forget":
		if (q.op == "read" || q.op == "reply") && len(args) == 2 && args[0] == "--helper" && (args[1] == "B" || args[1] == "C") {
			q.two, q.helpers, q.helperSlot = true, true, args[1]
			return q, 0, nil
		}
		if q.op == "forget" && (len(args) == 1 || len(args) == 2 && args[1] == "--two") && args[0] == "--here" {
			q.two = len(args) == 2
			q.op = "forget-here"
			return q, 0, nil
		}
		if len(args) == 0 {
			return q, 0, nil
		}
	}
	return onceRequest{}, 0, errOnceInput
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
		if q.two {
			q.result = "PFOT-" + randomID()
		} else {
			q.result = "PFOR-" + randomID()
		}
	case "read", "next":
		q.review = v["review_code"]
		q.followUp = validPatchCode(q.review, "PFO2-")
		if len(f) != 1 || !f.only("review_code") {
			return errOnceInput
		}
		if q.op == "read" && strings.HasPrefix(q.review, "PFOV-") {
			return q.parseTwoSlot(q.review)
		}
		if q.helpers || !q.followUp && (q.op == "next" || !validPatchCode(q.review, "PFOQ-")) {
			return errOnceReviewCode
		}
	case "reply":
		if len(f) != 2 || !f.only("answer_code", "text") {
			return errOnceInput
		}
		q.answer = v["answer_code"]
		if strings.HasPrefix(q.answer, "PFOX-") {
			if err := q.parseTwoSlot(q.answer); err != nil {
				return err
			}
		} else if q.helpers {
			return errOnceInput
		} else if !validPatchCode(q.answer, "PFOA-") {
			locator, proof, ok := strings.Cut(strings.TrimPrefix(q.answer, "PFOB-"), "-")
			if !strings.HasPrefix(q.answer, "PFOB-") || !ok || !validID.MatchString(locator) || !validID.MatchString(proof) {
				return errOnceInput
			}
			q.followCode, q.answer = q.answer, "PFOA-"+locator
		}
	case "follow", "result", "forget":
		required := []string{"result_code"}
		if q.op == "follow" {
			required = append(required, "text")
		}
		if len(f) != len(required) || !f.only(required...) {
			return errOnceInput
		}
		q.two = q.op != "follow" && !q.followUp && validPatchCode(v["result_code"], "PFOT-")
		if !q.two && !validPatchCode(v["result_code"], "PFOR-") {
			return errOnceResultCode
		}
		q.result = v["result_code"]
	}
	q.text = v["text"]
	if (q.op == "ask" || q.op == "reply" || q.op == "follow") && !validOnceText(q.text) {
		return errOnceText
	}
	// The narrow codes locate the same record without exposing the
	// result code. An answer also requires a claim saved by read.
	if q.result != "" && q.two {
		q.answer = "PFOA-" + hash([]byte("PeerFinch once two v1\n" + q.result))[:32]
		return nil
	}
	if q.result != "" {
		prefix := "PFOQ-"
		if q.op == "ask" && q.followUp {
			prefix = "PFO2-"
		}
		q.review = prefix + hash([]byte("PeerFinch once review v1\n" + q.result))[:32]
	}
	if q.review != "" {
		// The original result code must still locate either record for
		// result and forget. Verify the invitation type under the lock.
		q.answer = "PFOA-" + hash([]byte("PeerFinch once answer v1\nPFOQ-" + q.review[5:]))[:32]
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
	q, wait, err := onceFlags(args)
	if err != nil || in == nil || out == nil {
		return errOnceInput
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	q.actor = onceActor()
	q.session = onceSession()
	if q.op == "here" || q.keepHere || q.op == "cleanup" || q.op == "forget-here" {
		if q.actor == "" || q.actor == patchUnbound {
			return errOnceHereChat
		}
		switch q.op {
		case "here":
			return q.readHere(ctx, in, out)
		case "cleanup", "forget-here":
			return q.cleanupHere(ctx, in, out)
		}
	}
	// Explain missing chat support before reading a first question. This
	// check uses only the requested mode, never a saved record or identity.
	if q.two && (q.actor == "" || q.actor == patchUnbound) {
		return errOnceTwoChat
	}
	if q.op == "ask" && q.followUp && (q.actor == "" || q.actor == patchUnbound) {
		return errOncePairChat
	}
	// A code alone must never add the question to an unbound result.
	if q.actor == "" || q.withQuestion && q.actor == patchUnbound {
		return errOnceLocal
	}
	if err := q.parse(in); err != nil {
		return err
	}
	if q.two && q.actor == patchUnbound {
		return errOnceTwoChat
	}
	// The two-question prefix alone tells an unbound reviewer that their
	// chat must supply an ID. Do not look up the invitation to explain this.
	if (q.op == "read" || q.op == "next") && q.followUp && q.actor == patchUnbound {
		return errOncePairChat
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
		// main treats listener cancellation as success. An interrupted
		// two-opinion wait returned no snapshot and must never count as one.
		if q.two && q.op == "result" && errors.Is(err, context.Canceled) {
			return errOnceOutput
		}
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
		if q.followCode != "" {
			return errOnceFollowReply
		}
		return errOnceReplied
	case "follow":
		return errOnceFollowed
	case "next":
		return errOnceNext
	case "result":
		if q.followUp {
			return errOnceFollowResult
		}
		return errOnceOutput
	case "forget":
		return errOnceForgotten
	default:
		return errOnceOutput
	}
}
