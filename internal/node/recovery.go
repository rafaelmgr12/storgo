package node

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/rafaelmgr12/storgo/internal/apitoken"
	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/identity"
	"github.com/rafaelmgr12/storgo/internal/pairing"
	"github.com/rafaelmgr12/storgo/internal/privatefile"
	"github.com/rafaelmgr12/storgo/internal/store"
)

func pairingPath(root string) string {
	return filepath.Join(identity.CredentialsDir(root), "pairing.db")
}

// TokenPath returns where the node at root keeps its HTTP API token.
func TokenPath(root string) string { return filepath.Join(identity.CredentialsDir(root), "api-token") }

// ResetIdentity ends every pairing of the stopped node at root and gives it a
// new key, node ID and API token. syncDest is the folder that it receives, if
// any. After an error or an interruption, run it again.
func ResetIdentity(ctx context.Context, root, syncDest string) error {
	return offline(ctx, root, syncDest, resetIdentity, func(string) {})
}

// LeavePairedMode ends every pairing of the stopped node at root, deletes its
// credentials and returns it to open mode with a new node ID. Otherwise it is
// like ResetIdentity.
func LeavePairedMode(ctx context.Context, root, syncDest string) error {
	return offline(ctx, root, syncDest, leavePairedMode, func(string) {})
}

// offline ends every pairing and then runs finish. The order matters: the
// recovery can still record an outcome, which Forget drops, and only finish
// lets the node start again without a pairing. step runs where a crash leaves
// another state.
func offline(ctx context.Context, root, syncDest string, finish func(root string, s *identity.Stopped, step func(string)) error, step func(string)) (err error) {
	stopped, err := identity.LockStopped(root)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stopped.Close()) }()
	files, err := folder.OpenOffline(ctx, root, syncDest, store.NewObjectStore(filepath.Join(root, "storage")))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, files.Close()) }()

	if err := files.Recover(ctx); err != nil {
		return fmt.Errorf("nothing was reset: %w", err)
	}
	step("recovered")
	if err := privatefile.MkdirAll(identity.CredentialsDir(root)); err != nil {
		return fmt.Errorf("credentials directory: %w", err)
	}
	if err := pairing.Reset(ctx, pairingPath(root)); err != nil {
		return err
	}
	step("unpaired")
	if err := files.Forget(ctx); err != nil {
		return fmt.Errorf("forget the folder of the old pairing: %w", err)
	}
	step("forgotten")
	return finish(root, stopped, step)
}

func resetIdentity(root string, s *identity.Stopped, step func(string)) error {
	if err := apitoken.Rotate(TokenPath(root)); err != nil {
		return err
	}
	step("rotated")
	// It comes last, so a new identity proves that every other step finished.
	return s.Reset()
}

func leavePairedMode(_ string, s *identity.Stopped, step func(string)) error {
	if err := s.DeleteCredentials(); err != nil {
		return fmt.Errorf("delete credentials: %w", err)
	}
	step("deleted")
	return s.Leave()
}
