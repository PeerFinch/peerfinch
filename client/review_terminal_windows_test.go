package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func reviewWinKeys(s string) []reviewWinRecord {
	var out []reviewWinRecord
	for _, u := range utf16.Encode([]rune(s)) {
		k := reviewWinRecord{kind: windows.KEY_EVENT, down: 1, repeat: 1, char: u}
		out = append(out, k)
		k.down = 0
		out = append(out, k)
	}
	return out
}

func TestReviewWinLine(t *testing.T) {
	var r reviewWinRecord
	if unsafe.Sizeof(r) != 20 || unsafe.Offsetof(r.down) != 4 || unsafe.Offsetof(r.char) != 14 {
		t.Fatal("incorrect INPUT_RECORD layout")
	}
	for _, s := range []string{"中文 🎯\n", strings.Repeat("风", 341) + "\n", strings.Repeat("x", 1023) + "\n"} {
		keys := []reviewWinRecord{{kind: windows.FOCUS_EVENT}, {kind: windows.KEY_EVENT, down: 1, key: 0x10, repeat: 1}}
		got, err := reviewWinLine(append(keys, reviewWinKeys(s)...))
		if err != nil || string(got) != s {
			t.Fatal("valid keys changed")
		}
	}
	keys := reviewWinKeys("x\n")
	keys[0].repeat = 3
	if got, err := reviewWinLine(keys); err != nil || string(got) != "xxx\n" {
		t.Fatal("lost a repeated character")
	}
	for _, bad := range []string{"x\n\n", "x\ny", "x\r\n", "x\x00\n", "\x1b[A\n", "x\x7f\n",
		"x\x03\n", "x\b\n", "x\u0085\n", "x\u2028\n", "x\u2029\n", strings.Repeat("x", 1024) + "\n",
		strings.Repeat("风", 342) + "\n"} {
		if got, err := reviewWinLine(reviewWinKeys(bad)); got != nil || !errors.Is(err, errReviewReplyInput) {
			t.Fatal("accepted ambiguous line")
		}
	}
	emoji := reviewWinKeys("🎯")
	if got, err := reviewWinLine(emoji[:2]); err != nil || got != nil {
		t.Fatal("split surrogate must wait")
	}
	for _, bad := range [][]reviewWinRecord{
		append(emoji[:2:2], reviewWinKeys("\n")...),
		append(emoji[2:4:4], reviewWinKeys("\n")...),
		append(reviewWinKeys("x\n"), emoji[0]),
		{{kind: windows.KEY_EVENT, down: 1, char: 'x'}},
		{{kind: windows.KEY_EVENT, down: 1, char: '\n', repeat: 2}},
	} {
		if got, err := reviewWinLine(bad); got != nil || !errors.Is(err, errReviewReplyInput) {
			t.Fatal("accepted a broken event")
		}
	}
}

func TestReviewWinNoRedirect(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "redirected")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	for _, in := range []*os.File{nil, f, r} {
		if tty, err := openReviewTerminal(in); tty != nil || !errors.Is(err, errReviewTerminal) {
			t.Fatal("accepted non-console input")
		}
	}
}

// Opt-in native test. Only the detached child may allocate a new console.
// No keystrokes are sent to an inherited terminal.
func TestReviewWinPrivateConsole(t *testing.T) {
	switch os.Getenv("PEERFINCH_TEST_REVIEW_CONSOLE") {
	case "1":
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReviewWinPrivateConsole$")
		cmd.Env = append(os.Environ(), "PEERFINCH_TEST_REVIEW_CONSOLE=child")
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS, HideWindow: true}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("detached child: %v, %s", err, out)
		}
		return
	case "child":
	default:
		t.Skip("set PEERFINCH_TEST_REVIEW_CONSOLE=1 for the private console test")
	}
	if ok, _, err := reviewKernel.NewProc("AllocConsole").Call(); ok == 0 {
		t.Fatal(err)
	}
	defer reviewKernel.NewProc("FreeConsole").Call()
	name, err := windows.UTF16PtrFromString("CONIN$")
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	in := os.NewFile(uintptr(h), "private console")
	defer in.Close()
	if err = windows.SetStdHandle(windows.STD_INPUT_HANDLE, h); err != nil {
		t.Fatal(err)
	}
	os.Stdin = in
	mode := func() uint32 {
		var m uint32
		if err := windows.GetConsoleMode(h, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	put := func(s string) {
		keys := reviewWinKeys(s)
		var n uint32
		ok, _, err := reviewKernel.NewProc("WriteConsoleInputW").Call(uintptr(h),
			uintptr(unsafe.Pointer(&keys[0])), uintptr(len(keys)), uintptr(unsafe.Pointer(&n)))
		if ok == 0 || n != uint32(len(keys)) {
			t.Fatal("input setup", err)
		}
	}
	saved := mode()
	for _, s := range []string{"合成 🎯\n", "x\ny\n", "partial"} {
		tty, err := openReviewTerminal(in)
		if err != nil {
			t.Fatal(err)
		}
		if mode()&(windows.ENABLE_ECHO_INPUT|windows.ENABLE_LINE_INPUT) != 0 {
			t.Fatal("unsafe mode")
		}
		put("early\n")
		if err = tty.arm(); err != nil {
			t.Fatal(err)
		}
		put(s)
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		line, err := tty.readLine(ctx)
		cancel()
		switch s {
		case "partial":
			if !errors.Is(err, context.DeadlineExceeded) || line != nil {
				t.Fatal("partial input consumed")
			}
		case "x\ny\n":
			if !errors.Is(err, errReviewReplyInput) || line != nil {
				t.Fatal("accepted two lines")
			}
		default:
			if err != nil || string(line) != s {
				t.Fatal("changed reply", err)
			}
		}
		if tty.close() != nil || mode() != saved {
			t.Fatal("failed to restore console")
		}
	}
	put("later\n")
	time.Sleep(100 * time.Millisecond)
	var n uint32
	if windows.GetNumberOfConsoleInputEvents(h, &n) != nil || n < uint32(len(reviewWinKeys("later\n"))) {
		t.Fatal("input consumed after timeout")
	}
}
