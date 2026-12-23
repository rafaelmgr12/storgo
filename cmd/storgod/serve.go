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
	"strconv"

	"github.com/rafaelmgr12/storgo/internal/httpapi"
	"github.com/rafaelmgr12/storgo/internal/node"
)

func serve(ctx context.Context, args []string, out io.Writer) error {
	f := flag.NewFlagSet("serve", flag.ContinueOnError)
	data := f.String("data", env("STORGO_DATA_DIR", "./storgo-data"), "node data directory")
	p2p := f.String("p2p", env("STORGO_P2P_ADDR", "127.0.0.1:7000"), "P2P listen address")
	api := f.String("http", env("STORGO_HTTP_ADDR", "127.0.0.1:8080"), "HTTP listen address")
	pullFrom := f.String("pull-from", env("STORGO_PULL_FROM", ""), "source TCP host:port")
	pullID := f.String("pull-id", env("STORGO_PULL_ID", ""), "expected source node ID")
	publish, err := strconv.ParseBool(env("STORGO_PUBLISH_CATALOG", "false"))
	f.BoolVar(&publish, "publish-catalog", publish, "advertise explicitly shared object IDs")
	envErr := err
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected serve arguments")
	}

	f.Visit(func(flag *flag.Flag) {
		if flag.Name == "publish-catalog" {
			envErr = nil
		}
	})
	if envErr != nil {
		return errors.New("invalid STORGO_PUBLISH_CATALOG")
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	n, err := node.NewWithOptions(ctx, *data, *p2p, node.Options{
		PublishCatalog: publish, Logger: logger,
		PullFrom: *pullFrom, PullID: *pullID,
	})
	if err != nil {
		return err
	}
	defer n.Close()

	listener, err := net.Listen("tcp", *api)
	if err != nil {
		return fmt.Errorf("listen for HTTP: %w", err)
	}

	fmt.Fprintf(out, "node %s listening on P2P %s and HTTP %s\n", n.ID, n.Addr(), listener.Addr())
	return httpapi.Serve(ctx, listener, httpapi.Observe(httpapi.NewHandler(n), logger))
}
