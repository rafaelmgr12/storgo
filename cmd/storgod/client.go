package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rafaelmgr12/storgo/internal/apitoken"
	"github.com/rafaelmgr12/storgo/internal/config"
	"github.com/rafaelmgr12/storgo/internal/httpclient"
)

func client(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	command := args[0]
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	file := f.String("config", "", configUsage)
	api := f.String("api", "", "node HTTP URL (default from the settings)")
	peer := f.String("peer", "", "peer P2P address")
	after := f.String("after", "", "sync-status page cursor")
	address := f.String("address", "", "invite: P2P address of this node for the other device")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	switch command {
	case "pair":
		if f.NArg() != 0 { // Other users can see arguments, and the shell saves them.
			return errors.New("pair reads the code from standard input, not from an argument")
		}
	case "sync-status", "invite", "devices":
		if f.NArg() != 0 {
			return fmt.Errorf("unexpected %s arguments", command)
		}
	default:
		if f.NArg() != 1 {
			return errors.New("expected one file path, object ID, folder ID, device ID or address")
		}
	}

	cfg, err := config.Load(*file)
	if err != nil {
		return err
	}
	if *api != "" {
		cfg.APIURL = *api
	}
	c, err := httpclient.New(cfg.APIURL, nil)
	if err != nil {
		return err
	}
	if cfg.APITokenFile != "" {
		token, err := apitoken.Read(cfg.APITokenFile)
		if err != nil {
			return err
		}
		if c, err = c.WithToken(token); err != nil {
			return err
		}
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
	case "sync-status":
		return c.SyncStatus(ctx, *after, out)
	case "sync-accept":
		return c.AcceptFolder(ctx, arg, out)
	case "invite":
		return c.Invite(ctx, *address, out)
	case "pair":
		code, err := readLine(in, "Paste the code of the other device: ")
		if err != nil {
			return err
		}
		return c.Pair(ctx, code, out)
	case "devices":
		return c.Devices(ctx, out)
	case "revoke":
		return c.Revoke(ctx, arg, out)
	case "address":
		return c.SetAddress(ctx, arg, out)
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

// readLine reads one line of at most 4 KiB. It shows prompt only to a person.
func readLine(in io.Reader, prompt string) (string, error) {
	if f, ok := in.(*os.File); ok {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			fmt.Fprint(os.Stderr, prompt)
		}
	}
	line, err := bufio.NewReader(io.LimitReader(in, 4<<10)).ReadString('\n')
	if line = strings.TrimSpace(line); line != "" {
		return line, nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		err = errors.New("empty line")
	}
	return "", fmt.Errorf("read standard input: %w", err)
}
