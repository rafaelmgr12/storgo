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
	return reconcile(ctx, id, peers, n.transfers().replicate)
}

type pushObject func(ctx context.Context, addr, id string) error

// reconcile attempts each distinct address once, in caller-supplied order.
func reconcile(ctx context.Context, id string, peers []string, push pushObject) error {
	if len(peers) == 0 {
		return errors.New("at least one peer is required")
	}
	var failures []error
	seen := make(map[string]struct{}, len(peers))
	for _, peer := range peers {
		if _, ok := seen[peer]; ok {
			continue
		}
		seen[peer] = struct{}{}
		if err := ctx.Err(); err != nil {
			failures = append(failures, err)
			break
		}
		if err := push(ctx, peer, id); err != nil {
			failures = append(failures, fmt.Errorf("replicate to %s: %w", peer, err))
			// Closing the connection can surface a network error instead of ctx.Err().
			if cause := ctx.Err(); cause != nil {
				if !errors.Is(err, cause) {
					failures = append(failures, cause)
				}
				break
			}
		}
	}
	return errors.Join(failures...)
}
