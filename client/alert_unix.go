//go:build !windows

package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func replaceAlertCheckpoint(from, to string) error { return os.Rename(from, to) }

func hideAlertWindow(_ *exec.Cmd) {}

func claudeAdapter(t chatTarget) (chatAdapter, error) {
	info, err := os.Lstat(t.Socket)
	if err != nil || !filepath.IsAbs(t.Socket) || info.Mode()&os.ModeSocket == 0 {
		return chatAdapter{}, errNoHost
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return chatAdapter{}, errNoHost
	}
	// A new session reusing this path must never receive the old session's token.
	alive := func() bool {
		now, e := os.Lstat(t.Socket)
		return e == nil && os.SameFile(info, now)
	}
	return chatAdapter{result: "posted", alive: alive, emit: func(ctx context.Context, s string) error {
		if !alive() {
			return errNoHost
		}
		c, err := (&net.Dialer{}).DialContext(ctx, "unix", t.Socket)
		if err != nil {
			return err
		}
		defer c.Close()
		if !alive() {
			return errNoHost
		}
		if deadline, ok := ctx.Deadline(); ok {
			_ = c.SetWriteDeadline(deadline)
		}
		return t.postClaude(c, s)
	}}, nil
}
