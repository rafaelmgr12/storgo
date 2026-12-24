// Package pull adapts the peer protocol and local store to the replication manager.
package pull

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strconv"

	"github.com/rafaelmgr12/storgo/internal/catalog"
	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/replication"
	"github.com/rafaelmgr12/storgo/internal/store"
)

// New wires a validated source and local presence checks into the scheduler.
// The node owns the context and goroutine that run the manager.
func New(addr, expected string, remote peer.Peer, objects *store.ObjectStore, logger *slog.Logger) *replication.Manager {
	src := pullSource{addr: addr, expected: expected, transfer: remote}
	return replication.New(src, presence{store: objects}, logger)
}

type pullSource struct {
	addr, expected string
	transfer       peer.Peer
}

// Validate accepts a disabled source or a complete, non-local source pair.
func Validate(addr, expected, local string) error {
	if addr == "" && expected == "" {
		return nil
	}
	host, port, err := net.SplitHostPort(addr)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || host == "" || portErr != nil || number == 0 || !store.ValidObjectID(expected) {
		return errors.New("pull requires a host:port and 64-character lowercase hex source ID")
	}
	if expected == local {
		return errors.New("cannot pull from the local node")
	}
	return nil
}

func (s pullSource) List(ctx context.Context, after string) (replication.Page, error) {
	p, err := peer.ListPage(ctx, s.addr, s.expected, after)
	return replication.Page{IDs: p.IDs, Next: p.Next}, sourceError(err)
}

func (s pullSource) Fetch(ctx context.Context, id string) error {
	return sourceError(s.transfer.FetchFrom(ctx, s.addr, id, s.expected))
}

func sourceError(err error) error {
	switch {
	case errors.Is(err, peer.ErrSourceChanged):
		return replication.ErrIdentity
	case errors.Is(err, peer.ErrBadPage), errors.Is(err, catalog.ErrUnavailable):
		return replication.ErrProtocol
	default:
		return err
	}
}

type presence struct{ store *store.ObjectStore }

func (p presence) Has(id string) (bool, error) {
	r, err := p.store.Get(id)
	if errors.Is(err, store.ErrObjectNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, r.Close()
}
