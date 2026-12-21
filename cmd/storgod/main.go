// Command storgod runs a node and provides a small HTTP client.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rafaelmgr12/storgo/internal/httpapi"
	"github.com/rafaelmgr12/storgo/internal/node"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "storgod:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: storgod serve|put|get|replicate|fetch [options]")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if args[0] == "serve" {
		return serve(ctx, args[1:], out)
	}
	return client(ctx, args, out)
}

func serve(ctx context.Context, args []string, out io.Writer) error {
	f := flag.NewFlagSet("serve", flag.ContinueOnError)
	data := f.String("data", env("STORGO_DATA_DIR", "./storgo-data"), "node data directory")
	p2p := f.String("p2p", env("STORGO_P2P_ADDR", "127.0.0.1:7000"), "P2P listen address")
	api := f.String("http", env("STORGO_HTTP_ADDR", "127.0.0.1:8080"), "HTTP listen address")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected serve arguments")
	}
	n, err := node.New(*data, *p2p)
	if err != nil {
		return err
	}
	defer n.Close()
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	s := &http.Server{Addr: *api, Handler: httpapi.Observe(httpapi.NewHandler(n), logger), ReadHeaderTimeout: 5 * time.Second}
	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe() }()
	fmt.Fprintf(out, "node %s listening on P2P %s and HTTP %s\n", n.ID, n.Addr(), *api)
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.Shutdown(shutdown); err != nil {
			_ = s.Close()
			return err
		}
		return nil
	}
}
