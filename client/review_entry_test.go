package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const entryA = "11111111-0000-4000-a000-000000000001"
const entryB = "22222222-0000-4000-a000-000000000002"

func entryHost(t *testing.T, session string) {
	t.Helper()
	t.Setenv("CODEX_THREAD_ID", session)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
}

func enterReview(t *testing.T, args ...string) reviewEntryResult {
	t.Helper()
	var out bytes.Buffer
	must(t, reviewEntry(t.Context(), append(args, "--require-version", version), &out))
	for _, s := range []string{"account", "share_directory", "join_from_another_chat", "contacts", "mcp_args", "key", "session_id", "token"} {
		if bytes.Contains(out.Bytes(), []byte(`"`+s+`":`)) {
			t.Fatalf("unrelated field %s", s)
		}
	}
	var v reviewEntryResult
	dec := json.NewDecoder(&out)
	dec.DisallowUnknownFields()
	must(t, dec.Decode(&v))
	if v.Version != version || v.Self == "" || v.State == "" {
		t.Fatal("missing verified identity or version")
	}
	return v
}

func denyEntry(t *testing.T, want error, args ...string) {
	t.Helper()
	var out bytes.Buffer
	err := reviewEntry(t.Context(), append(args, "--require-version", version), &out)
	if err == nil || want != nil && !errors.Is(err, want) || out.Len() != 0 {
		t.Fatalf("entry returned %v, %d bytes, want %v", err, out.Len(), want)
	}
}

func entryCount(t *testing.T, want int) {
	t.Helper()
	dir, err := accountDirectory(false)
	if os.IsNotExist(err) && want == 0 {
		return
	}
	must(t, err)
	a, err := loadOwner(dir)
	if os.IsNotExist(err) && want == 0 {
		return
	}
	must(t, err)
	stages, err := filepath.Glob(filepath.Join(dir, ".review-new-*"))
	must(t, err)
	dirs, err := filepath.Glob(filepath.Join(dir, "id-*"))
	must(t, err)
	if len(a.Local) != want || len(dirs) != want || len(stages) > 0 {
		t.Fatalf("profiles=%d dirs=%d pending=%d expected=%d", len(a.Local), len(dirs), len(stages), want)
	}
}

func TestReviewEntryRejectsBeforeEnrollment(t *testing.T) {
	useHome(t)
	entryHost(t, entryA)
	for _, args := range [][]string{
		{}, {"invite"}, {"invite", "--create-if-missing", "--require-version", "other"},
		{"ask", "--require-version", version}, {"answer", "--require-version", version},
		{"accept", newReviewCode(), "--require-version", version},
	} {
		var out bytes.Buffer
		if err := reviewEntry(t.Context(), args, &out); err == nil || out.Len() > 0 {
			t.Fatal("malformed bootstrap accepted")
		}
	}
	for _, tail := range [][]string{
		{"--create-if-missing", "--create-if-missing"}, {"--new-unbound", "name", "--create-if-missing"},
		{"--create-if-missing", "--new-unbound", "name"}, {"--require-version", version},
		{"--online"}, {"--here"}, {"--as", "agent"}, {"--to", "x"}, {"--wait", "1"}, {"--files", "local"},
		{"--foreground", "0"}, {"--foreground", "241"}, {"--foreground", "1", "--foreground", "1"},
		{"--new-unbound", "me"}, {"--new-unbound", "../file"},
	} {
		denyEntry(t, nil, append([]string{"accept", newReviewCode(), "--from", "author"}, tail...)...)
	}
	denyEntry(t, nil, "invite", "--foreground", "1")
	denyEntry(t, errChatConflict, "invite", "--new-unbound", "name")
	t.Setenv("CLAUDE_CODE_SESSION_ID", entryB)
	denyEntry(t, errNoChatIdentity, "invite", "--create-if-missing")
	entryHost(t, "invalid")
	denyEntry(t, errNoChatIdentity, "invite", "--create-if-missing")
	entryHost(t, "")
	denyEntry(t, errReviewUnbound, "invite", "--create-if-missing")
	if _, err := accountDirectory(false); !os.IsNotExist(err) {
		t.Fatal("invalid call created account data")
	}
}

func TestReviewEntryBoundAndConflict(t *testing.T) {
	useHome(t)
	entryHost(t, entryA)
	old := newOwned(t, "other")
	denyEntry(t, errFollowIdentity, "invite")
	v := enterReview(t, "invite", "--create-if-missing")
	if v.Session != sessionSingle || !v.CreatedIdentity || v.Role != "asker" || v.Self == "other" || v.Running == nil || *v.Running {
		t.Fatal("unsafe invite")
	}
	target, _ := inspectChat("")
	p, alerts, err := target.binding()
	must(t, err)
	if alerts || p == nil || p.self.Name != v.Self {
		t.Fatal("identity was not bound separately from alerts")
	}
	denyEntry(t, errReviewInProgress, "invite", "--create-if-missing")
	denyEntry(t, errReviewUnavailable, "accept", v.Code, "--from", v.Self)
	runReview(t, p, "cancel", v.Code)
	second := enterReview(t, "invite")
	if second.CreatedIdentity || second.Self != v.Self || second.Code == v.Code {
		t.Fatal("bound identity changed")
	}
	conflict := filepath.Join(p.owner, ".chat-"+target.digest()+".json")
	must(t, writeJSON(conflict, chatOwner{old.self.Name, hash(old.card().Key)}))
	denyEntry(t, errChatConflict, "invite", "--create-if-missing")
	entryCount(t, 2)
}

func TestReviewEntryNoSessionNeedsUnusedHandle(t *testing.T) {
	useHome(t)
	entryHost(t, "")
	invite := enterReview(t, "invite", "--new-unbound", "author")
	denyEntry(t, errNameTaken, "invite", "--new-unbound", "author")
	denyEntry(t, errReviewUnbound, "invite", "--create-if-missing")
	denyEntry(t, errReviewUnbound, "accept", invite.Code, "--from", "author", "--create-if-missing")
	denyEntry(t, errNameTaken, "accept", invite.Code, "--from", "author", "--new-unbound", "author")
	accepted := enterReview(t, "accept", invite.Code, "--from", "@author", "--new-unbound", "reviewer")
	if accepted.Self != "reviewer" || accepted.Session != sessionNone || !accepted.CreatedIdentity || accepted.Code != "" {
		t.Fatal("unbound handle lost")
	}
	denyEntry(t, errReviewUnavailable, "accept", invite.Code, "--from", "author", "--new-unbound", "third")
	denyEntry(t, errReviewUnavailable, "accept", invite.Code, "--from", "author", "--new-unbound", "reviewer")
	dir, err := accountDirectory(false)
	must(t, err)
	names, err := filepath.Glob(filepath.Join(dir, ".chat-*"))
	must(t, err)
	if len(names) != 0 {
		t.Fatal("unexpected session binding")
	}
	entryCount(t, 2)
}

func TestReviewEntryBadSenderNoWrites(t *testing.T) {
	useHome(t)
	entryHost(t, entryA)
	start := enterReview(t, "invite", "--create-if-missing")
	a, err := namedProfile(start.Self)
	must(t, err)
	entryHost(t, entryB)
	path := filepath.Join(a.owner, reviewFile)
	membership := reviewBytes(t, filepath.Join(a.owner, "account.json"))
	invite := reviewBytes(t, path)
	denyEntry(t, errReviewUnavailable, "accept", start.Code, "--from", "wrong", "--create-if-missing")
	denyEntry(t, errReviewUnavailable, "accept", newReviewCode(), "--from", start.Self, "--create-if-missing")
	busy, err := a.endpointLock()
	must(t, err)
	denyEntry(t, errReviewForegroundBusy, "accept", start.Code, "--from", start.Self, "--create-if-missing")
	must(t, busy.Close())
	if !bytes.Equal(invite, reviewBytes(t, path)) {
		t.Fatal("failed claim changed invitation")
	}
	for _, bad := range []string{"expired", "pin", "remote", "invalid"} {
		var book reviewBook
		must(t, json.Unmarshal(invite, &book))
		row := book.Items[reviewKey(start.Code)]
		switch bad {
		case "expired":
			row.Created = time.Now().UnixMilli() - reviewTTL - 1
		case "pin":
			row.A.Pin = strings.Repeat("0", 64)
		case "remote":
			owner, err := loadOwner(a.owner)
			must(t, err)
			owner.Remote, owner.Local = owner.Local, nil
			must(t, owner.save(a.owner))
		case "invalid":
			book.Owner = randomID()
		}
		book.Items[reviewKey(start.Code)] = row
		must(t, writeJSON(path, book))
		before := reviewBytes(t, path)
		denyEntry(t, nil, "accept", start.Code, "--from", start.Self, "--create-if-missing")
		if !bytes.Equal(before, reviewBytes(t, path)) {
			t.Fatal("bad metadata modified")
		}
		must(t, os.WriteFile(filepath.Join(a.owner, "account.json"), membership, 0600))
		entryCount(t, 1)
	}
	must(t, os.WriteFile(path, invite, 0600))
	if target, _ := inspectChat(""); target.digest() == "" {
		t.Fatal("missing session")
	}
	got := enterReview(t, "accept", start.Code, "--from", start.Self, "--create-if-missing")
	retry := enterReview(t, "accept", start.Code, "--from", start.Self, "--create-if-missing", "--foreground", "1")
	if got.Role != "reviewer" || !got.CreatedIdentity || got.Reused || retry.CreatedIdentity || !retry.Reused || retry.Question != nil || retry.Accepted != got.Accepted || retry.ForegroundStatus != "" {
		t.Fatal("unsafe second claim")
	}
	entryCount(t, 2)
}

func TestReviewEntryRacingClaimAndCancel(t *testing.T) {
	useHome(t)
	entryHost(t, entryA)
	args := []string{"invite", "--create-if-missing", "--require-version", version}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := reviewEntry(ctx, args, io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled enrollment was not stopped")
	}
	entryCount(t, 0)
	results := make(chan error, 2)
	response := make(chan reviewEntryResult, 2)
	race := func(options []string) {
		var out bytes.Buffer
		err := reviewEntry(t.Context(), options, &out)
		if err == nil {
			var result reviewEntryResult
			err = json.Unmarshal(out.Bytes(), &result)
			if err == nil {
				response <- result
			}
		}
		results <- err
	}
	go race(args)
	go race(args)
	for _, want := range []error{errReviewInProgress, errReviewUnavailable} {
		first, second := <-results, <-results
		if first == nil {
			first, second = second, first
		}
		if !errors.Is(first, want) || second != nil {
			t.Fatalf("concurrent mutation: %v / %v", first, second)
		}
		winner := <-response
		if want == errReviewInProgress {
			entryCount(t, 1)
			entryHost(t, "")
			for _, name := range []string{"first", "second"} {
				go race([]string{"accept", winner.Code, "--from", winner.Self, "--require-version", version, "--new-unbound", name})
			}
		} else if winner.Role != "reviewer" || winner.State != "accepted" {
			t.Fatal("claim failed")
		}
	}
	entryCount(t, 2)
}

func TestReviewEntryPreservesPolicyAndListener(t *testing.T) {
	a, b := localReviewers(t)
	invite := runReview(t, a, "invite")
	args := []string{"accept", invite.Code, "--from", a.self.Name, "--create-if-missing"}
	entryHost(t, entryB)
	target, _ := inspectChat("")
	must(t, target.saveIdentity(b))
	must(t, a.policy(b.self.Name, Blocked))
	denyEntry(t, errReviewUnavailable, args...)
	must(t, a.policy(b.self.Name, Free))
	must(t, b.policy(a.self.Name, Blocked))
	denyEntry(t, errReviewUnavailable, args...)
	must(t, b.policy(a.self.Name, Both))
	f, err := b.endpointLock()
	must(t, err)
	denyEntry(t, errReviewForegroundBusy, args...)
	if active := reviewRunning(b); active == nil || !*active {
		t.Fatal("receiver changed")
	}
	must(t, f.Close())
	ok := enterReview(t, args...)
	if ok.Policy != Both || ok.CreatedIdentity || ok.Self != b.self.Name {
		t.Fatal("lost existing policy")
	}
	entryCount(t, 2)
}

func TestReviewEntryNeverReplaysPriorAnswer(t *testing.T) {
	f := localChecks(t)
	a, b := f.a, f.b
	code := reviewPair(t, a, b)
	q := reviewMsg(t, a, "approved question", "ask", code, "--to", b.self.Name)
	deliver(t, f.x)
	answer := reviewMsg(t, b, "approved answer", "answer", code, "--reply-to", q.entry.Message.ID)
	path := b.file("outbox", answer.entry.Message.ID)
	pending := reviewBytes(t, path)
	entryHost(t, entryB)
	target, _ := inspectChat("")
	must(t, target.saveIdentity(b))
	v := enterReview(t, "accept", code, "--from", a.self.Name, "--foreground", "1")
	if !v.Reused || v.Question != nil || v.Answer != nil || v.Receipt != nil || v.ForegroundStatus != "" {
		t.Fatal("replayed previous review")
	}
	_, err := b.reviewAction(t.Context(), reviewRequest{op: "read", key: reviewKey(code), questionOnly: true})
	if !errors.Is(err, errReviewUnavailable) || !bytes.Equal(pending, reviewBytes(t, path)) {
		t.Fatal("answer replayed")
	}
}

func TestReviewEntryPublishFailures(t *testing.T) {
	useHome(t)
	entryHost(t, entryA)
	denyEntry(t, errFollowIdentity, "invite")
	dir, err := accountDirectory(true)
	must(t, err)
	target, _ := inspectChat("")
	pointer := filepath.Join(dir, ".chat-"+target.digest()+identitySuffix+".json")
	stage, err := os.MkdirTemp(dir, ".review-new-")
	must(t, err)
	p, err := initProfile(stage, "new-author")
	must(t, err)
	p.owner = dir
	e := reviewEnrollment{target: target, staged: true}
	off := false
	v := reviewResult{Running: &off}
	a := ownerAccount{ID: randomID(), Local: []Card{p.card()}}
	// Failing to stage the book must not publish the identity.
	if err = e.publish(t.Context(), p, a, v, filepath.Join(dir, "missing", reviewFile), reviewBook{}); err == nil {
		t.Fatal("unwritable book accepted")
	}
	if _, err = os.Lstat(pointer); !os.IsNotExist(err) {
		t.Fatal("binding published without book")
	}
	// A failed account save after the pointer was prepared must undo only
	// that new pointer and return the private profile to its staging path.
	a.ID = "invalid"
	if err = e.commit(t.Context(), p, a, v); !errors.Is(err, errMembership) {
		t.Fatal(err)
	}
	if _, err = os.Lstat(pointer); !os.IsNotExist(err) {
		t.Fatal("failed registration left a binding")
	}
	if _, err = os.Lstat(memberPath(dir, "new-author")); !os.IsNotExist(err) {
		t.Fatal("unregistered profile became visible")
	}
	if _, err = os.Stat(filepath.Join(stage, "identity.json")); err != nil {
		t.Fatal("private stage lost")
	}
	// If a crash leaves a pointer without a membership, refuse to guess.
	must(t, writeJSON(pointer, chatOwner{p.self.Name, hash(p.card().Key)}))
	denyEntry(t, errChatIdentity, "invite", "--create-if-missing")
	if _, err = os.Lstat(filepath.Join(dir, "account.json")); !os.IsNotExist(err) {
		t.Fatal("created duplicate after interrupted enrollment")
	}
}

func TestReviewEntryBlockedNewPeerNotPublished(t *testing.T) {
	useHome(t)
	entryHost(t, "")
	a := newOwned(t, "writer")
	code := runReview(t, a, "invite").Code
	dir := filepath.Join(a.path, "personal")
	must(t, os.MkdirAll(dir, 0700))
	// A damaged local policy must never be overwritten by a new identity.
	policy := a.file("personal", "candidate")
	must(t, os.WriteFile(policy, []byte("invalid"), 0600))
	path := filepath.Join(a.owner, reviewFile)
	before := reviewBytes(t, path)
	denyEntry(t, errReviewUnavailable, "accept", code, "--from", "writer", "--new-unbound", "candidate")
	entryCount(t, 1)
	if !bytes.Equal(before, reviewBytes(t, path)) || string(reviewBytes(t, policy)) != "invalid" {
		t.Fatal("changed policy or invitation on rejection")
	}
}

func TestReviewEntryWriteLostDoesNotDuplicate(t *testing.T) {
	useHome(t)
	entryHost(t, entryA)
	args := []string{"invite", "--create-if-missing", "--require-version", version}
	r, w := io.Pipe()
	must(t, r.Close())
	err := reviewEntry(t.Context(), args, w)
	must(t, w.Close())
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("dropped response reported success")
	}
	denyEntry(t, errReviewInProgress, "invite", "--create-if-missing")
	entryCount(t, 1)
	dir, err := accountDirectory(false)
	must(t, err)
	a, err := loadOwner(dir)
	must(t, err)
	book, err := readReviewBook(filepath.Join(dir, reviewFile), a.ID, time.Now().UnixMilli())
	must(t, err)
	if len(book.Items) != 1 {
		t.Fatal("retry issued multiple invitations")
	}
}
