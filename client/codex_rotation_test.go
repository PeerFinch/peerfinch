package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// Each version records probes and queue calls beside its own executable.
// Accept only synthetic cues on the original thread, never real message data.
const rotationCLI = `package main

import ("fmt"; "os"; "path/filepath")

func main() {
	args := os.Args[1:]
	event := "!"
	if len(args) == 2 && args[0] == "queue" && args[1] == "--help" {
		event = "p"
		fmt.Println("--thread --message")
	}
	if len(args) == 5 && args[0] == "queue" && args[1] == "--thread" &&
		args[2] == "` + testChatID + `" && args[3] == "--message" {
		switch args[4] {
		case "📬 PeerFinch 收到新消息。` + previewCueZH + `":
			event = "m"
		case "📬 PeerFinch 收到新文件。` + previewCueZH + `":
			event = "f"
		}
	}
	exe, err := os.Executable()
	if err != nil { os.Exit(2) }
	log, err := os.OpenFile(filepath.Join(filepath.Dir(exe), "calls"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil { os.Exit(3) }
	if _, err = log.WriteString(event); err != nil { os.Exit(4) }
	if log.Close() != nil || event == "!" { os.Exit(5) }
}
`

func buildQueueFixture(t *testing.T, dir string) string {
	t.Helper()
	name := "codex"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	src := filepath.Join(dir, "fixture.go")
	must(t, os.WriteFile(src, []byte(rotationCLI), 0600))
	build := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", filepath.Join(dir, name), src)
	build.Dir = dir
	build.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off", "GOTOOLCHAIN=local", "GO111MODULE=off")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build mock Codex: %v\n%s", err, b)
	}
	return name
}

func TestCodexAlertPathRotation(t *testing.T) {
	root := t.TempDir()
	first, second := filepath.Join(root, "v1"), filepath.Join(root, "v2")
	for _, dir := range []string{first, second} {
		must(t, os.Mkdir(dir, 0700))
	}
	name := buildQueueFixture(t, first)
	bin, err := os.ReadFile(filepath.Join(first, name))
	must(t, err)
	must(t, os.WriteFile(filepath.Join(second, name), bin, 0700))

	useHome(t)
	t.Chdir(root)
	t.Setenv("PATH", first+string(os.PathListSeparator)+second)
	t.Setenv("CODEX_HOME", root)
	t.Setenv("CODEX_SQLITE_HOME", root)
	t.Setenv("CODEX_THREAD_ID", testChatID)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	checkPath := func(dir string) {
		t.Helper()
		path, err := codexBinary()
		must(t, err)
		if path != filepath.Join(dir, name) {
			t.Fatal("Codex resolution escaped the selected fixture")
		}
	}
	checkPath(first)
	sender, p := newOwned(t, "sender"), newOwned(t, "receiver")
	lock, err := p.endpointLock()
	must(t, err)
	defer lock.Close()
	opt, err := p.parseAlerts([]string{"on", "--lang", "zh", "--from", "sender", "--preview", "text"})
	must(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	target, err := detectChat("")
	must(t, err)
	adapter, err := target.adapter(ctx)
	must(t, err)
	run := randomID()
	must(t, writeJSON(filepath.Join(p.path, alertRequestFile), run))
	ready, done := make(chan struct{}), make(chan struct{})
	var stopped error
	go func() {
		defer close(done)
		stopped = p.observe(ctx, run, opt, target, adapter, func() { close(ready) })
	}()
	defer func() { cancel(); <-done }()
	select {
	case <-ready:
	case <-done:
		t.Fatalf("starting listener: %v", stopped)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	receive := func(dir string, n int, file bool) {
		t.Helper()
		id := storedAlert(t, p, sender, file)
		// Wait for the queue process to finish before moving the directory.
		// Limit concurrent opens of the state file during Windows renames.
		for {
			select {
			case <-done:
				t.Fatalf("listener exited on delivery %d: %v", n, stopped)
			case <-ctx.Done():
				t.Fatalf("waiting for delivery %d: %v", n, ctx.Err())
			case <-time.After(80 * time.Millisecond):
			}
			if st, err := os.Stat(filepath.Join(dir, "calls")); err != nil || st.Size() < 2 {
				continue
			}
			s, active := p.alertState()
			if active && s.Notices >= n {
				if s.Notices != n || s.Result != "queued" || s.ID != run || s.Session != target.digest() {
					t.Fatalf("unexpected listener state after delivery %d: %+v", n, s)
				}
				break
			}
		}
		var entry Entry
		must(t, readJSON(p.file("inbox", id), &entry))
		if entry.State != "received" || entry.Message.ID != id || entry.Message.Text == "" {
			t.Fatal("received message not preserved in inbox")
		}
		var out bytes.Buffer
		must(t, readChatAlerts(ctx, &out))
		var page previewPage
		must(t, json.Unmarshal(out.Bytes(), &page))
		var filenames []string
		if file {
			filenames = []string{"dangerous-name.exe"}
		}
		if len(page.Messages) != 1 || page.More || page.Overflow || page.Messages[0].From != "sender" ||
			page.Messages[0].Text != entry.Message.Text || !slices.Equal(page.Messages[0].Filenames, filenames) {
			t.Fatalf("lost or duplicated preview on delivery %d: %+v", n, page)
		}
	}
	receive(first, 1, false)
	retired := filepath.Join(root, "retired")
	must(t, os.Rename(first, retired))
	checkPath(second)
	receive(second, 2, true)
	must(t, p.stopAlerts(ctx))
	<-done
	must(t, stopped)
	for dir, want := range map[string]string{retired: "m", second: "f"} {
		b, err := os.ReadFile(filepath.Join(dir, "calls"))
		must(t, err)
		if !bytes.HasPrefix(b, []byte("p")) || strings.TrimLeft(string(b), "p") != want {
			t.Fatalf("%s expected probe then one %s cue, got %q", filepath.Base(dir), want, b)
		}
	}
}
