//go:build !windows

package main

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// Go raises SIGPIPE on a broken stdout or stderr. Write through a private
// duplicate so we can handle EPIPE without changing process-wide signals.
func writeOnceReceipt(out io.Writer, data []byte) (int, error) {
	if out != os.Stdout {
		return out.Write(data)
	}
	fd, err := unix.FcntlInt(os.Stdout.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return 0, err
	}
	f := os.NewFile(uintptr(fd), "once receipt")
	defer f.Close()
	return f.Write(data)
}
