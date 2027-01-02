package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"
)

var errAskHereUsage = errors.New("use as SELF ask @HANDLE --approved with pair from ready --for, exact approved text and wait_for_reply from 1 to 60. Only follow_up_to may be added. No mail queued")
var errAskHereUnavailable = errors.New("cannot confirm the same pair and active receiving chat. No mail queued. Check ready --for with the original handle. Do not use another route")

type hereQuestion struct {
	Pair      string      `json:"pair"`
	InboxPair string      `json:"inbox_pair,omitempty"`
	Text      string      `json:"text"`
	Wait      waitSeconds `json:"wait_for_reply"`
	Follow    messageRef  `json:"follow_up_to"`
}

// A convenience for a new owner-approved text question between two bound
// local agents. Never infer an alias, start a listener, switch to a remote
// agent or turn a review, task or reply into an ordinary question.
func (p *Profile) askHere(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	inbox := len(args) >= 2 && args[1] == "--inbox"
	usage, count := errAskHereUsage, 2
	if inbox {
		usage, count = errAskInboxUsage, 3
	}
	if len(args) != count || args[count-1] != "--approved" || !strings.HasPrefix(args[0], "@") || !handle.MatchString(args[0][1:]) || in == nil {
		return usage
	}
	const limit = MaxText*6 + 4096
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil {
		return usage
	}
	var q hereQuestion
	fields := strictInputFields(data, limit, &q)
	if fields == nil || strings.TrimSpace(q.Text) == "" || len(q.Text) > MaxText || strings.HasPrefix(q.Text, groupPrefix) {
		return usage
	}
	if inbox {
		if !fields.only("inbox_pair", "text", "wait_for_reply") || q.Wait != 1 || !validID.MatchString(q.InboxPair) {
			return errAskInboxUsage
		}
		before := p.previewBeforeWait(q.Wait)
		entry, err := p.queueHere(ctx, args[0][1:], q)
		if err != nil {
			return err
		}
		// Both ordinary receivers were already running. Unlike a general CLI
		// send, never take over a receiver that stops while awaiting its receipt.
		wait, cancel := context.WithTimeout(ctx, 30*time.Second)
		entry = p.waitForReceipt(wait, entry, time.After(1800*time.Millisecond))
		cancel()
		return p.writeQuestionResult(ctx, entry, before, p.sendResult(ctx, entry, q.Wait), out)
	}
	if !fields.only("pair", "text", "wait_for_reply", "follow_up_to") || q.Wait == 0 ||
		!validID.MatchString(q.Pair) || fields["follow_up_to"] != nil && !validID.MatchString(string(q.Follow)) {
		return errAskHereUsage
	}
	config, err := currentRoute()
	if err != nil {
		return err
	}
	before := p.previewBeforeWait(q.Wait)
	entry, err := p.queueHere(ctx, args[0][1:], q)
	if err != nil {
		return err
	}
	return p.writeSendResult(ctx, config, entry, before, q.Wait, q.Follow, out)
}

func (p *Profile) queueHere(ctx context.Context, peer string, q hereQuestion) (Entry, error) {
	unlock, err := waitWriteLock(ctx, p.tryReplyLocks)
	if err != nil {
		return Entry{}, err
	}
	defer unlock()
	// Recheck after stdin and lock contention. The pair is a match check,
	// neither an automatic permission nor a promise of host delivery.
	inbox := q.InboxPair != ""
	now, err := p.probeQuestion(ctx, peer, "", inbox)
	same := err == nil && now.SelfPin == hash(p.card().Key) && now.Peer == peer && validHash.MatchString(now.PeerPin)
	if inbox {
		if !same || now.State != "inbox" || now.InboxPair != q.InboxPair || q.Pair != "" || q.Wait != 1 || q.Follow != "" {
			return Entry{}, errAskInboxUnavailable
		}
	} else if !same || now.State != "ready" || now.Pair != q.Pair {
		return Entry{}, errAskHereUnavailable
	}
	if q.Follow != "" {
		return p.queueFollowLocked(ctx, SendInput{To: now.To, Text: q.Text, FollowUpTo: q.Follow, WaitForReply: q.Wait}, now.PeerPin)
	}
	return p.queueMessageMode(peer, now.PeerPin, q.Text, "", func(string) ([]Attachment, error) {
		// Neither the other receiver nor its contacts are under the sender's
		// locks. Recheck after the outbox scan, before recording the question.
		if inbox {
			if fresh, err := p.probeQuestion(ctx, peer, "", true); err != nil || fresh != now {
				return nil, errAskInboxUnavailable
			}
		}
		return nil, ctx.Err()
	}, 0, messageMode{chatSend: true, asked: true, readyQuestion: true})
}
