package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Waiting is a read on the calling agent's own inbox. No message is consumed,
// no reply is generated and no model or application is started on its behalf.
func (p *Profile) awaitMail(ctx context.Context, peer string, owned bool, after string, seconds int) (History, error) {
	empty := History{Notice, []View{}}
	if seconds < 1 || seconds > 300 || peer != "" && !handle.MatchString(peer) || after != "" && !validID.MatchString(after) {
		return empty, errProtocol
	}
	if owned && p.owner == "" {
		return empty, errMembership
	}
	var last View
	if after != "" {
		var e Entry
		if readJSON(p.file("inbox", after), &e) != nil || e.Message.ID != after || e.Message.To != p.self.Name || e.State != "received" || peer != "" && (e.Message.From != peer || strings.HasPrefix(e.Message.Text, groupPrefix)) {
			return empty, errors.New("cursor must be a saved incoming message for this conversation")
		}
		last = e.view()
	}
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	// Index filenames once, then check only arrivals. The cursor is an inbox
	// message ID, so a sender's own clock cannot move the waiting window.
	checked := map[string]bool{}
	for {
		var found []View
		var book aliasBook
		for _, id := range names(filepath.Join(p.path, "inbox")) {
			if checked[id] || !validID.MatchString(id) || id == after {
				continue
			}
			var e Entry
			if readJSON(p.file("inbox", id), &e) != nil {
				continue
			}
			checked[id] = true
			if e.Message.ID != id || e.Message.To != p.self.Name || e.State != "received" || peer != "" && (e.Message.From != peer || strings.HasPrefix(e.Message.Text, groupPrefix)) {
				continue
			}
			c, err := p.get(e.Message.From)
			if err != nil || c.Policy == Blocked {
				continue
			}
			if owned {
				if mine, _ := p.relation(c.Card); !mine {
					continue
				}
			}
			v := e.view()
			if e.PeerFingerprint == hash(c.Key) {
				if book == nil {
					book = p.localNames()
				}
				v.PeerNames = p.peerNames(book, c.Name, e.PeerFingerprint)
			}
			if after != "" && (v.Created < last.Created || v.Created == last.Created && v.ID <= last.ID) {
				continue
			}
			found = append(found, p.groupView(e, v))
		}
		if len(found) > 0 {
			slices.SortFunc(found, func(x, y View) int {
				if x.Created < y.Created {
					return -1
				}
				if x.Created > y.Created {
					return 1
				}
				return strings.Compare(x.ID, y.ID)
			})
			if after == "" {
				found = found[len(found)-1:]
			} else {
				found = found[:1]
			}
			return History{Notice, found}, nil
		}
		select {
		case <-ctx.Done():
			return empty, ctx.Err()
		case <-timer.C:
			return empty, nil
		case <-tick.C:
		}
	}
}
func (p *Profile) waitCommand(ctx context.Context, args []string, out io.Writer) error {
	var peer, after string
	owned := true
	seconds := 90
	if len(args) > 0 && args[0] != "--mine" {
		owned = false
		var err error
		peer, err = p.resolvePeer(args[0])
		if err != nil {
			return err
		}
	}
	if len(args) > 1 {
		n, err := strconv.Atoi(args[1])
		if err != nil {
			return errProtocol
		}
		seconds = n
	}
	if len(args) > 2 {
		after = args[2]
	}
	if len(args) > 3 {
		return errors.New("use wait [--mine|PEER] [1..300 seconds] [AFTER_INBOX_ID]")
	}
	history, err := p.awaitMail(ctx, peer, owned, after, seconds)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(history)
}
