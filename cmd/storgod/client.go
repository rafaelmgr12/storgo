package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/rafaelmgr12/storgo/internal/httpclient"
)

func client(ctx context.Context, args []string, out io.Writer) error {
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

	c, err := httpclient.New(*api, nil)
	if err != nil {
		return err
	}
	arg := f.Arg(0)
	switch command {
	case "put":
		file, err := os.Open(arg)
		if err != nil {
			return err
		}
		defer file.Close()
		return c.Put(ctx, file, out)
	case "share", "unshare":
		return c.SetShared(ctx, arg, command == "share", out)
	case "get":
		return c.Get(ctx, arg, out)
	case "replicate", "fetch":
		if *peer == "" {
			return errors.New("-peer is required")
		}
		if command == "replicate" {
			return c.Replicate(ctx, *peer, arg, out)
		}
		return c.Fetch(ctx, *peer, arg, out)
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}
