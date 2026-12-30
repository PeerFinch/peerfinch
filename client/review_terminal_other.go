//go:build !windows && !darwin && !linux

package main

import "os"

func openReviewTerminal(*os.File) (reviewTerminal, error) {
	return nil, errReviewTerminal
}
