package node

import (
	"context"
	"sync"

	"github.com/rafaelmgr12/storgo/internal/catalog"
)

// A publisher drains local HTTP selection changes before closing SQLite.
// The peer listener separately drains all in-flight catalog reads.
type publisher struct {
	db      *catalog.Catalog
	mu      sync.Mutex
	closing bool
	active  sync.WaitGroup
}

func (p *publisher) close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	p.closing = true
	p.mu.Unlock()
	p.active.Wait()
	return p.db.Close()
}

func (n *Node) Publishing() bool { return n.publisher != nil }

// SetShared changes catalog membership, never object contents.
func (n *Node) SetShared(ctx context.Context, id string, shared bool) error {
	p := n.publisher
	if p == nil {
		return catalog.ErrUnavailable
	}
	p.mu.Lock()
	if p.closing {
		p.mu.Unlock()
		return catalog.ErrUnavailable
	}
	p.active.Add(1)
	p.mu.Unlock()
	defer p.active.Done()
	return p.db.Set(ctx, id, shared)
}
