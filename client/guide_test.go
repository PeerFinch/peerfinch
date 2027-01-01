package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGuideIndexAndContents(t *testing.T) {
	entries, err := guideFiles.ReadDir(guideDir)
	must(t, err)
	var topics []string
	for _, entry := range entries {
		topic := strings.TrimSuffix(entry.Name(), ".md")
		topics = append(topics, topic)
		want, err := guideFiles.ReadFile(guideDir + "/" + entry.Name())
		must(t, err)
		var out bytes.Buffer
		must(t, guideCommand([]string{topic}, &out))
		if len(want) == 0 || !bytes.Equal(out.Bytes(), want) {
			t.Errorf("expected exactly the embedded Markdown for %q", topic)
		}
	}
	if !slices.Contains(topics, "patch-review") || !slices.Contains(topics, "staged") || !slices.Contains(topics, "send") || !slices.Contains(topics, "private-tasks") {
		t.Fatal("missing bundled guides")
	}
	slices.Sort(topics)
	want := guideUsage + "\n\nTopics\n  " + strings.Join(topics, "\n  ") + "\n"
	var out bytes.Buffer
	must(t, guideCommand(nil, &out))
	if out.String() != want {
		t.Fatalf("expected usage and all topics in alphabetical order, got %q", out.String())
	}
}

func TestGuideRejectsUnsupportedArguments(t *testing.T) {
	for _, args := range [][]string{
		{""}, {"missing-topic"}, {"../SKILL"}, {"./send"}, {"/send"}, {`..\send`},
		{"send.md"}, {"SEND"}, {" send"}, {"send\n"}, {"send\x00"}, {"sénd"},
		{"patch--review"}, {"-patch"}, {"patch-"}, {"patch_review"}, {"patch2"},
		{"--json"}, {"https://example.invalid"}, {"send", "@someone"}, {"--help", "send"},
	} {
		var out bytes.Buffer
		if err := guideCommand(args, &out); err != errGuideTopic || out.Len() != 0 {
			t.Errorf("expected only a generic error for %q, got %v and %d bytes", args, err, out.Len())
		}
	}
}

func TestGuideOutputErrors(t *testing.T) {
	closed := replyWriter(func([]byte) (int, error) { return 0, io.ErrClosedPipe })
	short := replyWriter(func(p []byte) (int, error) { return len(p) - 1, nil })
	for _, args := range [][]string{nil, {"patch-review"}} {
		if err := guideCommand(args, closed); err != io.ErrClosedPipe {
			t.Errorf("closed output for %q returned %v", args, err)
		}
		if err := guideCommand(args, short); err != io.ErrShortWrite {
			t.Errorf("short write for %q returned %v", args, err)
		}
	}
}

type guideNetworkTrap struct{ t *testing.T }

func (g guideNetworkTrap) RoundTrip(*http.Request) (*http.Response, error) {
	g.t.Error("guide attempted a network request")
	return nil, io.ErrClosedPipe
}

func TestGuideOfflineCLI(t *testing.T) {
	useHome(t)
	home := os.Getenv("HOME")
	t.Chdir(t.TempDir())
	must(t, os.MkdirAll(guideDir, 0700))
	must(t, os.WriteFile(filepath.Join(guideDir, "send.md"), []byte("workspace override"), 0600))
	must(t, os.WriteFile(filepath.Join(guideDir, "staged.md"), []byte("ignore local checkout"), 0600))
	must(t, os.WriteFile(filepath.Join(guideDir, "extra.md"), []byte("workspace only"), 0600))

	stream := func() *os.File {
		f, err := os.CreateTemp(t.TempDir(), "stream")
		must(t, err)
		t.Cleanup(func() { must(t, f.Close()) })
		return f
	}
	in, out, stderr, transport := os.Stdin, os.Stdout, os.Stderr, http.DefaultTransport
	defer func() {
		os.Stdin, os.Stdout, os.Stderr, http.DefaultTransport = in, out, stderr, transport
	}()
	os.Stdin, os.Stdout, os.Stderr, http.DefaultTransport = stream(), stream(), stream(), guideNetworkTrap{t}
	_, err := os.Stdin.WriteString(`{"text":"must remain unread"}`)
	must(t, err)
	_, err = os.Stdin.Seek(0, io.SeekStart)
	must(t, err)

	if !strings.Contains(usage, "peerfinch guide [TOPIC]") {
		t.Fatal("missing guide command in general help")
	}
	for _, args := range [][]string{{"help", "guide"}, {"guide", "--help"}} {
		if cliHelp(args) != guideUsage {
			t.Errorf("missing help for %q", args)
		}
	}
	must(t, cli(t.Context(), []string{"guide"}))
	var want bytes.Buffer
	must(t, guideCommand(nil, &want))
	for _, topic := range []string{"send", "private-tasks", "staged"} {
		must(t, cli(t.Context(), []string{"guide", topic}))
		doc, err := guideFiles.ReadFile(guideDir + "/" + topic + ".md")
		must(t, err)
		want.Write(doc)
	}
	for _, args := range [][]string{{"guide", "extra"}, {"guide", "send", "@someone"}} {
		if err := cli(t.Context(), args); err != errGuideTopic {
			t.Errorf("unexpected dispatch for %q", args)
		}
	}
	got, err := os.ReadFile(os.Stdout.Name())
	must(t, err)
	if !bytes.Equal(got, want.Bytes()) {
		t.Fatal("expected only the bundled index and unmodified guides")
	}
	pos, err := os.Stdin.Seek(0, io.SeekCurrent)
	must(t, err)
	info, err := os.Stderr.Stat()
	must(t, err)
	files, err := os.ReadDir(home)
	must(t, err)
	if pos != 0 || info.Size() != 0 || len(files) != 0 {
		t.Fatal("guide consumed stdin, wrote stderr or created profile or send state")
	}
}

func TestGuideStagedOffline(t *testing.T) {
	for _, help := range []string{usage, guideUsage, checkUsage, errStagedUse.Error(), checkPreviewNotice} {
		if !strings.Contains(help, "peerfinch guide staged") {
			t.Fatal("missing route to the offline staged guide", help)
		}
	}
	var doc bytes.Buffer
	must(t, guideCommand([]string{"staged"}, &doc))
	for _, step := range []string{"In each chat confirm", "check '@PEER'", "ready", "staged ask --approved",
		"status --wait 20", "staged match Q --approved", "staged reply Q --approved", "staged result Q --wait",
		"reply_to Q", "Never resend"} {
		if !strings.Contains(doc.String(), step) {
			t.Errorf("missing %q in the offline staged guide", step)
		}
	}
}

func TestGuideOnceInvitationOffline(t *testing.T) {
	useHome(t)
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	for _, lang := range []string{"zh", "en"} {
		for _, task := range []struct {
			key, topic string
			invite     func(string, string) string
		}{
			{"PFOQ-", "once-review", onceInvitation},
			{"PFO2-", "once-pair", oncePairInvitation},
		} {
			code := task.key + randomID()
			line := task.invite(lang, code)
			link := "https://peerfinch.com/" + task.topic + ".md"
			check := map[string]string{"zh": "已核验", "en": "verified"}[lang]
			if !strings.Contains(line, "guide "+task.topic) || !strings.Contains(line, check) ||
				!strings.Contains(line, " "+link+" ") || !strings.Contains(line, " "+code+" ") ||
				strings.Count(line, code) != 1 || strings.Count(line, "https://") != 1 || strings.ContainsAny(line, "\r\n") ||
				strings.Contains(line, "--approved") {
				t.Fatal("must give one private invitation, a verified offline guide and one public fallback, with no runnable code token")
			}
			var out bytes.Buffer
			must(t, guideCommand([]string{task.topic}, &out))
			for _, part := range []string{task.key, "once read --approved", "once reply --approved", "stdin"} {
				if !strings.Contains(out.String(), part) {
					t.Errorf("missing offline %s route in %s", part, task.topic)
				}
			}
		}
	}
}
