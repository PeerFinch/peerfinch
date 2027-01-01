//go:build !devicecheck

package main

import (
	"context"
	"errors"
)

func runCLI(ctx context.Context, args []string) error {
	err := cli(ctx, args)
	if len(args) < 2 || !errors.Is(err, context.Canceled) || errors.Is(err, errWriteCanceled) {
		return err
	}
	// main treats a canceled listener as a clean stop. A foreground command
	// without a receipt must instead fail, even if it already spent its wait.
	switch args[0] {
	case "once":
		switch args[1] {
		case "next":
			return errors.New("interrupted. On request check once next without --wait in the original reviewing chat")
		case "result":
			if len(args) > 2 && args[2] == "--follow-up" {
				return errors.New("interrupted. Check once result --follow-up without --wait in the original asking chat")
			}
			return errors.New("interrupted. Check once result without --wait in the original asking chat")
		}
	case "patch":
		switch args[1] {
		case "next":
			return errors.New("interrupted. Check patch status in the original reviewing chat")
		case "result":
			return errors.New("interrupted. Check patch result for the same round without --wait in the original asking chat")
		}
	default:
		return err
	}
	return errors.New("local command interrupted. A write may have succeeded. Check the original receipt before retrying")
}
