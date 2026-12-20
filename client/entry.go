//go:build !devicecheck

package main

import "context"

func runCLI(ctx context.Context, args []string) error {
	return cli(ctx, args)
}
