package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The coordinator is not the group owner. A writer can learn about an
// addition and send the last contribution before the coordinator's roster
// arrives. Exercise the observer, bound read cursor and local task grant.
func TestGroupArrivalLateRoster(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useHome(t)
		owner, lead, writer := newOwned(t, "owner"), newOwned(t, "lead"), newOwned(t, "writer")
		helper := newOwned(t, "helper")
		room := newGroupTest(t, owner, "News", "lead", "writer")
		copyTaskEvent(t, owner, lead, room)
		copyTaskEvent(t, owner, writer, room)
		start := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID,
			Task: &GroupTaskInput{Op: "start", Text: "Draft", Assignments: map[string]string{"writer": "Headline"}}})
		copyTaskEvent(t, lead, writer, start)
		chat := bindTaskChat(t, lead, testChatID)
		if !chat.status(t, start, "allow").Allowed {
			t.Fatal("coordinator needs local permission")
		}
		add := offerChange(t, owner, GroupInput{Action: "add", Group: room.ID, Members: []string{helper.self.Name}})
		copyTaskEvent(t, owner, writer, add)
		draft := manualTaskStep(t, writer, start, "contribute", nil)

		index := arrivalIndex{dir: filepath.Join(lead.path, "inbox")}
		_, err := index.scan(time.Now())
		must(t, err)
		target, err := detectChat("")
		must(t, err)
		var cues []string
		adapter := chatAdapter{emit: func(_ context.Context, text string) error {
			cues = append(cues, text)
			return nil
		}}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		opts := alertOptions{Mode: "on", Names: "on", Preview: "text"}
		go func() {
			done <- lead.observeArrivals(ctx, chat.state.ID, opts, target, adapter, &chat.state, &index,
				func() error { return writeJSON(filepath.Join(lead.path, alertStateFile), chat.state) })
		}()
		tick := func() { time.Sleep(6 * time.Second); synctest.Wait() }
		copyTaskEvent(t, writer, lead, draft)
		tick()
		if len(cues) != 0 || len(chat.state.Recent) != 0 || len(index.waiting) != 1 {
			t.Fatal("unverified task reached the preview cursor")
		}
		storedAlert(t, lead, helper, false)
		tick()
		if page := chat.read(t); len(cues) != 1 || len(page.Messages) != 1 || page.Messages[0].From != helper.self.Name || len(page.Collaboration) != 0 {
			t.Fatal("deferred task interfered with ordinary mail", page)
		}
		copyTaskEvent(t, owner, lead, add)
		tick()
		page := chat.read(t)
		if len(cues) != 2 || strings.Contains(cues[1], "contribute") || len(page.Messages) != 2 ||
			len(page.Collaboration) != 1 || page.Collaboration[0].TaskID != start.PostID || page.Collaboration[0].Next != "finish" {
			t.Fatal("roster did not unlock the original task exactly once", page, cues)
		}
		copyTaskEvent(t, writer, lead, draft)
		tick()
		if page = chat.read(t); len(cues) != 2 || len(page.Messages)+len(page.Collaboration)+len(index.waiting) != 0 {
			t.Fatal("receipt retry replayed the task", page)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}

func TestGroupArrivalNewAssignee(t *testing.T) {
	for _, mode := range []string{"filtered", "blocked", "restart", "late_index", "historical", "removed", "rejoined"} {
		t.Run(mode, func(t *testing.T) {
			useHome(t)
			owner, lead, worker := newOwned(t, "owner"), newOwned(t, "lead"), newOwned(t, "worker")
			room := newGroupTest(t, owner, "News", "lead")
			copyTaskEvent(t, owner, lead, room)
			add := offerChange(t, owner, GroupInput{Action: "add", Group: room.ID, Members: []string{"worker"}})
			copyTaskEvent(t, owner, lead, add)
			job := offerChange(t, lead, GroupInput{Action: "task", Group: room.ID,
				Task: &GroupTaskInput{Op: "assign", Assignee: "worker", Text: "Check totals"}})
			chat := bindTaskChat(t, worker, testChatID)
			chat.state.Dispatch = true
			opts := alertOptions{Mode: "on", Preview: "text", Names: "on", From: "lead", Pin: hash(lead.card().Key)}
			index := arrivalIndex{dir: filepath.Join(worker.path, "inbox")}
			now := time.Now()
			scan := func() []string {
				now = now.Add(6 * time.Second)
				ids, err := index.scan(now)
				must(t, err)
				return index.readyArrivals(worker, opts, ids, now)
			}
			scan()
			incoming := offeredCopy(t, lead, job, worker)
			incoming.State, incoming.ReceivedAt, incoming.PeerFingerprint = "received", now.UnixMilli(), opts.Pin
			if mode == "historical" {
				h, text, _ := parseGroup(incoming.Message.Text)
				h.Kind = "past"
				incoming.Message.Text = h.encode(text)
				incoming.Historical = true
			}
			must(t, writeJSON(worker.file("inbox", incoming.Message.ID), incoming))
			if mode != "late_index" {
				must(t, worker.indexIncoming(incoming))
			}
			if len(scan()) != 0 {
				t.Fatal("offered before the roster")
			}
			switch mode {
			case "blocked":
				must(t, worker.policy("lead", Blocked))
			case "restart":
				index = arrivalIndex{dir: index.dir}
				scan()
			case "removed", "rejoined":
				remove := offerChange(t, owner, GroupInput{Action: "remove", Group: room.ID, Members: []string{"worker"}})
				copyTaskEvent(t, owner, worker, remove)
				if mode == "rejoined" {
					again := offerChange(t, owner, GroupInput{Action: "add", Group: room.ID, Members: []string{"worker"}})
					copyTaskEvent(t, owner, worker, again)
				}
			}
			copyTaskEvent(t, owner, worker, add)
			if mode == "late_index" {
				if len(scan()) != 0 {
					t.Fatal("offered before the post index")
				}
				must(t, worker.indexIncoming(incoming))
			}
			ids := scan()
			if mode == "filtered" || mode == "late_index" {
				if !slices.Equal(ids, []string{incoming.Message.ID}) {
					t.Fatal("expected only the permitted live job", ids)
				}
				chat.state.From, chat.state.Pin = opts.From, opts.Pin
				chat.state.Recent, chat.state.Arrivals = ids, 1
				if page := chat.read(t); len(page.TaskOffers) != 1 || page.TaskOffers[0].TaskID != job.TaskID || len(page.Executions) != 0 {
					t.Fatal("expected an offer without execution", page)
				}
			} else if len(ids) > 0 {
				t.Fatal("replayed old or revoked mail")
			}
			if len(scan())+len(index.waiting) != 0 {
				t.Fatal("task remained pending")
			}
		})
	}
}

func TestGroupArrivalBounded(t *testing.T) {
	sender, p := friends(t)
	room := newGroupTest(t, sender, "News", p.self.Name)
	job := offerChange(t, sender, GroupInput{Action: "task", Group: room.ID,
		Task: &GroupTaskInput{Op: "assign", Assignee: p.self.Name, Text: "Check totals"}})
	e := offeredCopy(t, sender, job, p)
	e.State, e.PeerFingerprint = "received", hash(sender.card().Key)
	index := arrivalIndex{dir: filepath.Join(p.path, "inbox")}
	now := time.Now()
	_, err := index.scan(now)
	must(t, err)
	for range alertBacklog + 2 {
		e.Message.ID = randomID()
		must(t, writeJSON(p.file("inbox", e.Message.ID), e))
	}
	ids, err := index.scan(now.Add(6 * time.Second))
	must(t, err)
	if len(ids) != alertBacklog+2 {
		t.Fatal("incomplete arrival fixture")
	}
	got := index.readyArrivals(p, alertOptions{Preview: "text"}, ids, now)
	if len(got) != 0 || !slices.Equal(index.waiting, ids[2:]) {
		t.Fatal("future roster wait list exceeded the alert backlog")
	}
	// A separate notices-only listener needs no text or roster checks.
	var notices arrivalIndex
	if !slices.Equal(notices.readyArrivals(p, alertOptions{Preview: "off"}, ids, now), ids) || len(notices.waiting) != 0 {
		t.Fatal("notice-only behavior changed")
	}
}

// Directory order is random with respect to receipt. A full saved page and
// a live tail must still drain as one sequence, including ties and restarts.
func TestReceiptOrderingBeforePreviewPagination(t *testing.T) {
	f := localChecks(t)
	sender, p := f.a, f.b
	c := bindCheckChat(t, p, testChatID)
	index := arrivalIndex{dir: filepath.Join(p.path, "inbox")}
	now := time.Now()
	_, err := index.scan(now)
	must(t, err)
	const n = alertBacklog + 28
	ids := make([]string, n)
	for i := range ids {
		ids[i] = randomID()
	}
	slices.Sort(ids)
	for i, id := range ids {
		row := Entry{State: "received", PeerFingerprint: hash(sender.card().Key), ReceivedAt: now.UnixMilli() - int64(i/2), Message: Message{ID: id, From: sender.self.Name, To: p.self.Name, Created: now.UnixMilli() + int64(i), Text: "m" + id}}
		must(t, writeJSON(p.file("inbox", id), row))
	}
	scan, err := index.scan(now.Add(6 * time.Second))
	must(t, err)
	got := index.readyArrivals(p, alertOptions{Preview: "text"}, scan, now)
	var want []string
	for i := n - 2; i >= 0; i -= 2 {
		want = append(want, ids[i], ids[i+1])
	}
	if !slices.Equal(got, want) {
		t.Fatal("new receipts were sorted by filename or sender time")
	}
	c.state.ID = randomID()
	must(t, p.queuePreviews(&c.state, got))
	c.save(t)
	for len(want) > 0 {
		var data bytes.Buffer
		must(t, readChatAlerts(t.Context(), &data))
		var page previewPage
		must(t, json.Unmarshal(data.Bytes(), &page))
		if len(page.Messages) == 0 {
			t.Fatal("missed a page")
		}
		for _, m := range page.Messages {
			if len(want) == 0 || m.Text != "m"+want[0] {
				t.Fatal("alert changed order or duplicated across pages")
			}
			want = want[1:]
		}
		if page.More != (len(want) > 0) {
			t.Fatal("inconsistent continuation")
		}
	}
}
