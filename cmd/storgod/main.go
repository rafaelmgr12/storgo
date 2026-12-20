// Command storgod runs a node and provides a small HTTP client.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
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
	if args[0] == "serve" {
		return serve(args[1:], out)
	}
	return client(args, out)
}

func serve(args []string, out io.Writer) error {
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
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

func client(args []string, out io.Writer) error {
	command := args[0]
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	api := f.String("api", env("STORGO_API_URL", "http://127.0.0.1:8080"), "node HTTP URL")
	peer := f.String("peer", "", "peer P2P address")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 1 {
		return errors.New("expected one file path or object ID")
	}
	base, err := url.Parse(*api)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.RawQuery != "" || base.Fragment != "" {
		return errors.New("invalid API URL")
	}
	arg := f.Arg(0)
	var body io.Reader
	method := http.MethodPost
	path := ""
	switch command {
	case "put":
		file, err := os.Open(arg)
		if err != nil {
			return err
		}
		defer file.Close()
		body = file
		path = "/objects"
	case "get":
		method = http.MethodGet
		path = "/objects/" + url.PathEscape(arg)
	case "replicate", "fetch":
		if *peer == "" {
			return errors.New("-peer is required")
		}
		path = "/" + command + "/" + url.PathEscape(arg)
	default:
		return fmt.Errorf("unknown command %q", command)
	}
	base.Path = strings.TrimRight(base.Path, "/") + path
	if command == "replicate" || command == "fetch" {
		q := base.Query()
		q.Set("peer", *peer)
		base.RawQuery = q.Encode()
	}
	req, err := http.NewRequest(method, base.String(), body)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 2 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var result struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, result.Error)
	}
	_, err = io.Copy(out, resp.Body)
	return err
}
