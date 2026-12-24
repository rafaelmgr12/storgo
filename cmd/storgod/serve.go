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
	"strings"

	"github.com/rafaelmgr12/storgo/internal/config"
	"github.com/rafaelmgr12/storgo/internal/httpapi"
	"github.com/rafaelmgr12/storgo/internal/node"
)

func serve(ctx context.Context, args []string, out io.Writer) error {
	f := flag.NewFlagSet("serve", flag.ContinueOnError)
	def := config.Default()
	file := f.String("config", "", "optional YAML settings file")
	f.String("data", def.DataDir, "node data directory")
	f.String("p2p", def.P2PAddr, "P2P listen address")
	f.String("http", def.HTTPAddr, "HTTP listen address")
	f.String("pull-from", def.PullFrom, "source TCP host:port")
	f.String("pull-id", def.PullID, "expected source node ID")
	f.Bool("publish-catalog", def.PublishCatalog, "advertise explicitly shared object IDs")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected serve arguments")
	}

	set := make(map[string]string)
	f.Visit(func(flag *flag.Flag) {
		if flag.Name != "config" {
			set[strings.ReplaceAll(flag.Name, "-", "_")] = flag.Value.String()
		}
	})
	cfg, err := config.Load(*file, set)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	n, err := node.NewWithOptions(ctx, cfg.DataDir, cfg.P2PAddr, node.Options{
		PublishCatalog: cfg.PublishCatalog, Logger: logger,
		PullFrom: cfg.PullFrom, PullID: cfg.PullID,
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
	return httpapi.Serve(ctx, listener, httpapi.Observe(httpapi.NewHandler(n), logger))
}
