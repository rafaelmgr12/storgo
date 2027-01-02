package folder

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
	"github.com/rafaelmgr12/storgo/internal/sqlitedb"
)

// Offline changes the folder.db of a stopped node. It does nothing for a node
// that never synced a folder.
type Offline struct {
	state *state
	dest  *Dest // Nil on the source.
}

// OpenOffline opens <data>/folder.db if it exists. dest is the folder of a
// destination, and the source does not need it. The caller closes the result.
func OpenOffline(ctx context.Context, data, dest string, objects DestObjects) (*Offline, error) {
	path := filepath.Join(data, "folder.db")
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return &Offline{}, nil
	}
	db, err := sqlitedb.Open(path)
	if err != nil {
		return nil, err
	}
	s := &state{db: db, queries: folderdb.New(db)}
	o := &Offline{state: s}
	if err := o.bind(ctx, dest, objects); err != nil {
		return nil, errors.Join(err, s.close())
	}
	return o, nil
}

func (o *Offline) bind(ctx context.Context, dest string, objects DestObjects) error {
	if err := sqlitedb.Migrate(ctx, o.state.db, migrations); err != nil {
		return fmt.Errorf("folder schema: %w", err)
	}
	b, err := o.state.queries.GetBinding(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read folder binding: %w", err)
	}
	if b.Role != RoleDest {
		return nil
	}
	if dest == "" {
		return errors.New("this node received a folder: set sync_dest to it")
	}
	if o.state.path, err = filepath.Abs(dest); err != nil {
		return err
	}
	o.state.rootID = b.RootID
	o.dest = &Dest{state: o.state, objects: objects, log: slog.New(slog.DiscardHandler),
		wait: wait, now: time.Now, step: func(string) {}}
	return nil
}

// Recover finishes the write that a crash interrupted on a destination. It
// fails if the folder is not mounted or staging may hold the only copy of a
// local edit.
func (o *Offline) Recover(ctx context.Context) error {
	if o.dest == nil {
		return nil
	}
	root, err := o.state.openRoot()
	if err != nil {
		return fmt.Errorf("%w: %w", errFolder, err)
	}
	defer root.Close()
	return o.dest.recover(ctx, root)
}

// Forget drops what this node knows about its peer. A source forgets the
// receipts. A destination forgets the outcomes, but not what it delivered, so
// that local edits still become conflicts. Call Recover first.
func (o *Offline) Forget(ctx context.Context) error {
	switch {
	case o.dest != nil:
		return o.state.queries.ResetDestFiles(ctx)
	case o.state != nil:
		return o.state.acceptReceiptsFrom(ctx, "")
	}
	return nil
}

// Close closes the database.
func (o *Offline) Close() error {
	if o.state == nil {
		return nil
	}
	return o.state.close()
}
