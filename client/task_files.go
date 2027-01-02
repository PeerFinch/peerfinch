package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A file travels in a normal direct message. Older receivers can read both
// messages. No binary data or filesystem paths enter the task event.
const (
	deliveryMarker  = "[PeerFinch file v1] "
	taskFileCaption = "PeerFinch task "
)

var (
	errTaskFiles       = errors.New("use deliver on an active private task with approved filenames and a stable request_id")
	errTaskFileLink    = errors.New("cannot confirm this task's file message. Check the same contact, task, and original delivery receipt before verifying")
	errTaskFileWait    = errors.New("file not delivered yet. Check the original receipt and finish only after delivery")
	errTaskFileMissing = errors.New("this task has a file handoff. Check status.file_attempts and set delivery_id to the intended delivered file message before completing")
	errTaskFileRetry   = errors.New("file request already reserved or interrupted. Inspect the original sent record before retrying")
)

type taskFileReceipt struct {
	Created int64      `json:"created"`
	ID      string     `json:"id"`
	State   string     `json:"state"`
	Files   []FileView `json:"files"`
}

type taskFileResult struct {
	Peer     string           `json:"peer"`
	TaskID   string           `json:"task_id"`
	Delivery *taskFileReceipt `json:"delivery"`
	Reused   bool             `json:"reused,omitempty"`
	Source   string           `json:"source_notice"`
}

func (r *taskFileReceipt) reference() string {
	data, _ := json.Marshal(r.Files)
	return deliveryMarker + r.ID + " " + hash(data)
}

func (p *Profile) confirmFilePeer(g *groupState) (string, error) {
	pin, err := p.receivedPin(g.privatePeer)
	if err != nil {
		return "", err
	}
	if _, ok := memberAt(g.active, g.privatePeer, pin); !ok {
		return "", errTaskFileLink
	}
	return pin, nil
}

// Bind the task to its original messages, even when a duplicate post ID
// would otherwise be folded away by ordinary history. Only inspect this task.
func (p *Profile) checkedPrivateTask(ctx context.Context, g *groupState, id string) (GroupTaskStatus, error) {
	var zero GroupTaskStatus
	if g.privatePeer == "" || !validID.MatchString(id) {
		return zero, errPrivateTask
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	events, err := p.visibleGroupEvents(g)
	if err != nil {
		return zero, err
	}
	return p.reducePrivateTask(ctx, g, id, events)
}

func (p *Profile) reducePrivateTask(ctx context.Context, g *groupState, id string, events []groupEvent) (GroupTaskStatus, error) {
	book := p.localNames()
	return p.reducePrivateThread(ctx, g, id, events, &book)
}

func (p *Profile) reducePrivateThread(ctx context.Context, g *groupState, id string, events []groupEvent, book *aliasBook) (GroupTaskStatus, error) {
	var zero GroupTaskStatus
	originals := make(map[string]GroupMessage)
	var thread []groupEvent
	for _, ev := range events {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		post := ev.postID()
		if post != id && ev.Header.ReplyTo != id {
			continue
		}
		if _, duplicate := originals[post]; duplicate || !g.matchesPrivate(ev.Header) {
			return zero, errTaskFileLink
		}
		message, err := p.projectTaskMessage(g, ev, book, nil, true)
		if err != nil {
			return zero, errTaskFileLink
		}
		originals[post] = message
		thread = append(thread, ev)
	}
	// Reduce the same verified copies, even if a receipt changes on disk.
	snapshot := *g
	snapshot.taskProjection = func(e groupEvent) (GroupMessage, error) {
		msg, ok := originals[e.postID()]
		if !ok {
			return GroupMessage{}, errTaskFileLink
		}
		return msg, ctx.Err()
	}
	return p.taskStatusFromPosts(&snapshot, id, thread)
}

func taskFileLabel(text string) (string, string) {
	rest, ok := strings.CutPrefix(text, taskFileCaption)
	if !ok {
		return "", ""
	}
	task, request, ok := strings.Cut(rest, "\nFile request ")
	if !ok || !validID.MatchString(task) || !validID.MatchString(request) {
		return "", ""
	}
	return task, request
}

// The reader never takes a path, peer or permission from evidence. Look
// up only an exact match in the selected pair and direction.
func (p *Profile) taskFile(g *groupState, task, id string, sent bool) (*taskFileReceipt, string, error) {
	if !validID.MatchString(id) || !validID.MatchString(task) {
		return nil, "", errTaskFileLink
	}
	pin, err := p.confirmFilePeer(g)
	if err != nil {
		return nil, "", err
	}
	folder := "inbox"
	if sent {
		folder = "sent"
	}
	entry, ok := p.directRecord(folder, id, g.privatePeer, pin)
	m := entry.Message
	linked, request := taskFileLabel(m.Text)
	if !ok || linked != task || len(m.Files) == 0 || m.Check != nil || m.NamedReview || m.ReplyTo != "" || sent && !taskSentState(entry.State) {
		return nil, "", errTaskFileLink
	}
	r := &taskFileReceipt{Created: m.Created, ID: id, State: entry.State, Files: entry.view().Files}
	if sent {
		r.State = p.deliveryState(entry)
		if r.State == "queued" || strings.HasPrefix(r.State, "awaiting_") {
			if observed := p.checkQueueState(entry); observed != "" {
				r.State = observed
			}
		}
	}
	if _, err := p.confirmFilePeer(g); err != nil {
		return nil, "", err
	}
	return r, request, nil
}

func (p *Profile) privateTaskResult(ctx context.Context, g *groupState, id string) (GroupTaskStatus, *taskFileReceipt, error) {
	var zero GroupTaskStatus
	s, err := p.checkedPrivateTask(ctx, g, id)
	if err != nil {
		return zero, nil, err
	}
	for _, failed := range s.FailedPosts {
		if failed.Task != nil && failed.Task.Op == "complete" {
			failed.Task.Evidence = previewEvidence(failed.Task.Evidence)
		}
	}
	if !strings.Contains(s.Evidence, "\n"+deliveryMarker) {
		return s, nil, nil
	}
	proof, ref, ok := strings.Cut(s.Evidence, "\n"+deliveryMarker)
	msg, _, _ := strings.Cut(ref, " ")
	if !ok || !validEvidence("complete", proof) || s.Summary == nil || s.Summary.From != s.Assignee ||
		s.State != "completed" && s.State != "verified" {
		return zero, nil, errTaskFileLink
	}
	sent := s.Assignee == p.self.Name
	r, _, err := p.taskFile(g, id, msg, sent)
	if err != nil || !sent && r.State != "received" || sent && r.State != "delivered" || s.Evidence != proof+"\n"+r.reference() {
		return zero, nil, errTaskFileLink
	}
	// Keep the reference in the stored completion for older readers.
	// Current clients already have the validated receipt as structured data.
	s.Evidence = proof
	for _, post := range []*GroupMessage{s.Summary, s.LastUpdate} {
		if post != nil && post.Task != nil && post.Task.Op == "complete" {
			post.Task.Evidence = proof
		}
	}
	return s, r, nil
}

// Called under the task lock. A queued transfer may be overtaken by a
// later text message if the other owner is choosing whether to accept it.
func (p *Profile) linkTaskDelivery(ctx context.Context, g *groupState, t *GroupTaskInput, id string) error {
	status, err := p.checkedPrivateTask(ctx, g, t.TaskID)
	if err != nil {
		return err
	}
	if status.Assignee != p.self.Name || status.Leader != g.privatePeer {
		return errTaskPermission
	}
	r, request, err := p.taskFile(g, t.TaskID, id, true)
	if err != nil {
		return err
	}
	if r.State != "delivered" {
		return errTaskFileWait
	}
	reserved, err := p.reservedFiles(g, request, t.TaskID)
	if err != nil || reserved[request] != id {
		return errTaskFileLink
	}
	t.Evidence += "\n" + r.reference()
	if !validEvidence(t.Op, t.Evidence) {
		return errors.New("shorten the evidence to leave space for the file receipt")
	}
	return nil
}

// Reserve before publishing to the existing send queue. The ID alone is
// harmless. Each retry verifies the pair, task, request and file list
// against the actual saved message, even after the share directory changes.
func (p *Profile) fileReservationPath(g *groupState, request, task string) string {
	return filepath.Join(p.privateDir(g.latest.Header.ID), "file-"+request+"-"+task+".json")
}

// The local reservation name indexes both keys in a single atomic write.
// An outgoing file unrelated to this task or contact cannot block completion.
func (p *Profile) reservedFiles(g *groupState, request, task string) (map[string]string, error) {
	if request == "" && task == "" || request != "" && !validID.MatchString(request) || task != "" && !validID.MatchString(task) {
		return nil, errTaskFiles
	}
	items, err := os.ReadDir(p.privateDir(g.latest.Header.ID))
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, item := range items {
		base, ok := strings.CutPrefix(item.Name(), "file-")
		if !ok || !strings.HasSuffix(base, ".json") {
			continue
		}
		key, which, ok := strings.Cut(strings.TrimSuffix(base, ".json"), "-")
		if request != "" && key != request || task != "" && which != task {
			continue
		}
		if !ok || !validID.MatchString(key) || !validID.MatchString(which) || out[key] != "" {
			return nil, errTaskFileRetry
		}
		path := p.fileReservationPath(g, key, which)
		fi, err := os.Lstat(path)
		var id string
		if err != nil || !fi.Mode().IsRegular() || readJSON(path, &id) != nil || !validID.MatchString(id) {
			return nil, errTaskFileRetry
		}
		out[key] = id
	}
	return out, nil
}

func (p *Profile) fileReservation(g *groupState, request string) (string, error) {
	rows, err := p.reservedFiles(g, request, "")
	return rows[request], err
}

// A sender who lost the CLI response after a restart can select the exact
// delivered draft. These are attempts, never the final associated copy.
func (p *Profile) fileAttempts(ctx context.Context, g *groupState, s GroupTaskStatus) ([]*taskFileReceipt, error) {
	if s.Assignee != p.self.Name || s.State != "in_progress" {
		return nil, nil
	}
	rows, err := p.reservedFiles(g, "", s.TaskID)
	if err != nil {
		return nil, err
	}
	var attempts []*taskFileReceipt
	for key, id := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r, req, err := p.taskFile(g, s.TaskID, id, true)
		if err != nil || key != req {
			return nil, errTaskFileRetry
		}
		attempts = append(attempts, r)
	}
	slices.SortFunc(attempts, func(a, b *taskFileReceipt) int {
		if d := cmp.Compare(a.Created, b.Created); d != 0 {
			return d
		}
		return strings.Compare(a.ID, b.ID)
	})
	return attempts, nil
}

func (p *Profile) deliverTaskFiles(ctx context.Context, g *groupState, in PrivateTaskInput) (taskFileResult, error) {
	var zero taskFileResult
	if !in.Approved || in.Here || in.DeliveryID != "" || in.Text != "" || in.Evidence != "" || !validID.MatchString(in.TaskID) || !validID.MatchString(in.RequestID) || len(in.Files) == 0 || len(in.Files) > 4 {
		return zero, errTaskFiles
	}
	if _, err := parseShareItems(in.Files); err != nil {
		return zero, errTaskFiles
	}
	if p.running() && p.connectorVersion() != version {
		return zero, errors.New("upgrade this agent's receiver before delivering files")
	}
	unlock, err := p.lockGroups(ctx)
	if err != nil {
		return zero, err
	}
	r, reused, err := p.stageTaskFiles(ctx, g, in)
	unlock()
	if err != nil {
		return zero, err
	}
	if !reused && r.State == "queued" {
		p.awaitDeliveries(ctx, []GroupDelivery{{To: g.privatePeer, ID: r.ID, State: r.State}})
		r, _, err = p.taskFile(g, in.TaskID, r.ID, true)
		if err != nil {
			return zero, err
		}
	}
	return taskFileResult{Peer: g.privatePeer, TaskID: in.TaskID, Delivery: r, Reused: reused, Source: Notice}, nil
}

func (p *Profile) stageTaskFiles(ctx context.Context, g *groupState, in PrivateTaskInput) (*taskFileReceipt, bool, error) {
	pin, err := p.confirmFilePeer(g)
	if err != nil {
		return nil, false, err
	}
	s, err := p.checkedPrivateTask(ctx, g, in.TaskID)
	if err != nil {
		return nil, false, err
	}
	if s.Assignee != p.self.Name || s.Leader != g.privatePeer {
		return nil, false, errTaskPermission
	}
	id, err := p.fileReservation(g, in.RequestID)
	if err != nil {
		return nil, false, err
	}
	if id != "" {
		r, request, err := p.taskFile(g, in.TaskID, id, true)
		items, parseErr := parseShareItems(in.Files)
		if err != nil || request != in.RequestID || parseErr != nil || !slices.EqualFunc(r.Files, items, matchesShareItem) {
			return nil, false, errTaskFileRetry
		}
		return r, true, nil
	}
	allowed := func(s GroupTaskStatus) bool {
		grant, ok := p.dispatchPermission(g, s)
		return s.State == "in_progress" && ok && grant.Claimed
	}
	if !allowed(s) {
		return nil, false, errTaskPermission
	}
	unlock, err := waitWriteLock(ctx, p.tryLockOutbox)
	if err != nil {
		return nil, false, err
	}
	defer unlock()
	// Reject an already-full approval queue before reserving a message.
	c, err := p.get(g.privatePeer)
	if err != nil || hash(c.Key) != pin || c.Policy == Blocked {
		return nil, false, errTaskFileLink
	}
	if c.Policy != Free {
		if err = p.pendingSpace(ctx, 1); err != nil {
			return nil, false, err
		}
	}
	text := taskFileCaption + in.TaskID + "\nFile request " + in.RequestID
	path := p.fileReservationPath(g, in.RequestID, in.TaskID)
	var heldID string
	entry, err := p.queueFromLocked(g.privatePeer, pin, text, "", func(id string) ([]Attachment, error) {
		att, err := p.snapshot(in.Files)
		if errors.Is(err, errStream) {
			att, err = p.streamSnapshot(id, in.Files)
		}
		if err != nil {
			return nil, err
		}
		// A cancellation can arrive while this writer is waiting for
		// the outbox or copying a large file. Check the current brief
		// and execution grant again before publishing any bytes.
		current, err := p.checkedPrivateTask(ctx, g, in.TaskID)
		switch {
		case err != nil:
		case !allowed(current) || s.Leader != current.Leader || s.Seq != current.Seq:
			err = errTaskPermission
		default:
			if _, err = p.confirmFilePeer(g); err == nil {
				err = writeJSON(path, id)
				if err == nil {
					heldID = id
				}
			}
		}
		if err != nil {
			if (Message{Files: att}).streamed() {
				p.discardBlob("out", id)
			}
			return nil, err
		}
		return att, nil
	}, 0)
	if err != nil {
		// Only undo a reservation when a rejected write never published.
		// A crash with an uncertain outcome must not trigger a duplicate.
		if heldID != "" && errors.Is(err, errPendingFull) {
			if _, e := os.Lstat(p.file("sent", heldID)); os.IsNotExist(e) {
				_ = os.Remove(path)
			}
		}
		return nil, false, err
	}
	r, _, err := p.taskFile(g, in.TaskID, entry.Message.ID, true)
	return r, false, err
}
