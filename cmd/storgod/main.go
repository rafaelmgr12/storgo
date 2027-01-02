// Command storgod runs a node and provides a small HTTP client.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/rafaelmgr12/storgo/internal/config"
)

const configUsage = "YAML settings file (default " + config.DefaultFile + ", if present)"

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "storgod:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: storgod serve|put|get|replicate|fetch|share|unshare|sync-status|sync-accept|invite|pair|devices|revoke|address|token|reset-identity|leave-paired-mode [options]")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch args[0] {
	case "serve":
		return serve(ctx, args[1:], out)
	case "token", "reset-identity", "leave-paired-mode":
		return offline(ctx, args, os.Stdin, out)
	}
	return client(ctx, args, os.Stdin, out)
}
