package main

import "golang.org/x/sys/unix"

const (
	replyGetAttr   = unix.TCGETS
	replyFlushAttr = unix.TCSETSF
)
