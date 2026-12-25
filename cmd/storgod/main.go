// Command storgod runs a node and provides a small HTTP client.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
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
		return errors.New("usage: storgod serve|put|get|replicate|fetch|share|unshare [options]")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if args[0] == "serve" {
		return serve(ctx, args[1:], out)
	}
	return client(ctx, args, out)
}

// loadConfig applies the flags set on the command line over the other sources.
func loadConfig(f *flag.FlagSet, file string) (config.Config, error) {
	set := make(map[string]string)
	f.Visit(func(fl *flag.Flag) {
		// These flags are not settings.
		if fl.Name != "config" && fl.Name != "peer" {
			set[strings.ReplaceAll(fl.Name, "-", "_")] = fl.Value.String()
		}
	})
	return config.Load(file, set)
}
