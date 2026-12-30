package main

import "golang.org/x/sys/unix"

const (
	replyGetAttr   = unix.TIOCGETA
	replyFlushAttr = unix.TIOCSETAF
)
