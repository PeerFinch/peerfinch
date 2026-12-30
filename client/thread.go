package main

import (
	"context"
	"errors"
)

const threadPageSize = 20

var (
	errThreadLookup = errors.New("cannot verify this conversation. Check the selected contact or group, saved message ID and earlier replies on this device")
	errThreadCursor = errors.New("use next_before from this conversation with the same starting message")
)

// Start anywhere, e.g. with an incoming attachment. Only explicit replies
// in one already scoped history connect two records. A title, quote, draft
// parent, @mention or a similar timestamp never makes them part of a thread.
// Iterative traversal keeps deep conversations off the call stack.
func threadIDs(ctx context.Context, seed string, parents map[string]string) (string, map[string]bool, error) {
	root := seed
	for steps := 0; ; steps++ {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		parent, ok := parents[root]
		if !ok || !validID.MatchString(root) || steps >= len(parents) {
			return "", nil, errThreadLookup
		}
		if parent == "" {
			break
		}
		root = parent
	}
	children := make(map[string][]string)
	for id, parent := range parents {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		if parent != "" {
			children[parent] = append(children[parent], id)
		}
	}
	ids := map[string]bool{root: true}
	queue := []string{root}
	for i := 0; i < len(queue); i++ {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		for _, child := range children[queue[i]] {
			if ids[child] || !validID.MatchString(child) {
				return "", nil, errThreadLookup
			}
			ids[child] = true
			queue = append(queue, child)
		}
	}
	return root, ids, nil
}

// A page boundary, not a permission. Each read revalidates scope and records.
func threadCursor(scope, seed, root, id string) string {
	return hash([]byte("PeerFinch local thread\n" + scope + "\n" + seed + "\n" + root + "\n" + id))[:32]
}
