//go:build !linux && !darwin && !windows

package main

import "syscall"

func handoffBirth(_ *syscall.Stat_t) string { return "" }
