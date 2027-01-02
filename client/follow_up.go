package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// This is a read of one agent's saved work. It never consumes preview IDs,
// asks the network who is online, decides an approval or opens a project.
type followInput struct {
	Questions  bool       `json:"questions,omitempty" jsonschema:"Include direct sends with wait_for_reply from v0.33 onward. Filter by original send time. Report only verified linked replies. Separate messages may also answer."`
	GroupNames bool       `json:"group_names,omitempty" jsonschema:"Only if the owner requests group names. Include the verified current names of matching groups on their posts and tasks. Match by group_id even when names repeat."`
	Peer       messageRef `json:"peer,omitempty" jsonschema:"Optional exact @handle or unique local contact alias. Omit to check all current contacts of this agent."`
	Since      int64      `json:"since,omitempty" jsonschema:"Optional inclusive Unix time in milliseconds for direct activity, group mentions and replies, accepted short reviews and task updates. Omit to include older open work."`
	After      messageRef `json:"after,omitempty" jsonschema:"Copy next_after from the last page using the same agent, peer, since, questions and group_names. Restart the list if it changed."`
}

type followCheck struct {
	ID       string `json:"id"`
	Peer     string `json:"peer"`
	Role     string `json:"role"`
	State    string `json:"state"`
	Next     string `json:"next"`
	Delivery string `json:"delivery,omitempty"`
	Reply    string `json:"reply_id,omitempty"`
	Updated  int64  `json:"updated"`
}
type followDelivery struct {
	Earlier       bool   `json:"sent_before_since,omitempty"`
	LinkedReplies int    `json:"linked_reply_count,omitempty"`
	LastReply     string `json:"latest_reply_id,omitempty"`
	ID            string `json:"id"`
	Peer          string `json:"peer"`
	Direction     string `json:"direction"`
	Files         int    `json:"files"`
	ReplyTo       string `json:"reply_to,omitempty"`
	State         string `json:"state"`
	Next          string `json:"next,omitempty"`
	Updated       int64  `json:"updated"`
}

// Ordinary messages do not have a reliable "needs reply" signal. Keep a
// count with the handle, never infer intent from the body or a missing link.
type followContact struct {
	Peer         string `json:"peer"`
	DisplayName  string `json:"display_name,omitempty"`
	Received     int    `json:"received"`
	Sent         int    `json:"sent"`
	Unconfirmed  int    `json:"unconfirmed"`
	Stopped      int    `json:"stopped"`
	LastReceived string `json:"last_received_id,omitempty"`
	LastSent     string `json:"last_sent_id,omitempty"`
	Updated      int64  `json:"updated"`
	in, out      mailRow
}
type followTotals struct {
	QuestionsWithReply int `json:"questions_with_linked_reply,omitempty"`
	Questions          int `json:"questions,omitempty"`
	NoLinkedReply      int `json:"delivered_without_linked_reply,omitempty"`
	RepliedSends       int `json:"replied_sends,omitempty"`
	LinkedReplies      int `json:"linked_replies,omitempty"`
	GroupPosts         int `json:"group_posts,omitempty"`
	IncomingApprovals  int `json:"incoming_approvals"`
	Reviews            int `json:"reviews"`
	Checks             int `json:"checks"`
	Deliveries         int `json:"deliveries"`
	Contacts           int `json:"contacts"`
	Tasks              int `json:"tasks"`
	Received           int `json:"received"`
	Sent               int `json:"sent"`
	Unconfirmed        int `json:"unconfirmed"`
	Stopped            int `json:"stopped"`
}
type followResult struct {
	Questions           []followWaitedQuestion `json:"questions,omitempty"`
	RepliedSends        []followRepliedSend    `json:"replied_sends,omitempty"`
	GroupPosts          []followGroupPost      `json:"group_posts,omitempty"`
	Source              string                 `json:"source_notice"`
	Self                string                 `json:"self"`
	Since               int64                  `json:"since,omitempty"`
	DirectoryUnverified bool                   `json:"directory_unverified,omitempty"`
	Totals              followTotals           `json:"totals"`
	Reviews             []followReview         `json:"reviews"`
	Checks              []followCheck          `json:"checks"`
	Tasks               []followTask           `json:"tasks"`
	Deliveries          []followDelivery       `json:"deliveries"`
	Contacts            []followContact        `json:"contacts"`
	NextAfter           string                 `json:"next_after,omitempty"`
	Running             *bool                  `json:"endpoint_running,omitempty"`
}

const followNotice = "Local records for this agent only. Tasks are open assignments or shared work. Reviews include accepted invitations and saved named questions until expiry. Use review read with the verified peer and question_id. A pending pairing still needs its original invitation. Review messages also count as direct activity. Check answers refer to an earlier revision. Verify the current file only with permission. Deliveries include direct files and unresolved outgoing mail. Contact counts cover ordinary direct mail including replies and files, excluding checks. Sent means confirmed delivery. Queued, waiting and stopped sends are separate. A reply in this window can bring back an earlier file. Only explicit linked replies in the window count. A separate reply is possible. Incoming approvals count unexpired offers by handle only. Check pending separately before any decision. They are not yet mail or tasks. No bodies, unread status or judgments about who owes a reply. Use received history for older messages. Names are labels. Use handles if names repeat. Nothing here authorizes action."

var (
	errFollowUse      = errors.New("use follow-up [PEER] [--since UNIX_MS] [--group-names] [--questions] [--after CURSOR] on this named agent")
	errFollowIdentity = errors.New("return to the original chat or remember the owner-confirmed identity here first")
	errFollowCursor   = errors.New("this list or its filters changed. Read follow-up again without after")
	errFollowData     = errors.New("could not verify the saved activity. Check this agent's local records before retrying")
)

func (p *Profile) followIdentity() error {
	if p.owner == "" {
		return errFollowIdentity
	}
	if os.Getenv("CLAUDE_CODE_SESSION_ID") == "" && os.Getenv("CODEX_THREAD_ID") == "" {
		return nil
	}
	t, err := localChat(true)
	if err != nil {
		return err
	}
	linked, err := t.identity()
	if err != nil {
		return err
	}
	if linked == nil {
		return errFollowIdentity
	}
	if linked.self.Name != p.self.Name || !linked.card().Key.Equal(p.card().Key) {
		return errChatConflict
	}
	return nil
}

func (p *Profile) followCommand(ctx context.Context, args []string, out io.Writer) error {
	var f followInput
	if len(args) != 0 && !strings.HasPrefix(args[0], "--") {
		if args[0] == "" {
			return errFollowUse
		}
		f.Peer = messageRef(args[0])
		args = args[1:]
	}
	for len(args) != 0 {
		if args[0] == "--questions" {
			if f.Questions {
				return errFollowUse
			}
			f.Questions = true
			args = args[1:]
			continue
		}
		if args[0] == "--group-names" {
			if f.GroupNames {
				return errFollowUse
			}
			f.GroupNames = true
			args = args[1:]
			continue
		}
		if len(args) < 2 || args[1] == "" {
			return errFollowUse
		}
		switch args[0] {
		case "--since":
			n, err := strconv.ParseInt(args[1], 10, 64)
			if f.Since != 0 || err != nil || n <= 0 {
				return errFollowUse
			}
			f.Since = n
		case "--after":
			if f.After != "" {
				return errFollowUse
			}
			f.After = messageRef(args[1])
		default:
			return errFollowUse
		}
		args = args[2:]
	}
	result, err := p.followUp(ctx, f)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

// Saved work can disappear from the view when a directory lease expires.
// Check for a device link even on an empty page. Do not open a session,
// refresh the account or enumerate old contacts to estimate missing work.
func (p *Profile) localDirectoryUnverified(a ownerAccount) bool {
	if p.owner == "" || a.directory != nil {
		return false
	}
	_, err := os.Lstat(filepath.Join(p.owner, credentialPath))
	return !os.IsNotExist(err)
}

func (p *Profile) followUp(ctx context.Context, f followInput) (followResult, error) {
	var empty followResult
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if f.Since < 0 || f.Since > time.Now().UnixMilli() || len(f.After) > 80 {
		return empty, errFollowUse
	}
	a, peer, pin, err := p.activityScope(string(f.Peer))
	if err != nil {
		return empty, err
	}
	v := followResult{Source: followNotice, Self: p.self.Name, Since: f.Since}
	// Include directory coverage in the cursor even if all rows are local.
	if p.localDirectoryUnverified(a) {
		v.DirectoryUnverified = true
		v.Source = "Account directory unverified. Cross-device messages, tasks and approvals may be missing. Show this gap before totals, even for an empty list. Check again after the account reconnects. " + v.Source
	}
	if f.Questions {
		v.Questions = []followWaitedQuestion{}
	}
	changes := new(followMemberships)
	if f.GroupNames {
		changes.names = make(map[string]string)
		// This notice also binds a cursor to the requested disclosure level,
		// even when the current result contains only direct activity.
		v.Source += " Group names are current labels only. Identify the group by group_id."
	}
	seen, err := p.followMail(ctx, a, peer, &v, changes)
	if err != nil {
		return empty, err
	}
	if err := p.followOffers(ctx, a, peer, &v, seen); err != nil {
		return empty, err
	}
	tasks, err := p.followWork(ctx, peer, &v, changes)
	if err != nil {
		return empty, err
	}
	for i, post := range v.GroupPosts {
		v.GroupPosts[i].GroupName = changes.names[post.GroupID]
	}
	for _, task := range tasks {
		if task.Updated >= f.Since {
			task.GroupName = changes.names[task.GroupID]
			v.Tasks = append(v.Tasks, task)
		}
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if err := p.followReviews(ctx, a, peer, &v); err != nil {
		return empty, err
	}
	// Discard a snapshot that crossed a pause, permission change or
	// contact replacement, even if the resolved handle is still present.
	if err := p.checkFollowFolders(); err != nil {
		return empty, err
	}
	now, err := p.members()
	if err != nil {
		return empty, err
	}
	// Mail and private tasks may have observed different contact lists.
	// Reject a change of coverage even when no remote rows survived.
	if now.ID != a.ID || (now.directory == nil) != (a.directory == nil) || p.localDirectoryUnverified(now) != v.DirectoryUnverified {
		return empty, errFollowCursor
	}
	if peer != "" {
		c, err := p.getFor(now, peer)
		if err != nil || c.Policy == Blocked || hash(c.Key) != pin {
			return empty, errBlocked
		}
	}
	// A task or check can be the only exchange with a contact. Give
	// these handles a label too, without inventing ordinary mail for them.
	index := map[string]int{}
	for i, c := range v.Contacts {
		index[c.Peer] = i
	}
	add := func(name string, when int64) error {
		if name == "" {
			return nil
		}
		if i, exists := index[name]; exists {
			v.Contacts[i].Updated = max(when, v.Contacts[i].Updated)
			return nil
		}
		if _, ok := seen[name]; !ok {
			c, err := p.getFor(a, name)
			if err != nil || c.Policy == Blocked {
				return errBlocked
			}
			seen[name] = c
		}
		index[name] = len(v.Contacts)
		v.Contacts = append(v.Contacts, followContact{Peer: name, Updated: when})
		return nil
	}
	for _, post := range v.GroupPosts {
		if err := add(post.Peer, post.Updated); err != nil {
			return empty, err
		}
	}
	for _, q := range v.Checks {
		if err := add(q.Peer, q.Updated); err != nil {
			return empty, err
		}
	}
	for _, r := range v.Tasks {
		if err := add(r.Peer, r.Updated); err != nil {
			return empty, err
		}
	}
	for _, r := range v.Reviews {
		if r.LocalHandoff {
			if err := add(r.Peer, r.Updated); err != nil {
				return empty, err
			}
		}
	}
	book := p.localNames()
	for name, previous := range seen {
		c, err := p.getFor(now, name)
		if err != nil || c.Policy != previous.Policy || !c.Key.Equal(previous.Key) {
			return empty, errBlocked
		}
	}
	for i := range v.Contacts {
		r := &v.Contacts[i]
		c := seen[r.Peer]
		labels := PeerNames{LocalNames: book.lookup(c.Name, hash(c.Key))}
		r.DisplayName = p.labelsFor(now, c, labels).DisplayName
		v.Totals.Received += r.Received
		v.Totals.Sent += r.Sent
		v.Totals.Unconfirmed += r.Unconfirmed
		v.Totals.Stopped += r.Stopped
	}
	if err := p.followIdentity(); err != nil {
		return empty, err
	}
	page, err := v.page(f, peer, pin)
	if err != nil {
		return empty, err
	}
	// Take the snapshot after cursor validation. A restart does not by
	// itself reorder records or invalidate the next page.
	page.Running = p.localReadStatus(&page.Source)
	return page, nil
}

// A read is a snapshot of local mail, including when the receiver is
// stopped. Check the existing process lock only. Never start a receiver or
// infer the remote state from this lock.
func (p *Profile) localReadStatus(notice *string) *bool {
	running := reviewRunning(p)
	switch {
	case running == nil:
		*notice += " Local receiver state unknown. Missing local records cannot rule out a reply."
	case !*running:
		*notice += " Local receiver stopped. Show saved results. Local handoffs use review later and approved pickup without a receiver. For ordinary mail only, a missing reply or file may still be queued elsewhere. With consent resume this receiver, then recheck the same request when both sides are online. Never resend on a miss."
	default:
		*notice += " A running local receiver does not confirm a remote connection. Results cover saved records only."
	}
	return running
}

// Preserve source_notice verbatim. Callers use it to distinguish external
// mail from local status, and it is shared with previous host integrations.
func (p *Profile) savedMailStatus(h History) History {
	var status string
	h.Running = p.localReadStatus(&status)
	h.ReceiverNotice = strings.TrimSpace(status)
	if len(h.Messages) > 0 && !slices.ContainsFunc(h.Messages, func(m View) bool { return !m.LocalHandoff }) {
		h.ReceiverNotice = "Local handoff. Check review later in the original chat. Approved pickup saves exactly one item. No receiver or invitation needed. Never resend."
	}
	return h
}

const followPageSize = 12

func followSlice[T any](rows []T, start int) []T {
	if start >= len(rows) {
		return []T{}
	}
	return rows[start:min(len(rows), start+followPageSize)]
}

func (v followResult) page(f followInput, peer, pin string) (followResult, error) {
	slices.SortFunc(v.Reviews, func(a, b followReview) int {
		return cmp.Or(cmp.Compare(b.Updated, a.Updated), cmp.Compare(a.Peer, b.Peer), cmp.Compare(a.Role, b.Role), cmp.Compare(a.Question, b.Question), cmp.Compare(a.Expires, b.Expires))
	})
	slices.SortFunc(v.Checks, func(a, b followCheck) int {
		return cmp.Or(cmp.Compare(b.Updated, a.Updated), cmp.Compare(a.Peer, b.Peer), cmp.Compare(a.Role, b.Role), cmp.Compare(a.ID, b.ID))
	})
	slices.SortFunc(v.Deliveries, func(a, b followDelivery) int {
		return cmp.Or(cmp.Compare(b.Updated, a.Updated), cmp.Compare(a.Peer, b.Peer), cmp.Compare(a.Direction, b.Direction), cmp.Compare(a.ID, b.ID))
	})
	slices.SortFunc(v.RepliedSends, func(a, b followRepliedSend) int {
		return cmp.Or(cmp.Compare(b.Updated, a.Updated), cmp.Compare(a.Peer, b.Peer), cmp.Compare(a.SentID, b.SentID))
	})
	slices.SortFunc(v.GroupPosts, func(a, b followGroupPost) int {
		return cmp.Or(cmp.Compare(b.Updated, a.Updated), cmp.Compare(a.GroupID, b.GroupID), cmp.Compare(a.PostID, b.PostID))
	})
	slices.SortFunc(v.Contacts, func(a, b followContact) int {
		return cmp.Or(cmp.Compare(b.Updated, a.Updated), cmp.Compare(a.Peer, b.Peer))
	})
	slices.SortFunc(v.Tasks, func(a, b followTask) int {
		return cmp.Or(cmp.Compare(b.Updated, a.Updated), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.GroupID, b.GroupID), cmp.Compare(a.Peer, b.Peer), cmp.Compare(a.ID, b.ID))
	})
	if f.Questions {
		v.summarizeQuestions()
	}
	t := &v.Totals
	t.Contacts, t.Checks, t.Tasks, t.Deliveries = len(v.Contacts), len(v.Checks), len(v.Tasks), len(v.Deliveries)
	t.Reviews = len(v.Reviews)
	if slices.ContainsFunc(v.Tasks, func(r followTask) bool { return r.ClarificationReply != nil }) {
		v.Source += clarificationNotice
	}
	if len(v.RepliedSends) > 0 {
		v.Source += followRepliesNotice
		t.RepliedSends = len(v.RepliedSends)
		for _, row := range v.RepliedSends {
			t.LinkedReplies += row.LinkedReplies
		}
	}
	if len(v.GroupPosts) > 0 {
		v.Source += " group_posts lists mentions and replies to your posts only in active groups with a fully verified roster. A tag is a label only. A single post can do both."
	}
	t.GroupPosts = len(v.GroupPosts)
	end := max(t.Questions, t.RepliedSends, t.GroupPosts, t.Contacts, t.Checks, t.Tasks, t.Deliveries, t.Reviews)
	start := 0
	// No permanent cursor or new state. Do not silently skip a row when
	// mail arrives or a task changes while the host is paging the list.
	if end > followPageSize || f.After != "" {
		data, err := json.Marshal(v)
		if err != nil {
			return followResult{}, errFollowData
		}
		stamp := hash([]byte("PeerFinch follow-up\n" + peer + "/" + pin + "/" + string(f.Peer) + "/" + hash(data)))[:32]
		if f.After != "" {
			offset, got, _ := strings.Cut(string(f.After), ".")
			start, err = strconv.Atoi(offset)
			if err != nil || start <= 0 || start >= end || start%followPageSize != 0 || got != stamp {
				return followResult{}, errFollowCursor
			}
		}
		if start+followPageSize < end {
			v.NextAfter = strconv.Itoa(start+followPageSize) + "." + stamp
		}
	}
	v.Questions = followSlice(v.Questions, start)
	v.Reviews = followSlice(v.Reviews, start)
	v.Checks = followSlice(v.Checks, start)
	v.RepliedSends = followSlice(v.RepliedSends, start)
	v.GroupPosts = followSlice(v.GroupPosts, start)
	v.Tasks = followSlice(v.Tasks, start)
	v.Deliveries = followSlice(v.Deliveries, start)
	v.Contacts = followSlice(v.Contacts, start)
	return v, nil
}

// Use the same bound identity and exact peer checks for progress and
// explicit lookups. No fallback to another profile or a fuzzy peer.
func (p *Profile) activityScope(query string) (ownerAccount, string, string, error) {
	if err := p.followIdentity(); err != nil {
		return ownerAccount{}, "", "", err
	}
	if err := p.checkFollowFolders(); err != nil {
		return ownerAccount{}, "", "", err
	}
	a, err := p.members()
	if err != nil {
		return ownerAccount{}, "", "", err
	}
	var peer, pin string
	if query != "" {
		peer, pin, err = p.resolveTarget(query)
		if err != nil {
			return ownerAccount{}, "", "", err
		}
		c, err := p.getFor(a, peer)
		if err != nil || c.Policy == Blocked || pin != "" && pin != hash(c.Key) {
			return ownerAccount{}, "", "", errBlocked
		}
		pin = hash(c.Key)
	}
	return a, peer, pin, nil
}
