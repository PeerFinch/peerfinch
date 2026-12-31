//go:build !windows

package main

import (
	"fmt"
	"os"
	"syscall"
)

// Match the directory itself as well as its resolved path. A fresh checkout
// at yesterday's path should not silently inherit its task list.
func handoffFolderID() (string, error) {
	info, err := os.Stat(".")
	if err != nil {
		return "", errHandoffFile
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errHandoffFile
	}
	return fmt.Sprintf("%d/%d", stat.Dev, stat.Ino) + handoffBirth(stat), nil
}
