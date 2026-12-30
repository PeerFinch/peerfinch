//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"os"

	"golang.org/x/sys/unix"
)

type replyTTY struct {
	fd    int
	saved unix.Termios
	quiet unix.Termios
}

func openReviewTerminal(in *os.File) (reviewTerminal, error) {
	if in == nil {
		return nil, errReviewTerminal
	}
	fd := int(in.Fd())
	prev, err := unix.IoctlGetTermios(fd, replyGetAttr)
	if err != nil {
		return nil, errReviewTerminal
	}
	t := &replyTTY{fd: fd, saved: *prev, quiet: *prev}
	// Do not rely on a line discipline's platform-specific truncation
	// length. Echo is off even for input sent before the question arrived.
	t.quiet.Lflag &^= unix.ICANON | unix.ECHO | unix.ECHONL | unix.IEXTEN
	t.quiet.Iflag &^= unix.IXON | unix.IXOFF | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.PARMRK
	t.quiet.Cc[unix.VMIN] = 0
	t.quiet.Cc[unix.VTIME] = 0
	if err := t.arm(); err != nil {
		_ = t.close()
		return nil, err
	}
	return t, nil
}

// Apply and flush input again immediately before announcing readiness.
// Failure (including a closed PTY) never authorizes a fallback send.
func (t *replyTTY) arm() error {
	if unix.IoctlSetTermios(t.fd, replyFlushAttr, &t.quiet) != nil {
		return errReviewTerminal
	}
	now, err := unix.IoctlGetTermios(t.fd, replyGetAttr)
	if err != nil || now.Lflag&(unix.ECHO|unix.ECHONL|unix.ICANON) != 0 ||
		now.Cc[unix.VMIN] != 0 || now.Cc[unix.VTIME] != 0 {
		return errReviewTerminal
	}
	return nil
}
func (t *replyTTY) close() error {
	return unix.IoctlSetTermios(t.fd, replyFlushAttr, &t.saved)
}

func (t *replyTTY) readLine(ctx context.Context) ([]byte, error) {
	// Poll in place. Neither cancellation nor a timeout can leave a reader
	// behind to consume the next command typed in this terminal.
	fds := []unix.PollFd{{Fd: int32(t.fd), Events: unix.POLLIN}}
	var data [maxReviewReplyLine + 1]byte
	end := 0
	for end < maxReviewReplyLine {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := unix.Poll(fds, 50)
		if err == unix.EINTR || n == 0 && err == nil {
			continue
		}
		if err != nil || fds[0].Revents != unix.POLLIN {
			return nil, errReviewReplyInput
		}
		n, err = unix.Read(t.fd, data[end:])
		if err == unix.EINTR {
			continue
		}
		if err != nil || n <= 0 {
			return nil, errReviewReplyInput
		}
		chunk := data[end : end+n]
		end += n
		for _, b := range chunk {
			if b < ' ' && b != '\n' || b == 0x7f {
				return nil, errReviewReplyInput
			}
		}
		if i := bytes.IndexByte(chunk, '\n'); i >= 0 {
			if i != len(chunk)-1 || end > maxReviewReplyLine {
				return nil, errReviewReplyInput
			}
			n, err = unix.Poll(fds, 0)
			if err != nil || n != 0 {
				return nil, errReviewReplyInput
			}
			return data[:end], ctx.Err()
		}
	}
	return nil, errReviewReplyInput
}
