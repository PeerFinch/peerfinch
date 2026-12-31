//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Match the directory itself as well as its resolved path. A fresh checkout
// at yesterday's path should not silently inherit its task list.
func handoffDirectory() (string, string, error) {
	// os.Getwd may preserve the shell's spelling of PWD, including a
	// different capitalization of the same directory on macOS.
	cwd, err := syscall.Getwd()
	if err != nil {
		return "", "", errHandoffFile
	}
	dir, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", "", errHandoffFile
	}
	info, err := os.Stat(".")
	if err != nil {
		return "", "", errHandoffFile
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", "", errHandoffFile
	}
	return dir, fmt.Sprintf("%d/%d", stat.Dev, stat.Ino) + handoffBirth(stat), nil
}
