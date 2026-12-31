//go:build !devicecheck

package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

func sendDialogFixture() sendDialog {
	return sendDialog{
		Lang: "en", Self: "alice", Peer: "mei", Fingerprint: strings.Repeat("ab", 12),
		ID: strings.Repeat("1a", 16), ReplyTo: strings.Repeat("2b", 16),
		Expires: time.Date(2031, 2, 3, 4, 5, 6, 789000000, time.UTC).UnixMilli(),
		Text:    "Which check?\n请再核对一下。", Filename: "改动.txt", Size: 9123456789, SHA256: strings.Repeat("cd", 32),
	}
}

func TestSendDialogVisibleReview(t *testing.T) {
	for _, lang := range []string{"en", "zh"} {
		s := sendDialogFixture()
		s.Lang = lang
		w, err := makeSendWindow(s)
		if err != nil {
			t.Fatal(err)
		}
		chrome := w.Title + w.Check + w.Leave + w.Approve
		for _, token := range []string{"@alice", "@mei", s.Fingerprint, s.ID, s.ReplyTo, "2031-02-03 04:05:06.789 UTC",
			"9123456789", s.SHA256, "改动.txt", "Which check?\\n请再核对一下。"} {
			if !strings.Contains(w.Body, token) || strings.Contains(chrome, token) {
				t.Fatal("missing detail or user data outside the review")
			}
		}
		if lang == "en" && (w.Approve != "Approve once" || w.Leave != "Leave pending") ||
			lang == "zh" && (w.Approve != "仅批准本次" || w.Leave != "暂不处理") {
			t.Fatal("wrong owner action labels")
		}
		s.Text = ""
		w, err = makeSendWindow(s)
		if err != nil || !strings.Contains(w.Body, map[string]string{"en": "Message    none", "zh": "正文    无"}[lang]) {
			t.Fatal("file-only send did not explain missing text")
		}
		s.Text, s.ReplyTo, s.Filename, s.Size, s.SHA256 = "test", "", "", 0, ""
		w, err = makeSendWindow(s)
		if err != nil || strings.Contains(w.Body, "SHA-256") ||
			strings.Count(w.Body, map[string]string{"en": "    none", "zh": "    无"}[lang]) != 2 {
			t.Fatal("missing explicit absence of reply and attachment")
		}
	}
}

func TestSendDialogQuotedDataRoundTrips(t *testing.T) {
	var controls strings.Builder
	for r := rune(0); r <= 255; r++ {
		controls.WriteRune(r)
	}
	for _, text := range []string{
		controls.String(),
		"\"\\\nTo   @other\n\tApprove once\r\n\u202e\u2066\u2028\u2029\u200b\u00ad\u0300\ufeff",
		"<a href='file:///message'>demo</a> && $HOME\n👩‍💻\u202c⌘ \"\\n\" and 中文，测试！",
		strings.Repeat("\x00", MaxText),
		strings.Repeat("测", MaxText/3) + "!",
		strings.Repeat("W", MaxText-1) + "\n",
	} {
		var rows, decoded strings.Builder
		writeSendQuoted(&rows, text)
		for _, row := range strings.Split(strings.TrimSuffix(rows.String(), "\n"), "\n") {
			if !strings.HasPrefix(row, "  \"") || !strings.HasSuffix(row, "\"") || utf8.RuneCountInString(row) > 56 {
				t.Fatal("data outside quoted rows or excessively wide row")
			}
			for _, r := range row {
				if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.M, unicode.Zl, unicode.Zp) {
					t.Fatal("unescaped control or formatting character")
				}
			}
			line, err := strconv.Unquote(row[2:])
			if err != nil {
				t.Fatal("broken escape at a line break")
			}
			decoded.WriteString(line)
		}
		if decoded.String() != text {
			t.Fatal("review dropped or changed a byte")
		}
	}
}

func TestSendDialogRejectsUnsafeSnapshot(t *testing.T) {
	for i, alter := range []func(*sendDialog){
		func(s *sendDialog) { s.Self = "me\nTo    @other" },
		func(s *sendDialog) { s.Peer = "@mei" },
		func(s *sendDialog) { s.Peer = s.Self },
		func(s *sendDialog) { s.Fingerprint = strings.Repeat("a", 23) + " " },
		func(s *sendDialog) { s.ID = "bad" },
		func(s *sendDialog) { s.ReplyTo = s.ID },
		func(s *sendDialog) { s.ReplyTo = "bad" },
		func(s *sendDialog) { s.Lang = "fr" },
		func(s *sendDialog) { s.Expires = 0 },
		func(s *sendDialog) { s.Filename = "../secret" },
		func(s *sendDialog) { s.Filename = "x\u202egnp" },
		func(s *sendDialog) { s.Filename = "" },
		func(s *sendDialog) { s.SHA256 = "" },
		func(s *sendDialog) { s.Size = -1 },
		func(s *sendDialog) { s.Text = "\xff" },
		func(s *sendDialog) { s.Text = strings.Repeat("a", MaxText+1) },
		func(s *sendDialog) { s.Filename, s.SHA256, s.Size, s.Text = "", "", 0, " " },
	} {
		s := sendDialogFixture()
		alter(&s)
		if w, err := makeSendWindow(s); !errors.Is(err, errSendDialog) || w != (sendWindow{}) {
			t.Fatalf("unsafe snapshot %d reached the window", i)
		}
	}
}

func TestSendDialogRejectsRemoteAndExpired(t *testing.T) {
	keys := []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY", "WSL_INTEROP", "WSL_DISTRO_NAME"}
	for _, k := range keys {
		t.Setenv(k, "")
	}
	// Keep a second stop in place so even a session guard regression cannot
	// open a real window on a developer's desktop.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := sendDialogFixture()
	for _, k := range keys {
		t.Setenv(k, "present")
		if yes, err := showSendDialog(ctx, s); yes || !errors.Is(err, errSendDialog) {
			t.Fatalf("remote guard failed for %s", k)
		}
		t.Setenv(k, "")
	}
	if yes, err := showSendDialog(ctx, s); yes || !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled request reached desktop")
	}
	s.Expires = time.Now().Add(-time.Second).UnixMilli()
	if yes, err := showSendDialog(t.Context(), s); yes || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("expired request reached desktop")
	}
}
