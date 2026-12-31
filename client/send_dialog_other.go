//go:build !linux && !darwin && !windows

package main

import "context"

func nativeSendDialog(context.Context, sendWindow) (bool, error) {
	return false, errSendDialog
}
