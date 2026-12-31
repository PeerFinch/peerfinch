package main

import (
	"fmt"
	"syscall"
)

func handoffBirth(stat *syscall.Stat_t) string {
	return fmt.Sprintf("/%d.%09d", stat.Birthtimespec.Sec, stat.Birthtimespec.Nsec)
}
