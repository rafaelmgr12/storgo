package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"

	"github.com/rafaelmgr12/storgo/internal/config"
	"github.com/rafaelmgr12/storgo/internal/httpapi"
	"github.com/rafaelmgr12/storgo/internal/node"
)

func serve(ctx context.Context, args []string, out io.Writer) error {
	f := flag.NewFlagSet("serve", flag.ContinueOnError)
	file := f.String("config", "", configUsage)
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected serve arguments")
	}

	cfg, err := config.Load(*file)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	n, err := node.NewWithOptions(ctx, cfg.DataDir, cfg.P2PAddr, node.Options{
		PublishCatalog: cfg.PublishCatalog, Logger: logger,
		PullFrom: cfg.PullFrom, PullID: cfg.PullID,
		SyncSource: cfg.SyncSource, SyncToID: cfg.SyncToID,
		SyncDest: cfg.SyncDest, SyncFrom: cfg.SyncFrom, SyncFromID: cfg.SyncFromID,
	})
	if err != nil {
		return err
	}
	defer n.Close()

	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen for HTTP: %w", err)
	}

	fmt.Fprintf(out, "node %s listening on P2P %s and HTTP %s\n", n.ID, n.Addr(), listener.Addr())
	return httpapi.Serve(ctx, listener, httpapi.NewObservedHandler(n, logger))
}
