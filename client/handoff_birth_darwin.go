package main

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func handoffBirth(stat *syscall.Stat_t) string {
	return fmt.Sprintf("/%d.%09d", stat.Birthtimespec.Sec, stat.Birthtimespec.Nsec)
}

func handoffVisible(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Flags&unix.UF_HIDDEN == 0
}
