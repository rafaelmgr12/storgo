package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/rafaelmgr12/storgo/internal/apitoken"
	"github.com/rafaelmgr12/storgo/internal/config"
	"github.com/rafaelmgr12/storgo/internal/node"
)

// offline runs a command on the data directory itself, without the HTTP API.
// Only someone with access to that directory can use it.
func offline(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	command := args[0]
	args = args[1:]
	if command == "token" {
		if len(args) == 0 || args[0] != "rotate" {
			return errors.New("usage: storgod token rotate [options]")
		}
		args = args[1:]
	}
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	file := f.String("config", "", configUsage)
	yes := f.Bool("yes", false, "do not ask for confirmation")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fmt.Errorf("unexpected %s arguments", command)
	}
	cfg, err := config.Load(*file)
	if err != nil {
		return err
	}

	change, warning, done := node.ResetIdentity,
		"This ends every pairing and replaces the key, the node ID and the API token. Files stay in place.",
		"The node has a new identity. Revoke the old one on the other device and pair again."
	switch command {
	case "token":
		if err := rotateToken(cfg.DataDir); err != nil {
			return err
		}
		_, err := fmt.Fprintln(out, "The old API token no longer works.")
		return err
	case "leave-paired-mode":
		change, warning, done = node.LeavePairedMode,
			"This ends every pairing, deletes the credentials and lets the node accept unauthenticated peers again. Files stay in place.",
			"The node is in open mode with a new node ID."
	}
	if !*yes {
		fmt.Fprintf(os.Stderr, "%s\nData directory: %s\n", warning, cfg.DataDir)
		if answer, err := readLine(in, "Type yes to continue: "); err != nil || answer != "yes" {
			return errors.New("not confirmed: nothing changed")
		}
	}
	if err := change(ctx, cfg.DataDir, cfg.SyncDest); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, done)
	return err
}

// rotateToken replaces the token of a node, also while it runs.
func rotateToken(root string) error {
	path := node.TokenPath(root)
	if _, err := os.Lstat(path); err != nil {
		return fmt.Errorf("find the API token of this node: %w", err)
	}
	return apitoken.Rotate(path)
}
