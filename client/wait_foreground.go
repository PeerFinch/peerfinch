package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var errForegroundWaitUse = errors.New("use as SELF wait HANDLE 1..60 --reply-to SENT_ID --foreground only with permission to connect temporarily. Other authorized mail with this contact may sync")

type foregroundWaitResult struct {
	History
	ForegroundStatus string `json:"foreground_status"`
}

// Bind the duration of this command to the same chat, local identity and
// contact grant. Never refresh a directory or poll a login to obtain access.
type waitBinding struct {
	chat, owner, uid, device string
	local                    bool
}

func (p *Profile) waitBinding(c Contact) (waitBinding, error) {
	var b waitBinding
	fresh, err := namedProfile(p.self.Name)
	if err != nil || fresh.path != p.path || fresh.owner != p.owner || !fresh.card().Key.Equal(p.card().Key) {
		return b, errMembership
	}
	a, err := loadOwner(p.owner)
	if err != nil {
		return b, errMembership
	}
	t, _ := inspectChat("")
	b.chat, b.owner = t.digest(), a.ID
	if card, local := a.find(c.Name); card.Name != "" {
		if !card.Key.Equal(c.Key) || local && checkMemberPath(memberPath(p.owner, c.Name)) != nil {
			return b, errBlocked
		}
		b.local = local
	} else if _, err := os.Lstat(p.file("contacts", c.Name)); os.IsNotExist(err) {
		// A directory grant is valid only on its original signed-in device.
		s, err := readSession(p.owner)
		d := cachedDirectory(p.owner, a.ID)
		if err != nil || s.Local != a.ID || s.UID != d.UID || s.Device != d.Device || !d.includes(p.card()) {
			return b, errBlocked
		}
		b.uid, b.device = d.UID, d.Device
	}
	return b, nil
}

type foregroundWait struct {
	p               *Profile
	peer            Contact
	binding         waitBinding
	pin, id, digest string
	index           waitIndex
}

func (w *foregroundWait) verify(ctx context.Context) (Entry, error) {
	b, err := w.p.waitBinding(w.peer)
	if err != nil {
		return Entry{}, err
	}
	if b != w.binding {
		return Entry{}, errChatIdentity
	}
	q, err := w.p.savedWaitQuestion(ctx, w.peer.Name, w.pin, w.id)
	if err != nil {
		return Entry{}, err
	}
	if q.Digest != w.digest {
		return Entry{}, errWaitReceipt
	}
	return q, nil
}

// Include file replies, even with an older clock. Only the chosen answer's
// metadata and text can reach stdout. Damaged candidate mail is not a miss.
func (w *foregroundWait) answer(ctx context.Context) (Entry, error) {
	rows, err := w.index.scan(ctx, w.p, nil)
	if err != nil || len(rows) == 0 {
		return Entry{}, err
	}
	return w.readAnswer(ctx, rows[0])
}

func (w *foregroundWait) readAnswer(ctx context.Context, row mailRow) (Entry, error) {
	e, ok := row.load(w.p)
	if !ok || !w.p.directPair(e, "inbox", row.id, w.peer.Name, w.pin) || !w.index.match(e) ||
		!e.Replies || e.Handoff != nil || e.Foreground || e.Message.Check != nil || e.Message.NamedReview ||
		!w.p.outsideReviews(ctx, map[string]bool{row.id: true}) {
		return Entry{}, errReceivedLookup
	}
	if _, err := os.Lstat(w.p.file("sent", row.id)); !os.IsNotExist(err) {
		return Entry{}, errReceivedLookup
	}
	return e, ctx.Err()
}

// Observe a running receiver without taking over, including if it exits
// during the wait. Only an initially stopped endpoint gets one lock attempt.
func (w *foregroundWait) run(ctx context.Context, initial *bool, seconds int) (string, Entry, error) {
	if e, err := w.answer(ctx); err != nil || e.Message.ID != "" {
		return "saved", e, err
	}
	if err := ctx.Err(); err != nil {
		return "", Entry{}, err
	}
	if initial == nil {
		return "", Entry{}, errReceiverCheck
	}
	// A large saved inbox can take longer to scan than a short wait. Keep
	// that first local read cancellable by the caller, then bound the entire
	// receiver window (including every retry) with one deadline.
	ctx, stop := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer stop()
	if *initial {
		return w.observe(ctx, nil)
	}
	lock, err := w.p.endpointLock()
	if err != nil {
		// A shared status probe can briefly block an exclusive lock. It
		// cannot establish that a receiver is running.
		if !errors.Is(err, errBusy) || !w.p.running() {
			return "", Entry{}, errReceiverCheck
		}
		return w.observe(ctx, nil)
	}
	defer lock.Close()
	r, err := currentRoute()
	if err != nil {
		return "", Entry{}, err
	}

	// Keep the transport's mutable state private. Do not advertise a general
	// receiver, run a wake loop, watch the account or serve other contacts.
	client := signalingClient(ctx, r.local || w.binding.local)
	defer client.CloseIdleConnections()
	return w.observe(ctx, func(life context.Context) {
		p := &Profile{path: w.p.path, owner: w.p.owner, self: w.p.self, reviewOnly: life}
		if w.binding.local {
			// A local member disappearing must never trigger an online dial.
			_ = localLink(life, p, w.peer)
		} else {
			_ = link(life, p, w.peer, r, client)
		}
	})
}

// Always check for a committed answer before dialing, including after a
// disconnect or a previous process releasing its endpoint lock.
func (w *foregroundWait) observe(ctx context.Context, dial func(context.Context)) (string, Entry, error) {
	status := "existing_receiver"
	var active chan struct{}
	var retry, lastChange, nextScan time.Time
	delay := time.Second
	if w.binding.local {
		delay = 180 * time.Millisecond
	}
	if dial != nil {
		status = "saved"
		var stop context.CancelFunc
		ctx, stop = context.WithCancel(ctx)
		defer func() {
			stop()
			if active != nil {
				<-active
			}
		}()
	}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		if _, err := w.verify(ctx); err != nil {
			return status, Entry{}, err
		}
		now := time.Now()
		start := dial != nil && active == nil && !now.Before(retry)
		// Receipts arrive by atomic rename. Check the directory before a scan
		// so a concurrent arrival still changes the next observation. Always
		// scan before dialing and periodically on coarse timestamp filesystems.
		info, err := os.Lstat(filepath.Join(w.p.path, "inbox"))
		if err != nil || !info.IsDir() {
			return status, Entry{}, errReceivedLookup
		}
		if start || !now.Before(nextScan) || !info.ModTime().Equal(lastChange) {
			lastChange, nextScan = info.ModTime(), now.Add(time.Second)
			if e, err := w.answer(ctx); err != nil || e.Message.ID != "" {
				return status, e, err
			}
		}
		if running, err := w.p.receiverRunning(); err != nil || !running {
			if dial != nil {
				return "", Entry{}, errReceiverCheck
			}
			return status, Entry{}, err
		}
		if err := ctx.Err(); err != nil {
			return status, Entry{}, err
		}
		if start {
			done := make(chan struct{})
			active = done
			status = "temporary_stopped"
			go func() { defer close(done); dial(ctx) }()
		}
		select {
		case <-ctx.Done():
			return status, Entry{}, ctx.Err()
		case <-active:
			active = nil
			retry = time.Now().Add(delay)
			delay = min(2*delay, 4*time.Second)
		case <-tick.C:
		}
	}
}

func (p *Profile) foregroundWaitCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 5 || args[2] != "--reply-to" || !validID.MatchString(args[3]) || args[4] != "--foreground" {
		return errForegroundWaitUse
	}
	peer := strings.TrimPrefix(args[0], "@")
	seconds, err := strconv.Atoi(args[1])
	if err != nil || seconds < 1 || seconds > 60 || strconv.Itoa(seconds) != args[1] ||
		!handle.MatchString(peer) || peer == p.self.Name {
		return errForegroundWaitUse
	}
	if err := p.followIdentity(); err != nil {
		return err
	}
	initial := reviewRunning(p)
	if p.checkFollowFolders() != nil {
		return errWaitReceipt
	}
	c, err := p.get(peer)
	if err != nil || c.Policy != Free {
		return errBlocked
	}
	w := foregroundWait{p: p, peer: c, pin: hash(c.Key), id: args[3]}
	w.binding, err = p.waitBinding(c)
	if err != nil {
		return err
	}
	q, err := p.savedWaitQuestion(ctx, peer, w.pin, w.id)
	if err != nil {
		return err
	}
	w.digest = q.Digest
	w.index = waitIndex{strict: true, match: func(e Entry) bool {
		return e.Message.From == peer && e.Message.ReplyTo == w.id
	}}
	status, answer, err := w.run(ctx, initial, seconds)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// The owned transport and its lock are gone. Include an answer committed
	// during shutdown, and report the actual local receiver status now.
	if err != nil && !(errors.Is(err, context.DeadlineExceeded) && (status == "existing_receiver" || status == "temporary_stopped")) {
		return err
	}
	if answer.Message.ID == "" {
		answer, err = w.answer(ctx)
		if err != nil {
			return err
		}
	}
	h := History{Source: Notice, Messages: []View{}}
	if answer.Message.ID != "" {
		current, err := w.readAnswer(ctx, answer.mailRow("inbox"))
		if err != nil || current.Digest != answer.Digest {
			return errReceivedLookup
		}
		v := p.localNames().view(p, current)
		if v.ReplyTo != w.id {
			return errReceivedLookup
		}
		h.Messages = append(h.Messages, v)
		p.attachReplyRefs(ctx, peer, w.pin, w.id, &h)
	}
	q, err = w.verify(ctx)
	if err != nil {
		return err
	}
	h.ParentDelivery = p.replyDelivery(q)
	h.Running = reviewRunning(p)
	switch status {
	case "saved":
		h.ReceiverNotice = "Returned a saved reply without starting a connection."
	case "existing_receiver":
		h.ReceiverNotice = "This wait left the existing receiver unchanged."
	case "temporary_stopped":
		h.ReceiverNotice = "The temporary receiver stopped. Other authorized mail with this contact may have synced."
	}
	if h.Running == nil {
		h.ReceiverNotice += " Current local receiver state unknown."
	}
	if len(h.Messages) == 0 {
		h.ReceiverNotice += " No linked reply was found here. A separate message may also answer. Do not resend."
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeWaitOutput(out, foregroundWaitResult{h, status})
}
