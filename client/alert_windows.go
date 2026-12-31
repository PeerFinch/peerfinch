package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Both checkpoints have a serialized writer but concurrent readers. On
// Windows, even a read-only status probe may keep MoveFileEx from replacing
// a file. Losing the status write stops the listener. Losing the cursor
// write can announce an answer twice. Retry only the final rename of the
// already synced draft, never the alert, CLI output, or delivery itself.
func replaceAlertCheckpoint(from, to string) error {
	err := os.Rename(from, to)
	for _, delay := range [...]time.Duration{5, 10, 20, 40, 40, 40, 40} {
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) &&
			!errors.Is(err, windows.ERROR_ACCESS_DENIED) &&
			!errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return err
		}
		dst, e := os.Lstat(to)
		if e != nil || !dst.Mode().IsRegular() || dst.Mode().Perm()&0200 == 0 {
			return err
		}
		time.Sleep(delay * time.Millisecond)
		err = os.Rename(from, to)
	}
	return err
}

func hideAlertWindow(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, HideWindow: true}
}

func claudeAdapter(t chatTarget) (chatAdapter, error) {
	// Only the session's *local* pipe is eligible. Never use a UNC share.
	const prefix = `\\.\pipe\`
	pipe, ok := strings.CutPrefix(strings.ToLower(t.Socket), prefix)
	if !ok || pipe == "" || strings.ContainsAny(pipe, `\/:`) || t.Token == "" {
		return chatAdapter{}, errNoHost
	}
	name, err := windows.UTF16PtrFromString(t.Socket)
	if err != nil {
		return chatAdapter{}, errNoHost
	}
	// WaitNamedPipe is a read-only check. An idle session may be busy with
	// another writer. A missing pipe means the session has closed. Do not
	// retain a per-session credential for the lifetime of the receiver.
	wait := windows.NewLazySystemDLL("kernel32.dll").NewProc("WaitNamedPipeW")
	alive := func() bool {
		ok, _, err := wait.Call(uintptr(unsafe.Pointer(name)), 1)
		return ok != 0 || err == windows.ERROR_SEM_TIMEOUT || err == windows.ERROR_PIPE_BUSY
	}
	if !alive() {
		return chatAdapter{}, errNoHost
	}
	return chatAdapter{result: "posted", alive: alive, emit: func(ctx context.Context, s string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION|windows.FILE_FLAG_OVERLAPPED, 0)
		if err != nil {
			return err
		}
		c := os.NewFile(uintptr(h), "Claude Code session")
		defer c.Close()
		stop := context.AfterFunc(ctx, func() { _ = c.Close() })
		defer stop()
		return t.postClaude(c, s)
	}}, nil
}
