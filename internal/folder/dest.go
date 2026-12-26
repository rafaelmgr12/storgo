package folder

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
)

// DestObjects opens the verified objects that the destination has received.
type DestObjects interface {
	Get(id string) (io.ReadCloser, error)
}

// Dest saves the revisions of one source into one folder.
type Dest struct {
	state   *state
	objects DestObjects
	log     *slog.Logger
	// step runs after each point where a crash leaves a different state.
	step func(point string)
}

// OpenDest binds the folder at path to <data>/folder.db.
func OpenDest(ctx context.Context, data, path string, objects DestObjects, log *slog.Logger) (*Dest, error) {
	s, err := openState(ctx, data, path, RoleDest)
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	return &Dest{state: s, objects: objects, log: log, step: func(string) {}}, nil
}

// Close closes the database.
func (d *Dest) Close() error { return d.state.close() }

// result is what happened to one revision.
type result struct{ outcome, reason string }

func blocked(err error) result { return result{OutcomeBlocked, reasonOf(err)} }

// commit records the result of e and forgets the pending change. It asks for a
// new receipt only if the source would learn something from it.
func (d *Dest) commit(ctx context.Context, e Entry, r result) error {
	tx, err := d.state.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := d.state.queries.WithTx(tx)
	row, err := q.GetDestFile(ctx, e.Path)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	next := folderdb.SaveDestFileParams{
		Path: e.Path, Revision: e.Revision, ObjectID: e.ObjectID, DeliveredID: row.DeliveredID,
		Outcome: r.outcome, Reason: r.reason, ReceiptPending: true,
	}
	if row.Revision == e.Revision && row.ObjectID == e.ObjectID && row.Outcome == r.outcome && row.Reason == r.reason {
		next.ReceiptPending = row.ReceiptPending
	}
	if final(r.outcome) {
		next.DeliveredID = e.ObjectID
	}
	if err := q.SaveDestFile(ctx, next); err != nil {
		return err
	}
	if err := q.ClearPending(ctx); err != nil {
		return err
	}
	return tx.Commit()
}
