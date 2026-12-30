package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func readRecentReviews(t *testing.T, p *Profile, before string) reviewRecentPage {
	t.Helper()
	v, err := p.recentReviews(t.Context(), before)
	must(t, err)
	raw, err := json.Marshal(v)
	must(t, err)
	if v.Reviews == nil || len(v.Reviews) > 12 || v.SourceNotice == "" ||
		bytes.Contains(raw, []byte("NO_EXPORT")) || bytes.Contains(raw, []byte(p.path)) {
		t.Fatal("recent review page missing metadata or leaked private data")
	}
	return v
}

func TestRecentReviewsAfterExpiryAndRename(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := namedReviewPair(t)
		a, b, c := f.a, f.b, newOwned(t, "third")
		ownName(t, b, "编辑")
		code := reviewPair(t, a, b)
		text := "NO_EXPORT What happens on retry?"
		old := reviewMsg(t, a, text, "ask", code, "--to", b.self.Name).entry.Message.ID
		deliver(t, f.x)
		answer := reviewMsg(t, b, "NO_EXPORT Test one retry.", "answer", code, "--reply-to", old).entry.Message.ID
		deliver(t, f.y)
		time.Sleep(time.Minute)
		q := reviewMsg(t, a, text, "request", "--to", b.self.Name).entry.Message.ID
		deliver(t, f.x)
		for _, id := range []string{old, q} {
			_, err := b.queueDirect(t.Context(), a.self.Name, "", "NO_EXPORT ordinary comment", nil, id)
			must(t, err)
			deliver(t, f.y)
		}
		_, err := a.queue(b.self.Name, text, nil)
		must(t, err)
		deliver(t, f.x)
		f.ask(t, text, hash([]byte("different file")))
		if got := readRecentReviews(t, b, ""); len(got.Reviews) != 0 {
			t.Fatal("included an incoming question or outgoing answer")
		}
		ownName(t, b, "终审")
		ownName(t, c, "编辑")
		time.Sleep(25 * time.Hour)
		rejectReview(t, a, errReviewUnavailable, reviewByID("read", b.self.Name, q)...)
		for _, file := range []string{reviewFile, reviewRequestFile} {
			must(t, os.Remove(filepath.Join(a.owner, file)))
		}
		// Neither a shared reservation nor the other participant's copies
		// are available. Only the asker's own question and answer remain.
		must(t, os.Remove(b.file("inbox", old)))
		must(t, os.Remove(b.file("sent", answer)))
		a, err = namedProfile(a.self.Name)
		must(t, err)
		root := &Profile{path: a.owner}
		before := taskHistoryDisk(t, root)
		page := readRecentReviews(t, a, "")
		if !maps.Equal(before, taskHistoryDisk(t, root)) {
			t.Fatal("lookup changed a mailbox, permission, marker or invitation")
		}
		if len(page.Reviews) != 2 || page.NextBefore != "" {
			t.Fatal("lost a review or included ordinary and file-check mail", page)
		}
		for i, got := range page.Reviews {
			if got.QuestionID != []string{q, old}[i] || got.ReviewAnswerID != []string{"", answer}[i] ||
				got.Created <= 0 || got.Peer != b.self.Name || !got.OnDevice || got.State != "delivered" || got.DisplayName != "终审" || got.SharedAlias != "" {
				t.Fatal("selected by alias, wrong direction or latest comment", got)
			}
		}
		_, err = a.editAlias(t.Context(), AliasEdit{Action: "set", Handle: b.self.Name, Agent: "我的备注"})
		must(t, err)
		for _, name := range []string{"终审", "结算复核", ""} {
			if name != "终审" {
				ownName(t, b, name)
			}
			before := taskHistoryDisk(t, root)
			page := readRecentReviews(t, a, "")
			if len(page.Reviews) != 2 || !maps.Equal(before, taskHistoryDisk(t, root)) {
				t.Fatal("reading current labels changed review state")
			}
			for _, got := range page.Reviews {
				if got.DisplayName != "我的备注" || got.SharedAlias != name || got.Peer != b.self.Name {
					t.Fatal("private note or current self alias did not follow original key", got)
				}
			}
			var local bytes.Buffer
			must(t, localAgentList(&local))
			if bytes.Contains(local.Bytes(), []byte("我的备注")) || name != "" && !bytes.Contains(local.Bytes(), []byte(name)) {
				t.Fatal("local picker showed private note or lost reviewer name")
			}
		}
	})
}

func TestRecentReviewsQueueAndBinding(t *testing.T) {
	a, b := localReviewers(t)
	if got := readRecentReviews(t, a, ""); len(got.Reviews) != 0 || got.NextBefore != "" {
		t.Fatal("unexpected reviews in empty profile")
	}
	must(t, a.policy(b.self.Name, Send))
	q := reviewMsg(t, a, "NO_EXPORT pending", "request", "--to", b.self.Name).entry.Message.ID
	check := func(want string) {
		t.Helper()
		got := readRecentReviews(t, a, "").Reviews
		if len(got) != 1 || got[0].QuestionID != q || got[0].State != want || got[0].ReviewAnswerID != "" || b.regularMessage("inbox", q) {
			t.Fatal("query approved or delivered a request, or misstated its state", want, got)
		}
	}
	check("awaiting_owner")
	must(t, a.decide(q, "approve"))
	check("queued")
	runReview(t, a, reviewByID("cancel", b.self.Name, q)...)
	check("cancelled")
	if len(names(filepath.Join(a.path, "outbox"))) != 0 {
		t.Fatal("cancelled question requeued")
	}
	dead, cancel := context.WithCancel(t.Context())
	cancel()
	if v, err := a.recentReviews(dead, ""); !errors.Is(err, context.Canceled) || v.Reviews != nil {
		t.Fatal("returned data after cancellation", err)
	}
	t.Setenv("CODEX_THREAD_ID", testChatID)
	if _, err := a.recentReviews(t.Context(), ""); !errors.Is(err, errFollowIdentity) {
		t.Fatal("unbound chat obtained results", err)
	}
	must(t, a.rememberHere(t.Context(), new(bytes.Buffer)))
	check("cancelled")
	if v, err := b.recentReviews(t.Context(), ""); !errors.Is(err, errChatConflict) || v.Reviews != nil {
		t.Fatal("read another chat's history", err)
	}
}

func TestRecentReviewsContacts(t *testing.T) {
	f := namedReviewPair(t)
	a, b := f.a, f.b
	q := reviewMsg(t, a, "NO_EXPORT", "request", "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	hidden := func() {
		t.Helper()
		if page := readRecentReviews(t, a, ""); len(page.Reviews) != 0 || page.NextBefore != "" {
			t.Fatal("leaked a blocked or replaced contact")
		}
		if page, err := a.recentReviews(t.Context(), q); !errors.Is(err, errReviewRecentCursor) || page.Reviews != nil {
			t.Fatal("stale contact still selected a page", err)
		}
	}
	for p, name := range map[*Profile]string{a: b.self.Name, b: a.self.Name} {
		must(t, p.policy(name, Blocked))
		hidden()
		must(t, p.policy(name, Free))
	}
	account, err := loadOwner(a.owner)
	must(t, err)
	other := account
	other.Local = []Card{a.card()}
	other.Remote = []Card{b.card()}
	must(t, other.save(a.owner))
	got := readRecentReviews(t, a, "").Reviews
	if len(got) != 1 || got[0].OnDevice || got[0].PeerRunning != nil || got[0].SharedAlias != "" || got[0].Peer != b.self.Name {
		t.Fatal("treated a linked device as a local reviewer", got)
	}
	// The verified roster can pause a formerly linked peer before the
	// local address book changes. A stale local row cannot override it.
	session := deviceSession{UID: randomID(), Device: randomID(), Local: other.ID}
	paused := onlineMember{b.card(), randomID(), false}
	server := serverDirectory{UID: session.UID, Device: session.Device, Agents: []onlineMember{{a.card(), session.Device, true}},
		Roster: &directoryRoster{Devices: []directoryDevice{{session.Device, "Desktop"}, {paused.Device, "Laptop"}}, Paused: []onlineMember{paused}}}
	d, err := session.snapshot(a.owner, other, server, time.Now())
	must(t, err)
	roster := filepath.Join(a.owner, directoryPath)
	must(t, writeJSON(roster, d))
	hidden()
	must(t, os.Remove(roster))
	other.Remote = nil
	other.Removed = []Card{b.card()}
	must(t, other.save(a.owner))
	hidden()
	other.Removed = nil
	other.Local = []Card{a.card(), cloudCard(t, b.self.Name)}
	must(t, other.save(a.owner))
	hidden()
}

func TestRecentReviewsVerifyOriginalAndAnswer(t *testing.T) {
	f := namedReviewPair(t)
	a, b := f.a, f.b
	q := reviewMsg(t, a, "NO_EXPORT", "request", "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	r := reviewMsg(t, b, "NO_EXPORT", reviewByID("answer", a.self.Name, q)...).entry.Message.ID
	deliver(t, f.y)
	check := func(question, answer bool) {
		t.Helper()
		got := readRecentReviews(t, a, "").Reviews
		if !question {
			if len(got) != 0 {
				t.Fatal("unverified question escaped")
			}
			return
		}
		if len(got) != 1 || got[0].QuestionID != q || answer && got[0].ReviewAnswerID != r || !answer && got[0].ReviewAnswerID != "" {
			t.Fatal("wrong formal answer", got)
		}
	}
	check(true, true)
	for _, part := range []struct{ folder, id string }{{"sent", q}, {"inbox", r}} {
		question := part.id == q
		path := a.file(part.folder, part.id)
		original := reviewBytes(t, path)
		var clean Entry
		must(t, json.Unmarshal(original, &clean))
		for _, edit := range []func(*Entry){
			func(e *Entry) { e.Route = "direct" },
			func(e *Entry) { e.Replies = false },
			func(e *Entry) { e.Historical = true },
			func(e *Entry) { e.PeerFingerprint = hash([]byte("replacement")) },
			func(e *Entry) { e.Message.ReplyTo = randomID() },
			func(e *Entry) { e.Message.NamedReview = false },
			func(e *Entry) { e.Message.Text = groupPrefix + "NO_EXPORT" },
			func(e *Entry) { e.Message.Files = []Attachment{{Name: "NO_EXPORT"}} },
		} {
			e := clean
			edit(&e)
			storePageEntry(t, a, part.folder, e)
			check(!question, false)
		}
		corrupt := clean
		corrupt.Message.Text = "NO_EXPORT changed"
		must(t, writeJSON(path, corrupt))
		check(!question, false)
		must(t, os.WriteFile(path, original, 0600))
		marker := filepath.Join(a.owner, reviewMailDir, part.id)
		stamp := reviewBytes(t, marker)
		for _, bad := range []string{"damaged", hash([]byte("another question"))} {
			must(t, os.WriteFile(marker, []byte(bad), 0600))
			check(!question, false)
		}
		must(t, os.Remove(marker))
		check(!question, false)
		must(t, os.WriteFile(marker, stamp, 0600))
		check(true, true)
	}
	// Do not choose between two even if they both carry compatible proofs.
	var duplicate Entry
	must(t, readJSON(a.file("inbox", r), &duplicate))
	duplicate.Message.ID = randomID()
	storePageEntry(t, a, "inbox", duplicate)
	must(t, a.markReviewMail(duplicate.Message.ID, a.savedReviewStamp(q)))
	if page, err := a.recentReviews(t.Context(), ""); !errors.Is(err, errFollowData) || page.Reviews != nil {
		t.Fatal("chose between conflicting answers", err)
	}
}

func TestRecentReviewsStablePages(t *testing.T) {
	a, b := localReviewers(t)
	c := newOwned(t, "third")
	id := func(n int) string { return fmt.Sprintf("%032x", n) }
	save := func(n int, created int64) {
		peer := []*Profile{b, c}[n%2]
		e := Entry{State: "delivered", Route: "local", Replies: true, PeerFingerprint: hash(peer.card().Key), Message: Message{
			ID: id(n), From: a.self.Name, To: peer.self.Name, Created: created, Text: "NO_EXPORT", NamedReview: true,
		}}
		storePageEntry(t, a, "sent", e)
		must(t, a.markReviewMail(id(n), namedReviewKey(id(n))))
	}
	for n := 1; n <= 25; n++ {
		save(n, 100)
	}
	// More than one directory batch of unrelated, unreadable messages.
	// The first filter is the formal stamp, never a text match.
	for i := range 145 {
		must(t, os.WriteFile(a.file("sent", id(1000+i)), []byte("{"), 0600))
	}
	ordinary, err := a.queue(b.self.Name, "NO_EXPORT "+id(13), nil)
	must(t, err)
	before := ""
	for i, n := range []int{12, 12, 1} {
		page := readRecentReviews(t, a, before)
		if len(page.Reviews) != n {
			t.Fatal("wrong page length", i, len(page.Reviews))
		}
		for j, got := range page.Reviews {
			if got.QuestionID != id(25-i*12-j) {
				t.Fatal("duplicate, missing or out of order", got)
			}
		}
		before = page.NextBefore
		if i < 2 && before != page.Reviews[n-1].QuestionID || i == 2 && before != "" {
			t.Fatal("incorrect cursor")
		}
		if i == 0 {
			save(50, 101)
		}
	}
	must(t, os.Remove(filepath.Join(a.owner, reviewMailDir, id(14))))
	for _, bad := range []string{"../x", strings.Repeat("a", 33), id(999), id(14), ordinary.Message.ID} {
		if page, err := a.recentReviews(t.Context(), bad); !errors.Is(err, errReviewRecentCursor) || page.Reviews != nil || page.NextBefore != "" {
			t.Fatal("bad page boundary returned a result", err)
		}
	}
}

// Exercise a change at the boundary between scanning and returning a page,
// without relying on the timing of a second goroutine.
func TestRecentReviewsChangedDuringLookup(t *testing.T) {
	f := namedReviewPair(t)
	a, b := f.a, f.b
	q := reviewMsg(t, a, "NO_EXPORT", "request", "--to", b.self.Name).entry.Message.ID
	deliver(t, f.x)
	answer := reviewMsg(t, b, "NO_EXPORT", reviewByID("answer", a.self.Name, q)...).entry.Message.ID
	deliver(t, f.y)
	owner, err := a.members()
	must(t, err)
	peers := map[string]recentReviewPeer{}
	rows, err := a.recentReviewQuestions(t.Context(), owner, reviewReadInput{}, peers)
	must(t, err)
	must(t, a.recentReviewAnswers(t.Context(), rows, peers))
	if len(rows) != 1 || rows[0].ReviewAnswerID != answer {
		t.Fatal("missing bound answer before verification")
	}
	reject := func(want error) {
		t.Helper()
		page, err := a.verifiedRecentReviews(t.Context(), owner.ID, peers, rows, reviewReadInput{})
		if !errors.Is(err, want) || page.Reviews != nil || page.NextBefore != "" {
			t.Fatal("a stale page disclosed results", err)
		}
	}
	must(t, b.policy(a.self.Name, Blocked))
	reject(errBlocked)
	must(t, b.policy(a.self.Name, Free))
	must(t, os.Remove(a.file("inbox", answer)))
	reject(errFollowData)
}

func TestRecentReviewsReportLocalReceiverSeparately(t *testing.T) {
	a, b := localReviewers(t)
	q := reviewMsg(t, a, "NO_EXPORT receiver snapshot", "request", "--to", b.self.Name).entry.Message.ID
	root := &Profile{path: a.owner}
	check := func(status string) {
		t.Helper()
		before := taskHistoryDisk(t, root)
		page := readRecentReviews(t, a, "")
		if !maps.Equal(before, taskHistoryDisk(t, root)) {
			t.Fatal("recent reviews changed a profile")
		}
		if page.Running == nil || *page.Running || len(page.Reviews) != 1 || page.Reviews[0].QuestionID != q {
			t.Fatalf("bad local state %#v", page)
		}
		row := page.Reviews[0]
		got := "unknown"
		if row.PeerRunning != nil {
			got = fmt.Sprint(*row.PeerRunning)
		}
		if status != got {
			t.Fatalf("peer running = %s, want %s", got, status)
		}
		raw, err := json.Marshal(row)
		must(t, err)
		if status == "unknown" && bytes.Contains(raw, []byte("peer_running")) || status != "unknown" && !bytes.Contains(raw, []byte(`"peer_running":`+status)) {
			t.Fatalf("bad snapshot %s", raw)
		}
	}
	check("false")
	lock, err := b.profileLock(endpointLockFile)
	must(t, err)
	check("true")
	must(t, lock.Close())
	check("false")
	path := filepath.Join(b.path, endpointLockFile)
	must(t, os.Remove(path))
	must(t, os.Mkdir(path, 0700))
	check("unknown")
}
