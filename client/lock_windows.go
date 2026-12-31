package main

import (
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"syscall"
)

func lockEndpoint(f *os.File) error {
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if err == windows.ERROR_LOCK_VIOLATION {
		return errBusy
	}
	return err
}

func privateAccountDir(s os.FileInfo) bool {
	stat, ok := s.Sys().(*syscall.Win32FileAttributeData)
	return ok && stat.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}
func detach(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW, HideWindow: true}
}

// Omit LOCKFILE_EXCLUSIVE_LOCK so simultaneous readers can probe together.
func probeHolder(f *os.File) (bool, error) {
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if err == windows.ERROR_LOCK_VIOLATION {
		return true, nil
	}
	return false, err
}
