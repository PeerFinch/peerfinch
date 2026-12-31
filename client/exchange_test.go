package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Use the same named-agent dispatcher as the CLI, with a synthetic private
// configuration home and no real host, login, receiver or network.
func exchangeHere(t *testing.T) (*Profile, chatTarget) {
	t.Helper()
	target := identityChat(t)
	p, err := joinChat(t.Context(), "writer", "", "", true)
	must(t, err)
	return p, target
}

func exchangeInput(c Card, policy string) string {
	link := cardPrefix + c.encode()
	if policy == "" {
		return fmt.Sprintf(`{"link":%q}`, link)
	}
	return fmt.Sprintf(`{"link":%q,"peer":%q,"fingerprint":%q,"policy":%q}`, link, c.Name, hash(c.Key)[:24], policy)
}

func exchangeCall(t *testing.T, input string, args ...string) map[string]string {
	t.Helper()
	var out bytes.Buffer
	must(t, selectAgent(t.Context(), args, strings.NewReader(input), &out))
	var result map[string]string
	must(t, json.Unmarshal(out.Bytes(), &result))
	return result
}

func exchangeDeny(t *testing.T, input string, args ...string) error {
	t.Helper()
	var out bytes.Buffer
	err := selectAgent(t.Context(), args, strings.NewReader(input), &out)
	if err == nil || out.Len() != 0 {
		t.Fatalf("expected refusal without output, got %v and %d bytes", err, out.Len())
	}
	for _, secret := range []string{os.Getenv("HOME"), testChatID, entryA, entryB, "synthetic-recovery", "private-note", "pf1."} {
		if secret != "" && strings.Contains(err.Error(), secret) {
			t.Fatalf("error included private data or the supplied card: %v", err)
		}
	}
	return err
}

func exchangeRefuseCard(t *testing.T, p *Profile, c Card) {
	t.Helper()
	exchangeDeny(t, exchangeInput(c, ""), "as", p.self.Name, "exchange", "check")
	exchangeDeny(t, exchangeInput(c, Free), "as", p.self.Name, "exchange", "add", "--approved")
}

func exchangeAssertOwn(t *testing.T, got map[string]string, p *Profile) {
	t.Helper()
	want := map[string]string{"self": p.self.Name, "own_link": cardPrefix + p.card().encode(), "own_fingerprint": hash(p.card().Key)[:24]}
	if !maps.Equal(got, want) {
		t.Fatal("show returned private fields or a different identity", got)
	}
}

func TestExchangeHelpAndApprovalOnly(t *testing.T) {
	identityChat(t)
	for _, args := range [][]string{{"help", "exchange"}, {"exchange", "--help"}, {"as", "writer", "exchange", "--help"}} {
		if help := cliHelp(args); help != exchangeUsage || !strings.Contains(help, "24 fingerprint") || !strings.Contains(help, "stdin") ||
			!strings.Contains(help, "exchange show --new-unbound HANDLE --approved") {
			t.Fatal("missing focused exchange help")
		}
	}
	for _, args := range [][]string{
		{}, {"show"}, {"show", "--approved"}, {"show", "--create-if-missing"},
		{"show", "--online"}, {"show", "--create-if-missing", "--approved", "--online"},
		{"show", "--create-if-missing", "--approved", "--approved"},
		{"show", "--create-if-missing", "--create-if-missing", "--approved"},
		{"show", "--approved", "--create-if-missing"}, {"show", "writer"}, {"check"}, {"add", "--approved"},
	} {
		exchangeDeny(t, "", append([]string{"exchange"}, args...)...)
	}
	for _, ids := range [][2]string{{"", ""}, {"bad", ""}, {"", "invalid"}, {entryA, entryB}, {entryA, entryA}} {
		t.Setenv("CODEX_THREAD_ID", ids[0])
		t.Setenv("CLAUDE_CODE_SESSION_ID", ids[1])
		exchangeDeny(t, "", "exchange", "show", "--create-if-missing", "--approved")
	}
	if _, err := accountDirectory(false); !os.IsNotExist(err) {
		t.Fatal("invalid or unapproved command created account data")
	}
	entryHost(t, entryA)
	dir, err := accountDirectory(true)
	must(t, err)
	err = exchangeDeny(t, "", "exchange", "show")
	if !errors.Is(err, errExchangeNewChat) || !strings.Contains(err.Error(), "approval") || !strings.Contains(err.Error(), "help exchange") {
		t.Fatalf("new chat did not get a safe next step: %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("show changed an empty agents directory")
	}
}

func TestExchangeNewUnboundApproval(t *testing.T) {
	identityChat(t)
	entryHost(t, "")
	for _, name := range []string{"", "me", "@writer", " new", "new ", "Agent", "1agent", "a/b", "..", "new\n", strings.Repeat("a", 32)} {
		exchangeDeny(t, "", "exchange", "show", "--new-unbound", name, "--approved")
	}
	for _, args := range [][]string{
		{"show"}, {"show", "--create-if-missing", "--approved"}, {"show", "--new-unbound"},
		{"show", "--new-unbound", "writer"}, {"show", "--approved", "--new-unbound", "writer"},
		{"show", "--new-unbound", "writer", "--approved", "--approved"},
		{"show", "--new-unbound", "writer", "--create-if-missing", "--approved"},
		{"show", "--new-unbound", "writer", "--approved", "--online"},
		{"add", "--new-unbound", "writer", "--approved"}, {"check", "--new-unbound", "writer", "--approved"},
	} {
		exchangeDeny(t, "", append([]string{"exchange"}, args...)...)
	}
	for _, ids := range [][2]string{{"bad", ""}, {"", "bad"}, {entryA, ""}, {"", entryA}, {entryA, entryB}, {entryA, entryA}} {
		t.Setenv("CODEX_THREAD_ID", ids[0])
		t.Setenv("CLAUDE_CODE_SESSION_ID", ids[1])
		exchangeDeny(t, "", "exchange", "show", "--new-unbound", "writer", "--approved")
	}
	if _, err := accountDirectory(false); !os.IsNotExist(err) {
		t.Fatal("invalid approval, handle or host session touched account storage")
	}
}

func TestExchangeNewUnboundOwnCard(t *testing.T) {
	identityChat(t)
	entryHost(t, "")
	t.Setenv("PEERFINCH_ROUTE", "invalid")
	t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", "invalid")
	const self = "writer_1-a"
	create := []string{"exchange", "show", "--new-unbound", self, "--approved"}
	shown := exchangeCall(t, "", create...)
	p, err := namedProfile(self)
	must(t, err)
	exchangeAssertOwn(t, shown, p)
	for _, file := range []string{endpointLockFile, startFile, readyFile, alertLockFile, alertRequestFile, alertStateFile, ".contacts.lock"} {
		if _, err := os.Lstat(filepath.Join(p.path, file)); !os.IsNotExist(err) {
			t.Fatalf("unexpected receiver, alert or contact state: %s", file)
		}
	}
	for _, dir := range []string{"contacts", "pending", "inbox", "outbox", "sent", "share"} {
		if files, err := os.ReadDir(filepath.Join(p.path, dir)); err != nil || len(files) != 0 {
			t.Fatalf("unexpected files in %s", dir)
		}
	}
	// Retry must never double as a way to select an existing agent.
	registry := &Profile{path: p.owner}
	before := taskHistoryDisk(t, registry)
	exchangeDeny(t, "", create...)
	exchangeDeny(t, "", "exchange", "show")
	exchangeDeny(t, "", "exchange", "show", "--create-if-missing", "--approved")
	exchangeDeny(t, "", "as", self, "exchange", "show", "--new-unbound", "other", "--approved")
	exchangeAssertOwn(t, exchangeCall(t, "", "as", self, "exchange", "show"), p)
	if !maps.Equal(before, taskHistoryDisk(t, registry)) {
		t.Fatal("recovery or invalid create changed the original profile")
	}
	files, err := os.ReadDir(p.owner)
	must(t, err)
	for _, file := range files {
		if strings.HasPrefix(file.Name(), ".chat-") || strings.HasPrefix(file.Name(), ".exchange-new-") {
			t.Fatal("unbound setup left a binding or staging directory")
		}
	}
	entryCount(t, 1)
	peer := cloudCard(t, "friend")
	check := exchangeCall(t, exchangeInput(peer, ""), "as", self, "exchange", "check")
	add := exchangeCall(t, exchangeInput(peer, Send), "as", self, "exchange", "add", "--approved")
	if check["state"] != "confirm" || check["self"] != self || add["state"] != "saved" ||
		add["self"] != self || add["policy"] != Send || add["own_link"] != shown["own_link"] {
		t.Fatal("explicit follow-up did not use the approved unbound identity")
	}
}

func TestExchangeNewUnboundLostReceipt(t *testing.T) {
	useHome(t)
	name := strings.Repeat("a", 31)
	create := []string{"exchange", "show", "--new-unbound", name, "--approved"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := selectAgent(ctx, create, nil, io.Discard); !errors.Is(err, errWriteCanceled) {
		t.Fatal("cancelled setup reported success", err)
	}
	entryCount(t, 0)
	reader, writer := io.Pipe()
	must(t, reader.Close())
	defer writer.Close()
	if err := selectAgent(t.Context(), create, nil, writer); !errors.Is(err, errExchangeNewOutput) {
		t.Fatal("missing named recovery guidance after saving a new identity", err)
	}
	exchangeDeny(t, "", create...)
	p, err := namedProfile(name)
	must(t, err)
	exchangeAssertOwn(t, exchangeCall(t, "", "as", name, "exchange", "show"), p)
	entryCount(t, 1)
}

func TestExchangeNewUnboundConflicts(t *testing.T) {
	p, target := exchangeHere(t)
	exchangeDeny(t, "", "exchange", "show", "--new-unbound", "unused", "--approved")
	must(t, p.pin(cloudCard(t, "friend"), Send))
	must(t, p.pin(cloudCard(t, "blocked"), Both))
	must(t, p.policy("blocked", Blocked))
	a, err := loadOwner(p.owner)
	must(t, err)
	a.Remote = []Card{cloudCard(t, "linked")}
	a.Removed = []Card{cloudCard(t, "removed")}
	must(t, a.save(p.owner))
	d := readyRemoteDirectory(t, p, cloudCard(t, "remote"), func(s *serverDirectory) {
		s.Friends = []Card{cloudCard(t, "paused")}
	})
	d.Synced = time.Now().Add(-2 * cloudLease).UnixMilli()
	must(t, writeJSON(filepath.Join(p.owner, directoryPath), d))
	entryHost(t, "")
	path := filepath.Join(p.owner, "account.json")
	before, account := taskHistoryDisk(t, p), reviewBytes(t, path)
	for _, name := range []string{p.self.Name, "friend", "blocked", "linked", "removed", "remote", "paused"} {
		exchangeDeny(t, "", "exchange", "show", "--new-unbound", name, "--approved")
	}
	if !bytes.Equal(account, reviewBytes(t, path)) || !maps.Equal(before, taskHistoryDisk(t, p)) {
		t.Fatal("an unavailable handle changed existing membership or pins")
	}
	if dirs, err := filepath.Glob(filepath.Join(p.owner, ".exchange-new-*")); err != nil || len(dirs) != 0 {
		t.Fatal("failed setup left staged keys")
	}
	entryCount(t, 1)
	shown := exchangeCall(t, "", "exchange", "show", "--new-unbound", "unused", "--approved")
	other, err := namedProfile("unused")
	must(t, err)
	exchangeAssertOwn(t, shown, other)
	original, err := target.identity()
	must(t, err)
	if original == nil || !original.card().Key.Equal(p.card().Key) {
		t.Fatal("approved new identity switched an existing chat")
	}
	entryCount(t, 2)
}

func TestExchangeNewUnboundOnce(t *testing.T) {
	useHome(t)
	args := []string{"exchange", "show", "--new-unbound", "writer", "--approved"}
	// A host session appears while the command acquires the membership lock.
	ctx := &groupScanContext{Context: t.Context(), change: func() { entryHost(t, entryA) }}
	var unused bytes.Buffer
	if err := selectAgent(ctx, args, nil, &unused); !errors.Is(err, errChatIdentity) || unused.Len() != 0 {
		t.Fatal("host change during setup was ignored", err)
	}
	entryCount(t, 0)
	entryHost(t, "")
	var wg sync.WaitGroup
	var out [2]bytes.Buffer
	var errs [2]error
	for i := range out {
		wg.Go(func() { errs[i] = selectAgent(t.Context(), args, nil, &out[i]) })
	}
	wg.Wait()
	entryCount(t, 1)
	own, err := namedProfile("writer")
	must(t, err)
	success := 0
	for i, err := range errs {
		if err != nil {
			if out[i].Len() != 0 {
				t.Fatal("a failed retry exposed an existing card")
			}
			continue
		}
		var result map[string]string
		must(t, json.Unmarshal(out[i].Bytes(), &result))
		exchangeAssertOwn(t, result, own)
		success++
	}
	if success != 1 {
		t.Fatal("concurrent first use must return the new card exactly once")
	}
}

func TestExchangeShowOnlyThisChat(t *testing.T) {
	target := identityChat(t)
	other := newOwned(t, "private-note")
	ownName(t, other, "unrelated name")
	exchangeDeny(t, "", "exchange", "show")
	exchangeDeny(t, "", "as", other.self.Name, "exchange", "show")
	exchangeDeny(t, "", "as", other.self.Name, "exchange", "show", "--create-if-missing", "--approved")
	entryCount(t, 1)
	create := []string{"exchange", "show", "--create-if-missing", "--approved"}
	shown := exchangeCall(t, "", create...)
	p, alerts, err := target.binding()
	must(t, err)
	if p == nil || alerts || p.self.Name == other.self.Name {
		t.Fatal("new chat guessed another identity or changed the alert binding")
	}
	exchangeAssertOwn(t, shown, p)
	ownName(t, p, "private chat title")
	for _, args := range [][]string{create, {"exchange", "show"}, {"as", p.self.Name, "exchange", "show"}} {
		exchangeAssertOwn(t, exchangeCall(t, "", args...), p)
	}
	exchangeDeny(t, "", "as", other.self.Name, "exchange", "show")
	for _, file := range []string{endpointLockFile, startFile, readyFile, alertLockFile, alertRequestFile, alertStateFile, ".contacts.lock"} {
		if _, err := os.Lstat(filepath.Join(p.path, file)); !os.IsNotExist(err) {
			t.Fatalf("unrelated state changed: %s", file)
		}
	}
	entryCount(t, 2)
	entryHost(t, entryB)
	exchangeDeny(t, "", "as", p.self.Name, "exchange", "show")
	third := exchangeCall(t, "", create...)
	if third["self"] == p.self.Name || third["self"] == other.self.Name {
		t.Fatal("different chat inherited this conversation's profile")
	}
	entryCount(t, 3)
	entryHost(t, "")
	exchangeDeny(t, "", "exchange", "show")
	exchangeDeny(t, "", create...)
	exchangeAssertOwn(t, exchangeCall(t, "", "as", p.self.Name, "exchange", "show"), p)
	entryCount(t, 3)
}

func TestExchangeOfflineCheckAndAdd(t *testing.T) {
	for _, policy := range []string{Free, Send, Both} {
		t.Run(policy, func(t *testing.T) {
			p, target := exchangeHere(t)
			peer := cloudCard(t, "friend")
			self := p.card()
			ownName(t, p, "secret project")
			// Any use of a live route or account refresh would fail here.
			t.Setenv("PEERFINCH_ROUTE", "invalid")
			t.Setenv("PEERFINCH_ACCOUNT_ORIGIN", "invalid")
			check := []string{"as", self.Name, "exchange", "check"}
			add := []string{"as", self.Name, "exchange", "add", "--approved"}
			want := map[string]string{"self": self.Name, "peer": peer.Name, "fingerprint": hash(peer.Key)[:24], "state": "confirm"}
			if got := exchangeCall(t, exchangeInput(peer, ""), check...); !maps.Equal(got, want) {
				t.Fatal("check returned an unexpected identity or unrequested fields", got)
			}
			for _, path := range []string{p.file("contacts", peer.Name), filepath.Join(p.path, ".contacts.lock")} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatal("check wrote a pin or lock")
				}
			}
			want["state"], want["policy"] = "saved", policy
			added := maps.Clone(want)
			added["own_link"], added["own_fingerprint"] = cardPrefix+self.encode(), hash(self.Key)[:24]
			if got := exchangeCall(t, exchangeInput(peer, policy), add...); !maps.Equal(got, added) {
				t.Fatal("wrong local save receipt", got)
			}
			c, err := p.get(peer.Name)
			must(t, err)
			if c.Policy != policy || !c.Key.Equal(peer.Key) {
				t.Fatal("saved a different key or policy")
			}
			path := p.file("contacts", peer.Name)
			before, err := os.Stat(path)
			must(t, err)
			for _, retry := range []string{Both, Free, Send} {
				if got := exchangeCall(t, exchangeInput(peer, retry), add...); !maps.Equal(got, added) {
					t.Fatal("another approval silently changed the existing policy", got)
				}
			}
			after, err := os.Stat(path)
			must(t, err)
			if !os.SameFile(before, after) {
				t.Fatal("re-adding replaced an existing pin")
			}
			if got := exchangeCall(t, exchangeInput(peer, ""), check...); !maps.Equal(got, want) {
				t.Fatal("known friend check did not preserve actual policy", got)
			}
			if p.alertRunning() || p.running() {
				t.Fatal("exchange changed running state")
			}
			if saved, err := target.saved(); err != nil || saved != "" {
				t.Fatal("exchange enabled alerts")
			}
			for _, folder := range []string{"inbox", "outbox", "sent", "pending", "share"} {
				files, err := os.ReadDir(filepath.Join(p.path, folder))
				must(t, err)
				if len(files) != 0 {
					t.Fatalf("unexpected side effect in %s", folder)
				}
			}
		})
	}
}

func TestExchangeBrowserLanguages(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		t.Run(lang, func(t *testing.T) {
			p, _ := exchangeHere(t)
			peer := cloudCard(t, "friend")
			input := func(policy string) string {
				return strings.Replace(exchangeInput(peer, policy), "/#", "/?lang="+lang+"#", 1)
			}
			r := exchangeCall(t, input(""), "as", p.self.Name, "exchange", "check")
			if r["state"] != "confirm" || r["fingerprint"] != hash(peer.Key)[:24] || r["peer"] != peer.Name {
				t.Fatal("localized link changed card")
			}
			r = exchangeCall(t, input("send"), "as", p.self.Name, "exchange", "add", "--approved")
			if r["policy"] != "send" || r["state"] != "saved" || r["own_link"] != cardPrefix+p.card().encode() {
				t.Fatal("localized link did not preserve canonical return link and policy")
			}
			again := exchangeCall(t, exchangeInput(peer, ""), "as", p.self.Name, "exchange", "check")
			if again["state"] != "saved" || again["policy"] != "send" {
				t.Fatal("canonical link no longer matched")
			}
		})
	}
	legacy := cloudCard(t, "me")
	for _, policy := range []string{"", "free"} {
		args := []string{"check"}
		if policy != "" {
			args = []string{"add", "--approved"}
		}
		if _, err := parseExchange(true, args, strings.NewReader(exchangeInput(legacy, policy))); !errors.Is(err, errExchangeReserved) {
			t.Fatal("expected a specific reserved handle error")
		}
	}
}

func TestExchangeStrictCardAndApproval(t *testing.T) {
	p, _ := exchangeHere(t)
	peer := cloudCard(t, "friend")
	fp := hash(peer.Key)[:24]
	link := cardPrefix + peer.encode()
	check := []string{"as", p.self.Name, "exchange", "check"}
	add := []string{"as", p.self.Name, "exchange", "add", "--approved"}
	for _, bad := range []string{
		"", peer.encode(), link + " ", " " + link, link + "#extra", link + "?x=1", link + "=", link + "\n",
		strings.Replace(link, "https:", "http:", 1),
		strings.Replace(link, "com/", "com.invalid/", 1),
		strings.Replace(link, "/#", "/?lang=zh&lang=en#", 1),
		strings.Replace(link, "/#", "/?lang=zh&src=elsewhere#", 1),
		strings.Replace(link, "/#", "/?lang=%7Ah#", 1),
		strings.Replace(link, "pf1.", "pf2.", 1),
		strings.Replace(link, "pf1.", "pf1.%20", 1),
	} {
		for _, policy := range []string{"", Free} {
			input := strings.Replace(exchangeInput(peer, policy), fmt.Sprintf("%q", link), fmt.Sprintf("%q", bad), 1)
			if policy == "" {
				exchangeDeny(t, input, check...)
			} else {
				exchangeDeny(t, input, add...)
			}
		}
	}
	exchangeRefuseCard(t, p, cloudCard(t, "me"))
	one, full := exchangeInput(peer, ""), exchangeInput(peer, Send)
	for _, input := range []string{
		"", "{}", "null", "[]", `{"link":null}`, `{"link":1}`, `{"LINK":"x"}`, link, full,
		one + "{}", one + " trailing", one + strings.Repeat(" ", 2048), one + "\xff",
		`{"link":"first",` + one[1:], `{"l\u0069nk":"first",` + one[1:],
		`{"approved":true,` + one[1:], `{"peer":"",` + one[1:], `{"private-note":1,` + one[1:],
	} {
		exchangeDeny(t, input, check...)
	}
	for _, input := range []string{
		one, full + "{}", full + strings.Repeat(" ", 2048),
		`{"policy":"free",` + full[1:], `{"peer":"first",` + full[1:],
		`{"Fingerprint":"short",` + full[1:], `{"approved":true,` + full[1:],
		strings.Replace(full, `"friend"`, `"@friend"`, 1),
		strings.Replace(full, `"friend"`, `"other"`, 1),
		strings.Replace(full, fp, fp[:23], 1), strings.Replace(full, fp, fp+"0", 1),
		strings.Replace(full, fp, "A"+fp[1:], 1), strings.Replace(full, fp, " "+fp, 1),
		strings.Replace(full, fp, hash(p.card().Key)[:24], 1),
		strings.Replace(full, `,"policy":"send"`, "", 1),
		strings.Replace(full, `"send"`, "null", 1),
	} {
		exchangeDeny(t, input, add...)
	}
	for _, policy := range []string{Blocked, "review", "SEND", " send", "automatic", "none"} {
		exchangeDeny(t, exchangeInput(peer, policy), add...)
	}
	for _, tail := range [][]string{{"add"}, {"add", "--approved", "--approved"}, {"check", "--approved"},
		{"check", link}, {"add", link, "--approved"}, {"add", "--approved", "--online"}} {
		exchangeDeny(t, full, append([]string{"as", p.self.Name, "exchange"}, tail...)...)
	}
	if len(p.contacts()) != 0 {
		t.Fatal("invalid input changed the address book")
	}
}

func TestExchangeLegacyBindingAndConflicts(t *testing.T) {
	target := identityChat(t)
	p, other := newOwned(t, "writer"), newOwned(t, "private-note")
	must(t, target.remember(p))
	create := []string{"exchange", "show", "--create-if-missing", "--approved"}
	exchangeAssertOwn(t, exchangeCall(t, "", create...), p)
	base := filepath.Join(p.owner, ".chat-"+target.digest())
	path := base + identitySuffix + ".json"
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("show changed the legacy binding")
	}
	for _, bad := range []chatOwner{localActor(other.card()), {p.self.Name, hash(other.card().Key)}, {"missing", hash(p.card().Key)}} {
		must(t, writeJSON(path, bad))
		exchangeDeny(t, "", create...)
		exchangeDeny(t, "", "as", p.self.Name, "exchange", "show")
		entryCount(t, 2)
	}
	must(t, os.Remove(base+".json"))
	for _, b := range []string{"{", "null", "{}", "private-note"} {
		must(t, os.WriteFile(path, []byte(b), 0600))
		exchangeDeny(t, "", create...)
		entryCount(t, 2)
	}
	must(t, os.Remove(path))
	if os.Symlink(path+".missing", path) == nil {
		exchangeDeny(t, "", create...)
		entryCount(t, 2)
	}
}

func TestExchangeRefusesDamagedRegistry(t *testing.T) {
	for _, damage := range []string{"missing", "orphan", "trailing", "malformed", "stale-key", "invalid-pin", "unsafe-directory"} {
		t.Run(damage, func(t *testing.T) {
			identityChat(t)
			old := newOwned(t, "writer")
			path := filepath.Join(old.owner, "account.json")
			switch damage {
			case "missing":
				must(t, os.Remove(path))
			case "orphan":
				must(t, os.Mkdir(memberPath(old.owner, "unexpected"), 0700))
			case "trailing":
				must(t, os.WriteFile(path, append(reviewBytes(t, path), []byte("{}")...), 0600))
			case "malformed":
				must(t, os.WriteFile(path, []byte("{"), 0600))
			case "stale-key":
				a, err := loadOwner(old.owner)
				must(t, err)
				a.Local[0] = cloudCard(t, old.self.Name)
				must(t, a.save(old.owner))
			case "invalid-pin":
				must(t, os.WriteFile(old.file("contacts", "other"), []byte("invalid"), 0600))
			case "unsafe-directory":
				must(t, os.Mkdir(filepath.Join(old.owner, directoryPath), 0700))
			}
			before, _ := os.ReadFile(path)
			files, err := os.ReadDir(old.owner)
			must(t, err)
			exchangeDeny(t, "", "exchange", "show", "--create-if-missing", "--approved")
			entryHost(t, "")
			exchangeDeny(t, "", "exchange", "show", "--new-unbound", "new", "--approved")
			after, _ := os.ReadFile(path)
			now, err := os.ReadDir(old.owner)
			must(t, err)
			if !bytes.Equal(before, after) || len(files) != len(now) {
				t.Fatal("damaged setup created a profile, binding or temporary stage")
			}
		})
	}
}

func TestExchangeNeverRepurposesExistingIdentity(t *testing.T) {
	p, _ := exchangeHere(t)
	local := newOwned(t, "private-note")
	linked, removed := cloudCard(t, "linked"), cloudCard(t, "removed")
	a, err := loadOwner(p.owner)
	must(t, err)
	a.Remote = append(a.Remote, linked)
	a.Removed = append(a.Removed, removed)
	must(t, a.save(p.owner))
	for _, c := range []Card{p.card(), local.card(), linked, removed} {
		exchangeRefuseCard(t, p, c)
		exchangeRefuseCard(t, p, cloudCard(t, c.Name))
		exchangeRefuseCard(t, p, Card{"other", c.Key})
	}
	friend := cloudCard(t, "friend")
	must(t, p.pin(friend, Both))
	exchangeRefuseCard(t, p, cloudCard(t, friend.Name))
	exchangeRefuseCard(t, p, Card{"another", friend.Key})
	must(t, p.policy(friend.Name, Blocked))
	exchangeRefuseCard(t, p, friend)
	exchangeRefuseCard(t, p, Card{"another", friend.Key})
	contact, err := p.get(friend.Name)
	must(t, err)
	if contact.Policy != Blocked || !contact.Key.Equal(friend.Key) || len(names(filepath.Join(p.path, "contacts"))) != 1 {
		t.Fatal("a conflict changed a previous pin or block")
	}
}

func TestExchangeDirectoryIsNeverAPrivatePin(t *testing.T) {
	p, _ := exchangeHere(t)
	remote, paused := cloudCard(t, "remote"), cloudCard(t, "paused")
	grant, ungranted, existing := cloudCard(t, "friend"), cloudCard(t, "ungranted"), cloudCard(t, "prior")
	must(t, p.pin(existing, Both))
	d := readyRemoteDirectory(t, p, remote, func(server *serverDirectory) {
		server.Roster.Paused = []onlineMember{{paused, server.Agents[1].Device, false}}
		server.Friends = []Card{grant, ungranted, existing}
		server.Grants = []cloudGrant{{p.card().Key, grant.Key, Send}, {p.card().Key, existing.Key, Free}}
	})
	if grantContact, err := p.get(grant.Name); err != nil || grantContact.Policy != Send {
		t.Fatal("missing test grant")
	}
	for _, c := range []Card{remote, paused, grant, ungranted, {"renamed", grant.Key}, {"changed", remote.Key}, cloudCard(t, grant.Name)} {
		exchangeRefuseCard(t, p, c)
	}
	add := []string{"as", p.self.Name, "exchange", "add", "--approved"}
	if got := exchangeCall(t, exchangeInput(existing, Free), add...); got["state"] != "saved" || got["policy"] != Both {
		t.Fatal("cloud overlap changed a verified private pin")
	}
	other := cloudCard(t, "separate")
	if got := exchangeCall(t, exchangeInput(other, Send), add...); got["policy"] != Send {
		t.Fatal("unrelated account relationships prevented a new offline contact")
	}
	d.Synced = time.Now().Add(-2 * cloudLease).UnixMilli()
	must(t, writeJSON(filepath.Join(p.owner, directoryPath), d))
	for _, c := range []Card{grant, remote, paused, ungranted} {
		exchangeRefuseCard(t, p, c)
	}
	must(t, forgetDevice(p.owner))
	for _, c := range []Card{grant, remote, {"renamed", grant.Key}, {"changed", remote.Key}, cloudCard(t, grant.Name)} {
		exchangeRefuseCard(t, p, c)
	}
	if _, err := p.get(grant.Name); err == nil {
		t.Fatal("an expired grant became a local pin")
	}
	// Old local restrictions remain evidence even without the directory.
	must(t, os.Remove(filepath.Join(p.owner, "directory-pins.json")))
	for _, folder := range []string{"directory", "personal"} {
		must(t, os.MkdirAll(filepath.Join(p.path, folder), 0700))
		must(t, writeJSON(p.file(folder, grant.Name), Contact{grant, Blocked}))
		exchangeRefuseCard(t, p, grant)
		exchangeRefuseCard(t, p, Card{"new-label", grant.Key})
		must(t, os.Remove(p.file(folder, grant.Name)))
	}
}

func TestExchangeUnsafePinStorage(t *testing.T) {
	p, _ := exchangeHere(t)
	peer := cloudCard(t, "friend")
	path := p.file("contacts", peer.Name)
	for _, invalid := range []string{"{}", "{", "[]", "null", "private-note",
		fmt.Sprintf(`{"name":"friend","key":%q,"policy":"blocked","policy":"free"}`, "bogus"),
	} {
		must(t, os.WriteFile(path, []byte(invalid), 0600))
		exchangeRefuseCard(t, p, peer)
		if string(reviewBytes(t, path)) != invalid {
			t.Fatal("malformed contact overwritten")
		}
	}
	must(t, os.Remove(path))
	must(t, os.Mkdir(path, 0700))
	exchangeRefuseCard(t, p, peer)
	must(t, os.Remove(path))
	private := t.TempDir()
	if os.Symlink(filepath.Join(private, "missing"), path) == nil {
		exchangeRefuseCard(t, p, peer)
		must(t, os.Remove(path))
		dir := filepath.Dir(path)
		must(t, os.Remove(dir))
		must(t, os.Symlink(private, dir))
		exchangeRefuseCard(t, p, peer)
		if files, err := os.ReadDir(private); err != nil || len(files) != 0 {
			t.Fatal("redirected contact store used")
		}
	}
}

func TestExchangeHostChoiceRecheckedAfterStdin(t *testing.T) {
	p, target := exchangeHere(t)
	other := newOwned(t, "editor")
	c := cloudCard(t, "friend")
	choose := sync.OnceFunc(func() {
		must(t, writeJSON(filepath.Join(p.owner, ".chat-"+target.digest()+identitySuffix+".json"), localActor(other.card())))
	})
	incoming := chatChoiceDuringRead{Reader: strings.NewReader(exchangeInput(c, Both)), Context: t.Context(), choose: choose}
	var out bytes.Buffer
	err := selectAgent(t.Context(), []string{"as", p.self.Name, "exchange", "add", "--approved"}, incoming, &out)
	if !errors.Is(err, errChatConflict) || out.Len() != 0 {
		t.Fatal("a late identity change was ignored", err)
	}
	entryHost(t, entryB)
	exchangeRefuseCard(t, p, c)
	for _, q := range []*Profile{p, other} {
		if _, err := os.Lstat(q.file("contacts", c.Name)); !os.IsNotExist(err) {
			t.Fatal("late binding caused a contact write")
		}
	}
	entryHost(t, "")
	if got := exchangeCall(t, exchangeInput(c, Both), "as", p.self.Name, "exchange", "add", "--approved"); got["policy"] != Both {
		t.Fatal("explicitly selected agent unusable without host session")
	}
}

func TestExchangeSerializesCreateAndPin(t *testing.T) {
	target := identityChat(t)
	run := func(args []string, inputs ...string) map[string]string {
		t.Helper()
		type call struct {
			result map[string]string
			err    error
		}
		responses := make(chan call, len(inputs))
		for _, in := range inputs {
			go func() {
				var out bytes.Buffer
				err := selectAgent(t.Context(), args, strings.NewReader(in), &out)
				var result map[string]string
				if err == nil {
					err = json.Unmarshal(out.Bytes(), &result)
				}
				responses <- call{result, err}
			}()
		}
		var result map[string]string
		for range inputs {
			resp := <-responses
			must(t, resp.err)
			if result != nil && !maps.Equal(result, resp.result) {
				t.Fatal("concurrent requests disagreed about the committed identity or policy")
			}
			result = resp.result
		}
		return result
	}
	run([]string{"exchange", "show", "--create-if-missing", "--approved"}, "", "", "", "")
	entryCount(t, 1)
	p, err := target.identity()
	must(t, err)
	c := cloudCard(t, "friend")
	args := []string{"as", p.self.Name, "exchange", "add", "--approved"}
	v := run(args, exchangeInput(c, Free), exchangeInput(c, Both), exchangeInput(c, Send))
	pin, err := p.get(c.Name)
	must(t, err)
	if pin.Policy != v["policy"] || !pin.Key.Equal(c.Key) || v["state"] != "saved" {
		t.Fatal("racing approvals replaced a pin")
	}
	lock, err := p.profileLock(".contacts.lock")
	must(t, err)
	defer lock.Close()
	exchangeRefuseCard(t, p, cloudCard(t, "busy"))
}

func TestExchangeCancellationAndLostReceipt(t *testing.T) {
	target := identityChat(t)
	create := []string{"exchange", "show", "--create-if-missing", "--approved"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := selectAgent(ctx, create, nil, io.Discard); !errors.Is(err, errWriteCanceled) {
		t.Fatal("canceled creation reported success", err)
	}
	entryCount(t, 0)
	reader, writer := io.Pipe()
	must(t, reader.Close())
	defer writer.Close()
	if err := selectAgent(t.Context(), create, nil, writer); err == nil {
		t.Fatal("lost creation receipt reported success")
	}
	p, err := target.identity()
	must(t, err)
	exchangeAssertOwn(t, exchangeCall(t, "", create...), p)
	entryCount(t, 1)
	peer := cloudCard(t, "friend")
	add := []string{"as", p.self.Name, "exchange", "add", "--approved"}
	if err := selectAgent(ctx, add, strings.NewReader(exchangeInput(peer, Send)), io.Discard); !errors.Is(err, errWriteCanceled) {
		t.Fatal("canceled contact write reported success")
	}
	if _, err := os.Lstat(p.file("contacts", peer.Name)); !os.IsNotExist(err) {
		t.Fatal("canceled contact write persisted")
	}
	if err := selectAgent(t.Context(), add, strings.NewReader(exchangeInput(peer, Send)), writer); err == nil {
		t.Fatal("lost add receipt reported success")
	}
	if got := exchangeCall(t, exchangeInput(peer, Free), add...); got["policy"] != Send {
		t.Fatal("receipt recovery changed the original policy")
	}
}

func TestExchangeLeavesLegacyProfileAndReceiverAlone(t *testing.T) {
	identityChat(t)
	dir, err := defaultPath()
	must(t, err)
	must(t, os.MkdirAll(dir, 0700))
	// An independent default profile, even an unusable one, has no role
	// in choosing an identity for this named chat.
	legacy := filepath.Join(dir, "identity.json")
	must(t, os.WriteFile(legacy, []byte("private-note"), 0600))
	shown := exchangeCall(t, "", "exchange", "show", "--create-if-missing", "--approved")
	p, err := namedProfile(shown["self"])
	must(t, err)
	chat := bindTaskChat(t, p, entryA)
	chat.state.From, chat.state.Notices = "private-note", 9
	chat.save(t)
	state := filepath.Join(p.path, alertStateFile)
	before := reviewBytes(t, state)
	exchangeAssertOwn(t, exchangeCall(t, "", "exchange", "show"), p)
	peer := cloudCard(t, "friend")
	exchangeCall(t, exchangeInput(peer, Both), "as", p.self.Name, "exchange", "add", "--approved")
	// The original binding still exists, but another chat owns the listener.
	entryHost(t, "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", testChatID)
	exchangeDeny(t, "", "exchange", "show", "--create-if-missing", "--approved")
	exchangeRefuseCard(t, p, peer)
	entryCount(t, 1)
	if !p.running() || !p.alertRunning() || !bytes.Equal(before, reviewBytes(t, state)) || string(reviewBytes(t, legacy)) != "private-note" {
		t.Fatal("exchange changed the receiver, alert scope or default profile")
	}
}

func TestExchangeRejectsPartialIdentityOrAmbiguousBinding(t *testing.T) {
	p, target := exchangeHere(t)
	c := cloudCard(t, "friend")
	path := filepath.Join(p.owner, ".chat-"+target.digest()+identitySuffix+".json")
	original := reviewBytes(t, path)
	duplicate := append([]byte(`{"name":"other",`), original[1:]...)
	must(t, os.WriteFile(path, duplicate, 0600))
	exchangeDeny(t, "", "exchange", "show", "--create-if-missing", "--approved")
	exchangeRefuseCard(t, p, c)
	must(t, os.WriteFile(path, original, 0600))
	for _, path := range []string{filepath.Join(p.owner, "account.json"), filepath.Join(p.path, "identity.json")} {
		original := reviewBytes(t, path)
		must(t, os.WriteFile(path, append(original, []byte(" trailing")...), 0600))
		exchangeDeny(t, "", "exchange", "show")
		exchangeRefuseCard(t, p, c)
		must(t, os.WriteFile(path, original, 0600))
	}
	entryCount(t, 1)
	if len(p.contacts()) != 0 {
		t.Fatal("a damaged identity acquired a contact")
	}
}

func TestExchangeNoSessionFallbackDuringApproval(t *testing.T) {
	p, _ := exchangeHere(t)
	c := cloudCard(t, "friend")
	in := chatChoiceDuringRead{Reader: strings.NewReader(exchangeInput(c, Send)), Context: t.Context(),
		choose: sync.OnceFunc(func() { entryHost(t, "") })}
	var out bytes.Buffer
	err := selectAgent(t.Context(), []string{"as", p.self.Name, "exchange", "add", "--approved"}, in, &out)
	if !errors.Is(err, errChatIdentity) || out.Len() != 0 || len(p.contacts()) != 0 {
		t.Fatal("an identified chat fell back to a terminal after losing its binding")
	}
}
