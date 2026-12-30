package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAlertHandoffInFlightAndHistory(t *testing.T) {
	useHome(t)
	from, p := newOwned(t, "sender"), newOwned(t, "reader")
	old := storedAlert(t, p, from, true)
	chat := bindTaskChat(t, p, testChatID)
	chat.state.Started = time.Now().Add(-time.Second).UnixMilli()
	inbox := filepath.Join(p.path, "inbox")
	// Exercise a second message awaiting group verification, plus an
	// unrelated filename that should never leave the inbox directory.
	wait := storedAlert(t, p, from, false)
	must(t, os.WriteFile(filepath.Join(inbox, "private.txt"), nil, 0600))
	ids, digest, err := inboxIDs(inbox)
	must(t, err)
	if len(ids) != 2 {
		t.Fatal("snapshot included an unrelated file")
	}
	chat.state.Scanned = digest
	chat.state.Deferred = []string{wait}
	chat.save(t)
	next := alertOptions{Mode: "on", Preview: "text", Names: "on"}
	changed := next
	changed.Names = "off"
	if err := p.prepareAlertHandoff(chat.state, &changed); !errors.Is(err, errPreviewScanning) || changed.Handoff != nil {
		t.Fatal("changed name visibility while a group task awaited its roster", err)
	}
	must(t, p.prepareAlertHandoff(chat.state, &next))
	target, err := detectChat("")
	must(t, err)
	h := next.Handoff
	if h == nil || !slices.Equal(h.ids, ids) {
		t.Fatal("no checkpoint")
	}
	// The receiver stays active during listener replacement.
	between := storedAlert(t, p, from, false)
	state := alertState{Started: h.Requested + 400}
	idx := arrivalIndex{dir: inbox}
	must(t, p.resumeArrivals(&idx, next, target, &state))
	if state.Started != h.Requested || state.Started <= chat.state.Started {
		t.Fatal("reply cutoff did not follow verified transition")
	}
	if !slices.Equal(idx.waiting, []string{wait}) {
		t.Fatal("unverified arrival lost")
	}
	got, err := idx.scan(time.Now())
	must(t, err)
	if !slices.Equal(got, []string{between}) || slices.Contains(got, old) {
		t.Fatal("lost delivery or replayed history", got)
	}
	after := storedAlert(t, p, from, false)
	got, err = idx.scan(time.Now().Add(6 * time.Second))
	must(t, err)
	if !slices.Equal(got, []string{after}) {
		t.Fatal("duplicate handoff or lost new mail", got)
	}
}

func TestAlertHandoffBlocksUnscannedAndUnread(t *testing.T) {
	for _, legacy := range []bool{true, false} {
		t.Run(fmt.Sprintf("legacy=%v", legacy), func(t *testing.T) {
			useHome(t)
			from, p := newOwned(t, "sender"), newOwned(t, "reader")
			chat := bindTaskChat(t, p, testChatID)
			chat.state.Started = time.Now().Add(-time.Second).UnixMilli()
			if legacy {
				chat.state.Version = "0.30.2"
			} else {
				chat.state.Scanned = hash(nil)
			}
			chat.save(t)
			before := chat.state
			id := storedAlert(t, p, from, false)
			next := alertOptions{Mode: "on", Preview: "text", Names: "off"}
			if e := p.prepareAlertHandoff(before, &next); !errors.Is(e, errPreviewScanning) || next.Handoff != nil {
				t.Fatal("missed unscanned delivery", e)
			}
			must(t, p.queuePreviews(&chat.state, []string{id}))
			if !legacy {
				chat.state.Scanned = hash([]byte(id))
			}
			chat.save(t)
			if e := p.prepareAlertHandoff(before, &next); !errors.Is(e, errPreviewPending) {
				t.Fatal("ignored unread preview", e)
			}
			off := alertOptions{Mode: "on", Preview: "off"}
			must(t, p.prepareAlertHandoff(before, &off))
			if off.Handoff != nil {
				t.Fatal("opt-out received a checkpoint")
			}
			if len(readCodexPreview(t).Messages) != 1 {
				t.Fatal("active run lost its mail")
			}
			must(t, p.prepareAlertHandoff(before, &next))
			if next.Handoff == nil || !slices.Equal(next.Handoff.ids, []string{id}) {
				t.Fatal("settled run lost its scan")
			}
		})
	}
}

func TestAlertHandoffSameChatAndFilterOnly(t *testing.T) {
	useHome(t)
	p := newOwned(t, "reader")
	chat := bindTaskChat(t, p, testChatID)
	chat.state.Started = time.Now().Add(-time.Second).UnixMilli()
	chat.state.Scanned = hash(nil)
	chat.save(t)
	target, err := detectChat("")
	must(t, err)
	o := alertOptions{Mode: "on", Preview: "text", Names: "on"}
	must(t, p.prepareAlertHandoff(chat.state, &o))
	h := *o.Handoff
	for _, tc := range []string{"run", "host", "chat", "from", "pin", "opt-out", "stream"} {
		cfg, tgt, copy := o, target, h
		cfg.Handoff = &copy
		switch tc {
		case "run":
			copy.Run = randomID()
		case "host":
			tgt.Host = "claude"
		case "chat":
			chat.state.Session = "different"
			chat.save(t)
		case "from":
			cfg.From = "someone"
		case "pin":
			cfg.Pin = "unavailable"
		case "opt-out":
			cfg.Preview = "off"
		case "stream":
			cfg.Mode = "stream"
		}
		idx := arrivalIndex{}
		if e := p.resumeArrivals(&idx, cfg, tgt, &alertState{}); !errors.Is(e, errPreviewRefresh) || idx.seen != nil {
			t.Fatal(tc, "mismatched continuation accepted", e)
		}
		chat.state.Session = target.digest()
		chat.save(t)
	}
	o.Names = "off"
	s := alertState{Started: h.Requested + 400}
	must(t, p.resumeArrivals(&arrivalIndex{}, o, target, &s))
	if s.Started != h.Requested+400 {
		t.Fatal("visibility change extended reply eligibility")
	}
}

func TestAlertHandoffStreamsOnlySortedIDs(t *testing.T) {
	var ids []string
	for i := range 2100 {
		ids = append(ids, fmt.Sprintf("%032x", i))
	}
	data := strings.Join(ids, "")
	h := &alertHandoff{Run: randomID(), Requested: time.Now().UnixMilli(), Digest: hash([]byte(data)), ids: ids}
	header, err := json.Marshal(alertStartup{Options: alertOptions{Handoff: h}})
	must(t, err)
	if len(header) > 1024 || bytes.Contains(header, []byte(ids[0])) {
		t.Fatal("exposed ID list in startup header")
	}
	var pipe bytes.Buffer
	pipe.Write(header)
	must(t, h.writeIDs(&pipe))
	dec := json.NewDecoder(io.LimitReader(&pipe, 16384))
	var r alertStartup
	must(t, dec.Decode(&r))
	must(t, r.Options.Handoff.readIDs(io.MultiReader(dec.Buffered(), &pipe)))
	if !slices.Equal(r.Options.Handoff.ids, ids) {
		t.Fatal("snapshot truncated")
	}
	for _, wrong := range []string{data[:len(data)-1], data[32:], ids[0] + data, ids[1] + ids[0], strings.Repeat("z", 32)} {
		x := &alertHandoff{Digest: h.Digest}
		if err := x.readIDs(strings.NewReader(wrong)); !errors.Is(err, errPreviewRefresh) {
			t.Fatal("accepted an incomplete or unordered snapshot")
		}
	}
}

func TestAlertHandoffOlderListenerDefersUnverifiedRoster(t *testing.T) {
	useHome(t)
	owner, lead, p := newOwned(t, "owner"), newOwned(t, "lead"), newOwned(t, "worker")
	room := newGroupTest(t, owner, "Report", lead.self.Name)
	copyTaskEvent(t, owner, lead, room)
	add := offerChange(t, owner, GroupInput{Action: "add", Group: room.ID, Members: []string{p.self.Name}})
	copyTaskEvent(t, owner, lead, add)
	job := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID, Task: &GroupTaskInput{Op: "assign", Assignee: p.self.Name, Text: "Check the totals"}})
	chat := bindTaskChat(t, p, testChatID)
	chat.state.Version = "0.30.2"
	chat.state.Started = time.Now().Add(-time.Minute).UnixMilli()
	chat.state.From = lead.self.Name
	chat.state.Pin = hash(lead.card().Key)
	chat.save(t)
	copyTaskEvent(t, lead, p, job)
	id := offeredCopy(t, lead, job, p).Message.ID
	var saved Entry
	path := p.file("inbox", id)
	must(t, readJSON(path, &saved))
	then := time.Now().Add(-40 * time.Second)
	saved.ReceivedAt = then.UnixMilli()
	must(t, writeJSON(path, saved))
	must(t, os.Chtimes(path, then, then))
	o := alertOptions{Mode: "on", Names: "on", Preview: "text", From: chat.state.From, Pin: chat.state.Pin}
	must(t, p.prepareAlertHandoff(chat.state, &o))
	if !slices.Equal(o.Handoff.Deferred, []string{id}) {
		t.Fatal("legacy upgrade lost an unresolved group receipt")
	}
	tgt, err := detectChat("")
	must(t, err)
	idx := arrivalIndex{dir: filepath.Join(p.path, "inbox")}
	must(t, p.resumeArrivals(&idx, o, tgt, &alertState{Started: time.Now().UnixMilli()}))
	if ids := idx.readyArrivals(p, o, nil, time.Now()); len(ids) != 0 {
		t.Fatal("task delivered before roster verification")
	}
	copyTaskEvent(t, owner, p, add)
	after := time.Now().Add(time.Minute)
	ids, err := idx.scan(after)
	must(t, err)
	if got := idx.readyArrivals(p, o, ids, after); !slices.Equal(got, []string{id}) {
		t.Fatal("missing deferred post or leaked roster under sender filter", got)
	}
	if ids := idx.readyArrivals(p, o, nil, after.Add(time.Minute)); len(ids) > 0 {
		t.Fatal("deferred task delivered twice")
	}
}
