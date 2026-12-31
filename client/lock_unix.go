//go:build !windows

package main

import (
	"golang.org/x/sys/unix"
	"os"
	"os/exec"
	"syscall"
)

func lockEndpoint(f *os.File) error {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if err == unix.EWOULDBLOCK {
		return errBusy
	}
	return err
}

func privateAccountDir(s os.FileInfo) bool {
	stat, ok := s.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && s.Mode().Perm()&0077 == 0
}
func detach(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// Shared probes must not mistake each other for the exclusive receiver.
func probeHolder(f *os.File) (bool, error) {
	err := unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB)
	if err == unix.EWOULDBLOCK {
		return true, nil
	}
	return false, err
}
