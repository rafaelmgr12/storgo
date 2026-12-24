package node

import (
	"context"
	"errors"
	"net"
	"strconv"

	"github.com/rafaelmgr12/storgo/internal/catalog"
	"github.com/rafaelmgr12/storgo/internal/node/peer"
	"github.com/rafaelmgr12/storgo/internal/replication"
	"github.com/rafaelmgr12/storgo/internal/store"
)

type pullSource struct {
	addr, expected string
	transfer       peer.Peer
}

func (o Options) validateSource(local string) error {
	if o.PullFrom == "" && o.PullID == "" {
		return nil
	}
	host, port, err := net.SplitHostPort(o.PullFrom)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || host == "" || portErr != nil || number == 0 || !store.ValidObjectID(o.PullID) {
		return errors.New("pull requires a host:port and 64-character lowercase hex source ID")
	}
	if o.PullID == local {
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

func (n *Node) startPull(parent context.Context, opts Options) {
	ctx, cancel := context.WithCancel(parent)
	n.cancelPull = cancel
	s := pullSource{addr: opts.PullFrom, expected: opts.PullID, transfer: n.transfers()}
	m := replication.New(s, presence{n.store}, opts.Logger)
	n.pullDone = make(chan struct{})
	go func() {
		defer close(n.pullDone)
		m.Run(ctx)
	}()
}
