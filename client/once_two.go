package main

import (
	"errors"
	"strings"
)

var errOnceTwoChat = errors.New("two opinions need three distinct chats with stable host-provided chat IDs. Do not invent IDs or reuse an invitation")

type onceTwoInvites struct {
	B string `json:"b"`
	C string `json:"c"`
}

type onceOpinion struct {
	State string `json:"state"`
	Text  string `json:"text,omitempty"`
}

type onceTwoOpinions struct {
	B        onceOpinion `json:"b"`
	C        onceOpinion `json:"c"`
	Answered int         `json:"answered"`
	SameText bool        `json:"same_text,omitempty"`
}

// Each invitation contains the shared locator and just one slot's code.
// Bind reply to that invitation. Store only the digest of each reply code.
// The owner's receipt alone can reconstruct both for failed-output cleanup.
func (q onceRequest) twoReview(slot string) string {
	return "PFOV-" + strings.TrimPrefix(q.answer, "PFOA-") + "-" + hash([]byte("PeerFinch once invite " + slot + " v1\n" + q.result))[:32]
}

func twoReply(review string) string {
	locator, _, _ := strings.Cut(strings.TrimPrefix(review, "PFOV-"), "-")
	return "PFOX-" + locator + "-" + hash([]byte("PeerFinch once reply v1\n" + review))[:32]
}

func (q *onceRequest) parseTwoSlot(code string) error {
	_, body, _ := strings.Cut(code, "-")
	locator, proof, ok := strings.Cut(body, "-")
	if !ok || !validID.MatchString(locator) || !validID.MatchString(proof) {
		return errOnceInput
	}
	q.two, q.answer, q.slotCode = true, "PFOA-"+locator, code
	if q.op == "read" {
		q.slotCode = twoReply(code)
	}
	return nil
}

func (q onceRequest) newRecord(created int64) onceRecord {
	r := onceRecord{Created: created, Owner: q.actor, Question: q.text, Pair: q.followUp, KeepHere: q.keepHere}
	if q.two {
		r.Helpers = q.helpers
		r.ClaimB = hash([]byte(twoReply(q.twoReview("B"))))
		r.ClaimC = hash([]byte(twoReply(q.twoReview("C"))))
	}
	return r
}

func (r onceRecord) validTwo() bool {
	if r.ClaimB == "" {
		return !r.Helpers && r.ClaimC == "" && r.ReviewerC == "" && r.AnswerC == ""
	}
	return !r.Pair && !(r.Helpers && r.KeepHere) && r.Owner != patchUnbound && r.Reviewer != patchUnbound &&
		validHash.MatchString(r.ClaimB) && validHash.MatchString(r.ClaimC) && r.ClaimB != r.ClaimC &&
		(r.ReviewerC == "" || validHash.MatchString(r.ReviewerC) && r.ReviewerC != r.Owner && r.ReviewerC != r.Reviewer) &&
		(r.AnswerC == "" || r.ReviewerC != "" && validOnceText(r.AnswerC))
}

func (q onceRequest) twoInvitation(slot string) string {
	code := q.twoReview(slot)
	if q.helpers {
		// No question, project path, sibling invitation or result code in this task.
		// The host chooses how to start the two workers and must keep them separate.
		if q.lang == "zh" {
			return "你是复核人 " + slot + "。仅限用户授权新建的两个独立子 Agent 之一。按已核验的 PeerFinch 内置指南 guide helper 复核一个问题，只回答一次。不要查项目。只向主对话返回状态。私下使用本机邀请 " + code
		}
		return "Reviewer " + slot + ". Only in one of two fresh subagents requested by the owner. Use verified PeerFinch guide helper for one question and one answer. No project access. Report only status to the parent. Private local invite " + code
	}
	const guide = "https://peerfinch.com/once-opinion.md"
	if q.lang == "zh" {
		notice := ""
		if q.keepHere {
			notice = "原提问对话可按题找回两份意见，限 24 小时。"
		}
		return "邀请 " + slot + "。请按已核验的 PeerFinch 内置指南（guide once-opinion）或 " + guide + " 用本机码 " + code + " 只看题面，独立回一次，指出一个风险和验证办法。不查文件，不转发。" + notice
	}
	notice := ""
	if q.keepHere {
		notice = " The asking chat can look up both answers by question for 24 hours."
	}
	return "Invitation " + slot + ". Use guide once-opinion in a verified PeerFinch client or " + guide + " with local code " + code + " to read just this question and reply once with one risk and a check. No files. Keep private." + notice
}

func (q onceRequest) twoResult(r onceRecord, expires int64) onceResult {
	o := onceTwoOpinions{
		B: onceOpinion{onceAnswerState(r.Answer, r.Reviewer != ""), r.Answer},
		C: onceOpinion{onceAnswerState(r.AnswerC, r.ReviewerC != ""), r.AnswerC},
	}
	result := onceResult{State: "waiting", Opinions: &o, ExpiresAt: expires}
	switch {
	case r.Answer != "" && r.AnswerC != "":
		result.State, o.Answered, o.SameText = "answered", 2, r.Answer == r.AnswerC
	case r.Answer != "" || r.AnswerC != "":
		result.State, o.Answered = "partial", 1
	case r.Reviewer != "" || r.ReviewerC != "":
		result.State = "opened"
	}
	if q.withQuestion {
		result.Question = r.Question
	}
	return result
}

// Called under the ordinary once lock. Distinct slot codes and host sessions
// protect against accidental reuse. Neither is proof of a model or person.
func (q onceRequest) stepTwo(r onceRecord, expires int64) (onceResult, error) {
	var result onceResult
	switch q.op {
	case "ask":
		result = onceResult{State: "waiting", ResultCode: q.result, ExpiresAt: expires,
			Invitations: &onceTwoInvites{B: q.twoInvitation("B"), C: q.twoInvitation("C")}}
	case "result", "forget":
		if q.actor != r.Owner {
			return onceResult{}, errOnceLocal
		}
		if q.op == "result" {
			return q.twoResult(r, expires), nil
		}
		if err := q.removeQuestion(r, onceRecordID(q.answer)); err != nil {
			return onceResult{}, err
		}
		return onceResult{State: "forgotten"}, nil
	case "read", "reply":
		var reviewer, other, answer *string
		switch hash([]byte(q.slotCode)) {
		case r.ClaimB:
			result.Slot = "B"
			reviewer, other, answer = &r.Reviewer, &r.ReviewerC, &r.Answer
		case r.ClaimC:
			result.Slot = "C"
			reviewer, other, answer = &r.ReviewerC, &r.Reviewer, &r.AnswerC
		default:
			return onceResult{}, errOnceLocal
		}
		// Ordinary mail or a pasted invitation cannot be used as a
		// subagent task. Check both mode and assigned role before claiming.
		// Session IDs distinguish chats. They cannot attest host isolation.
		if r.Helpers != q.helpers || r.Helpers && q.helperSlot != result.Slot {
			return onceResult{}, errOnceLocal
		}
		// An unclaimed slot can be opened only by read. A bound slot
		// stays with its original reviewer even if output was interrupted.
		if q.actor == r.Owner || q.actor == *other || *reviewer != "" && *reviewer != q.actor || q.op == "reply" && *reviewer == "" {
			return onceResult{}, errOnceLocal
		}
		if *answer != "" {
			return onceResult{}, errOnceDone
		}
		if q.op == "read" {
			result.State, result.Text, result.AnswerCode, result.ExpiresAt = "question", r.Question, q.slotCode, expires
			if *reviewer != "" {
				return result, nil
			}
			*reviewer = q.actor
		} else {
			*answer, result.State = q.text, "answered"
		}
	default:
		return onceResult{}, errOnceInput
	}
	return q.commitOnce(r, result)
}
