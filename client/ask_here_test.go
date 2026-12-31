package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func noQuestionQueued(t *testing.T, p *Profile) {
	t.Helper()
	for _, folder := range []string{"sent", "outbox", "pending"} {
		rows, err := os.ReadDir(filepath.Join(p.path, folder))
		must(t, err)
		if len(rows) != 0 {
			t.Fatalf("unexpected %s after a refused question", folder)
		}
	}
}

func TestAskHereStrict(t *testing.T) {
	a, _ := readyQuestionChats(t)
	pair := readyQuestionCLI(t, "ready").Pair
	base := `"pair":"` + pair + `","text":"PRIVATE_TEST","wait_for_reply":10`
	for _, raw := range []string{
		base + `,"peer":"@editor"`, base + `,"to":"@editor"`, base + `,"files":[]`, base + `,"text":"again"`, base + `,"TExt":"again"`,
		base + `,"reply_once":true`, base + `,"reply_to":"` + randomID() + `"`, base + `,"follow_up_to":""`, base + `,"follow_up_to":null`,
		base + `,"follow_up_to":"ref:` + randomID() + `"`, base + `,"pair":"` + pair + `"`, base + `,"wait_for_reply":1`, base + `}{}`,
		strings.Replace(base, pair, "", 1), strings.Replace(base, "PRIVATE_TEST", " ", 1),
		strings.Replace(base, "PRIVATE_TEST", groupPrefix, 1), strings.Replace(base, "PRIVATE_TEST", strings.Repeat("t", MaxText+1), 1),
	} {
		var out bytes.Buffer
		e := a.askHere(t.Context(), []string{"@editor", "--approved"}, strings.NewReader("{"+raw+"}"), &out)
		if !errors.Is(e, errAskHereUsage) || out.Len() != 0 {
			t.Fatalf("expected a private rejection, got %v", e)
		}
	}
	for _, args := range [][]string{{}, {"@editor"}, {"editor", "--approved"}, {"@editor", "--approved", "--approved"}} {
		e := a.askHere(t.Context(), args, strings.NewReader("{"+base+"}"), io.Discard)
		if !errors.Is(e, errAskHereUsage) {
			t.Fatalf("unexpected args result: %v", e)
		}
	}
	noQuestionQueued(t, a)
}

func TestAskHereSameAgentsDifferentChat(t *testing.T) {
	for _, side := range []string{"asking", "reviewing"} {
		t.Run(side, func(t *testing.T) {
			a, b := readyQuestionChats(t)
			first := readyQuestionCLI(t, "ready")
			const third = "33333333-0000-4000-a000-000000000003"
			entryHost(t, third)
			if side == "asking" {
				must(t, a.rememberHere(t.Context(), io.Discard))
			} else {
				target, err := localChat(true)
				must(t, err)
				must(t, target.remember(b.Profile))
				b.state.Session = target.digest()
				b.save(t)
				entryHost(t, entryA)
			}
			now := readyQuestionCLI(t, "ready")
			if first.Pair == now.Pair || first.PeerPin != now.PeerPin || first.SelfPin != now.SelfPin {
				t.Fatal("the same identities must not mask a different conversation")
			}
			_, err := a.queueHere(t.Context(), "editor", hereQuestion{Pair: first.Pair, Text: "approved in other chat", Wait: 1})
			if !errors.Is(err, errAskHereUnavailable) {
				t.Fatal(err)
			}
			noQuestionQueued(t, a)
			q, err := a.queueHere(t.Context(), "editor", hereQuestion{Pair: now.Pair, Text: "new approval", Wait: 1})
			must(t, err)
			if q.State != "queued" || q.Message.Text != "new approval" || q.PeerFingerprint != first.PeerPin || q.Message.To != "editor" || len(q.Message.Files) > 0 {
				t.Fatal("unexpected new question")
			}
		})
	}
}

type askHereRead struct {
	io.Reader
	after func()
}

func (r askHereRead) Read(buf []byte) (int, error) {
	n, err := r.Reader.Read(buf)
	if err == io.EOF {
		r.after()
	}
	return n, err
}

func TestAskHereListenerStoppedDuringConsent(t *testing.T) {
	a, b := readyQuestionChats(t)
	q := readyQuestionCLI(t, "ready")
	body := `{"pair":"` + q.Pair + `","text":"one private line","wait_for_reply":1}`
	r := askHereRead{strings.NewReader(body), func() { must(t, os.Remove(filepath.Join(b.path, alertRequestFile))) }}
	var out bytes.Buffer
	e := a.askHere(t.Context(), []string{q.To, "--approved"}, r, &out)
	if !errors.Is(e, errAskHereUnavailable) || out.Len() != 0 {
		t.Fatalf("disabled reader: %v", e)
	}
	noQuestionQueued(t, a)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.queueHere(ctx, "editor", hereQuestion{Pair: q.Pair, Text: "stopped", Wait: 1}); err == nil {
		t.Fatal("cancelled question accepted")
	}
	noQuestionQueued(t, a)
}
