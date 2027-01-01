package main

import (
	"strings"
	"time"
)

func oncePairInvitation(lang, review string) string {
	const guide = "https://peerfinch.com/once-pair.md"
	if lang == "zh" {
		return "请按已核验的 PeerFinch 内置指南（guide once-pair）或 " + guide + " 用本机码 " + review + " 回答首题，再在前台等一次，最多 60 秒。只接原对话的一次追问，每题只回一次。只看题面，不查文件，不转发此码。"
	}
	return "Use guide once-pair in a verified PeerFinch client or " + guide + " with local code " + review + " to answer the first question, then wait once in the foreground for up to 60 seconds for one follow-up from the same chat. Reply once per question. Use only the question. No files. Keep the code private."
}

func (r onceRecord) validPair(now int64) bool {
	if !r.Pair {
		return !r.Waited && r.FollowAt == 0 && r.FollowQuestion == "" && !r.FollowRead && r.FollowAnswer == ""
	}
	if r.Owner == patchUnbound || r.Reviewer == patchUnbound || r.Waited && r.Answer == "" {
		return false
	}
	if r.FollowQuestion == "" {
		return r.FollowAt == 0 && !r.FollowRead && r.FollowAnswer == ""
	}
	return r.FollowAt >= r.Created && r.FollowAt < r.Created+patchTTL && r.FollowAt <= now &&
		r.Answer != "" && validOnceText(r.FollowQuestion) &&
		(r.FollowAnswer == "" || r.FollowRead && validOnceText(r.FollowAnswer))
}

// The first, now spent, answer locator keeps both rounds in one atomic
// record. Bind the second receipt to the exact claim, independently of
// whether the reviewer waited. Never put a role code in the record.
func (r onceRecord) secondReceipt(answer string) string {
	r.Waited, r.FollowAnswer = false, ""
	proof := r.digest("PeerFinch once follow answer v1\n" + answer)
	return "PFOB-" + strings.TrimPrefix(answer, "PFOA-") + "-" + proof[:32]
}

// Called under the store lock after checking the original actors and lease.
// A timeout spends the optional wait, never the right to pick up manually.
func (q onceRequest) advance(r *onceRecord, expires int64) (onceResult, error) {
	waiting := onceResult{State: "waiting", ExpiresAt: expires}
	if q.op == "follow" {
		if r.FollowQuestion != "" {
			return onceResult{}, errOnceDuplicate
		}
		r.FollowAt = time.Now().UnixMilli()
		if r.FollowAt < r.Created || r.FollowAt >= expires {
			return onceResult{}, errOnceLocal
		}
		r.FollowQuestion = q.text
		return waiting, nil
	}
	if r.FollowAnswer != "" {
		return onceResult{}, errOnceFollowDone
	}
	if q.startWait {
		if r.Waited || r.FollowRead {
			return onceResult{}, errOnceWaited
		}
		r.Waited = true
	}
	// The final poll may run just after its deadline. Only open a question
	// saved before it, including arrivals in the last polling interval.
	if r.FollowQuestion == "" || !q.nextUntil.IsZero() && r.FollowAt >= q.nextUntil.UnixMilli() {
		return waiting, nil
	}
	r.FollowRead = true
	return onceResult{State: "question", Text: r.FollowQuestion, AnswerCode: r.secondReceipt(q.answer), ExpiresAt: expires}, nil
}
