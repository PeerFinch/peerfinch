package main

import (
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"
)

// Some filesystems reuse an inode immediately after a directory is removed.
// Birth time, unlike ctime, stays stable as files change inside the project.
func handoffBirth(stat *syscall.Stat_t) string {
	var s unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, ".", 0, unix.STATX_BTIME|unix.STATX_INO, &s) == nil &&
		s.Mask&unix.STATX_BTIME != 0 && s.Ino == stat.Ino {
		return fmt.Sprintf("/%d.%09d", s.Btime.Sec, s.Btime.Nsec)
	}
	return ""
}
