package main

import (
	"bytes"
	"context"
	"os"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Use the existing, dedicated console only. Never attach to a console, open
// CONIN$, or fall back to a redirected stream in the review command.
var (
	reviewKernel      = windows.NewLazySystemDLL("kernel32.dll")
	reviewConsolePIDs = reviewKernel.NewProc("GetConsoleProcessList")
	reviewPeekInput   = reviewKernel.NewProc("PeekConsoleInputW")
)

type reviewWinTerminal struct {
	h                   windows.Handle
	saved, mode         uint32
	armed, used, closed bool
	closeErr            error
}

// INPUT_RECORD, with the union interpreted as KEY_EVENT_RECORD only for keys.
type reviewWinRecord struct {
	kind, _                 uint16
	down                    int32
	repeat, key, scan, char uint16
	flags                   uint32
}

func (c *reviewWinTerminal) dedicated() bool {
	h, err := windows.GetStdHandle(windows.STD_INPUT_HANDLE)
	if c.closed || err != nil || c.h != h {
		return false
	}
	var pid uint32
	n, _, _ := reviewConsolePIDs.Call(uintptr(unsafe.Pointer(&pid)), 1)
	return n == 1 && pid == windows.GetCurrentProcessId()
}

func (c *reviewWinTerminal) ready() bool {
	var mode uint32
	return c.dedicated() && windows.GetConsoleMode(c.h, &mode) == nil && mode == c.mode
}

func (c *reviewWinTerminal) peek(records []reviewWinRecord) (uint32, error) {
	var got uint32
	ok, _, _ := reviewPeekInput.Call(uintptr(c.h), uintptr(unsafe.Pointer(&records[0])), uintptr(len(records)), uintptr(unsafe.Pointer(&got)))
	if ok == 0 || got > uint32(len(records)) {
		return 0, errReviewTerminal
	}
	return got, nil
}

func openReviewTerminal(in *os.File) (reviewTerminal, error) {
	if in == nil || in != os.Stdin || reviewConsolePIDs.Find() != nil || reviewPeekInput.Find() != nil {
		return nil, errReviewTerminal
	}
	c := &reviewWinTerminal{h: windows.Handle(in.Fd())}
	var count uint32
	if !c.dedicated() || windows.GetConsoleMode(c.h, &c.saved) != nil ||
		windows.GetNumberOfConsoleInputEvents(c.h, &count) != nil {
		return nil, errReviewTerminal
	}
	if _, err := c.peek(make([]reviewWinRecord, 1)); err != nil {
		return nil, err
	}
	c.mode = c.saved &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_VIRTUAL_TERMINAL_INPUT)
	if windows.SetConsoleMode(c.h, c.mode) != nil {
		return nil, errReviewTerminal
	}
	// Flushing needs write access. Verify that before accepting an invitation.
	if !c.ready() || windows.FlushConsoleInputBuffer(c.h) != nil {
		_ = c.close()
		return nil, errReviewTerminal
	}
	return c, nil
}

func (c *reviewWinTerminal) arm() error {
	if c.armed || !c.ready() || windows.FlushConsoleInputBuffer(c.h) != nil {
		return errReviewTerminal
	}
	c.armed = true
	return nil
}

func (c *reviewWinTerminal) close() error {
	if c.closed {
		return c.closeErr
	}
	// Don't discard a different process's input if the console was shared.
	clean := c.dedicated() && windows.FlushConsoleInputBuffer(c.h) == nil
	c.closed = true
	var mode uint32
	if windows.SetConsoleMode(c.h, c.saved) != nil || windows.GetConsoleMode(c.h, &mode) != nil || mode != c.saved || !clean {
		c.closeErr = errReviewTerminal
	}
	return c.closeErr
}

// Inspect the complete queue without a potentially blocking ReadConsoleInputW.
// A second snapshot catches a split batch. Nothing reads keys after return.
func (c *reviewWinTerminal) readLine(ctx context.Context) ([]byte, error) {
	if !c.armed || c.used {
		return nil, errReviewTerminal
	}
	c.used = true
	records := make([]reviewWinRecord, 4*maxReviewReplyLine)
	var previous []byte
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var count uint32
		if !c.ready() || windows.GetNumberOfConsoleInputEvents(c.h, &count) != nil {
			return nil, errReviewTerminal
		}
		if count > uint32(len(records)) {
			return nil, errReviewReplyInput
		}
		if count != 0 {
			got, err := c.peek(records[:count])
			if err != nil || got != count {
				return nil, errReviewTerminal
			}
		}
		line, err := reviewWinLine(records[:count])
		if err != nil || previous != nil && !bytes.Equal(line, previous) {
			return nil, errReviewReplyInput
		}
		if previous != nil {
			var pending uint32
			if !c.ready() || windows.GetNumberOfConsoleInputEvents(c.h, &pending) != nil || pending != count ||
				windows.FlushConsoleInputBuffer(c.h) != nil {
				return nil, errReviewTerminal
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
				return nil, context.DeadlineExceeded
			}
			return line, nil
		}
		previous = line
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

// A partial UTF-16 pair can span snapshots. Require a literal final LF; do
// not translate Enter, remove control characters, or replace invalid input.
func reviewWinLine(records []reviewWinRecord) ([]byte, error) {
	var line []byte
	var high rune
	done := false
	for _, e := range records {
		if e.kind != windows.KEY_EVENT || e.down == 0 {
			continue
		}
		// A generated Shift or Ctrl transition has no text of its own.
		if e.char == 0 && (e.key == 0x10 || e.key == 0x11 || e.key >= 0xa0 && e.key <= 0xa3) {
			continue
		}
		if done || e.repeat == 0 {
			return nil, errReviewReplyInput
		}
		for i := uint16(0); i < e.repeat; i++ {
			r := rune(e.char)
			if high != 0 {
				r = utf16.DecodeRune(high, r)
				high = 0
			} else if r >= 0xd800 && r <= 0xdbff {
				high = r
				continue
			}
			if done || r == utf8.RuneError || utf16.IsSurrogate(r) || r == '\u2028' || r == '\u2029' ||
				r != '\n' && unicode.IsControl(r) {
				return nil, errReviewReplyInput
			}
			done = r == '\n'
			line = utf8.AppendRune(line, r)
			if len(line) > maxReviewReplyLine || len(line) == maxReviewReplyLine && !done {
				return nil, errReviewReplyInput
			}
		}
	}
	if !done {
		return nil, nil
	}
	return line, nil
}
