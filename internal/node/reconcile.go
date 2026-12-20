package node

import (
	"context"
	"errors"
	"fmt"
)

// Reconcile attempts to place id on each explicitly supplied peer. It is an
// idempotent, one-shot operation: callers own peer selection and scheduling.
// Failures are joined so an unavailable peer does not prevent other attempts.
func (n *Node) Reconcile(ctx context.Context, id string, peers []string) error {
	if len(peers) == 0 {
		return errors.New("at least one peer is required")
	}
	var failures error
	seen := make(map[string]struct{}, len(peers))
	for _, peer := range peers {
		if _, ok := seen[peer]; ok {
			continue
		}
		seen[peer] = struct{}{}
		if err := ctx.Err(); err != nil {
			return errors.Join(failures, err)
		}
		if err := n.Replicate(ctx, peer, id); err != nil {
			failures = errors.Join(failures, fmt.Errorf("replicate to %s: %w", peer, err))
		}
	}
	return failures
}
