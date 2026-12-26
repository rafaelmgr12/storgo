package folder

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
	"github.com/rafaelmgr12/storgo/internal/store"
)

type cycleSummary struct {
	outcome, first                                 string
	pages, entries, current                        int
	saved, conflicts, blocked, failed, regressions int
}

func (s *cycleSummary) record(class string) {
	if s.first == "none" {
		s.first = class
	}
	s.outcome = "partial"
}

// errFolderID means that the source has another folder ID than the bound one.
var errFolderID = errors.New("source folder ID changed")

// Run pulls from the source until ctx is canceled. The wait starts after each
// cycle. It returns early only when staging holds a local edit that it cannot
// save, because another cycle could lose it.
func (d *Dest) Run(ctx context.Context) {
	for ctx.Err() == nil {
		start := d.now()
		s := d.cycle(ctx)
		d.finish(start, s)
		d.log.Info("folder_cycle", "outcome", s.outcome, "duration_ms", d.now().Sub(start).Milliseconds(),
			"pages", s.pages, "entries", s.entries, "current", s.current, "saved", s.saved,
			"conflicts", s.conflicts, "blocked", s.blocked, "failed", s.failed,
			"regressions", s.regressions, "first_error", s.first)
		if s.outcome == "stopped" {
			return
		}
		if ctx.Err() == nil {
			d.wait(ctx, interval)
		}
	}
}

func (d *Dest) finish(start time.Time, s cycleSummary) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.last = s
	if s.outcome == "complete" || s.outcome == "partial" {
		d.completed = start
	}
}

func (d *Dest) cycle(ctx context.Context) cycleSummary {
	s := cycleSummary{outcome: "complete", first: "none"}
	err := d.pull(ctx, &s)
	if err == nil {
		return s
	}
	outcome, class := "failed", "database"
	var remote *remoteError
	switch {
	case errors.Is(err, errStagedEdit):
		outcome, class = "stopped", "staged_edit"
	case ctx.Err() != nil:
		outcome, class = "interrupted", "canceled"
	case errors.Is(err, errFolder):
		class = "folder"
	case errors.Is(err, errFolderID):
		class = "folder_id"
	case errors.As(err, &remote):
		class = remote.class()
		if s.pages == 0 {
			outcome = "unavailable"
		}
	}
	s.record(class)
	s.outcome = outcome
	return s
}

// remoteError marks an error of the source that ends a cycle.
type remoteError struct{ err error }

func (e *remoteError) Error() string { return e.err.Error() }
func (e *remoteError) Unwrap() error { return e.err }

func (e *remoteError) class() string {
	switch {
	case errors.Is(e.err, ErrIdentity):
		return "identity"
	case errors.Is(e.err, ErrProtocol):
		return "protocol"
	case errors.Is(e.err, ErrUnavailable):
		return "unavailable"
	default:
		return "network"
	}
}

// pull runs one cycle. Its error ends the cycle. Problems with one file go
// only to the summary.
func (d *Dest) pull(ctx context.Context, s *cycleSummary) error {
	root, err := d.state.openRoot()
	if err != nil {
		return fmt.Errorf("%w: %w", errFolder, err)
	}
	defer root.Close()
	if err := d.recover(ctx, root); err != nil {
		return err
	}
	for after := ""; ; {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, err := d.remote.List(ctx, after)
		if err != nil {
			return &remoteError{err}
		}
		if err := d.observe(ctx, p.FolderID); err != nil {
			return err
		}
		s.pages++
		s.entries += len(p.Entries)
		for _, e := range p.Entries {
			if err := d.handle(ctx, root, e, s); err != nil {
				return err
			}
		}
		if after = p.Next; after == "" {
			return nil
		}
	}
}

// observe binds the first folder ID and rejects any other one later. It
// remembers the rejected ID, which the operator can then accept.
func (d *Dest) observe(ctx context.Context, id string) error {
	tx, err := d.state.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := d.state.queries.WithTx(tx)
	b, err := q.GetBinding(ctx)
	if err != nil {
		return err
	}
	next := folderdb.SetFolderIDsParams{FolderID: b.FolderID}
	if b.FolderID == "" {
		next.FolderID = id
	} else if b.FolderID != id {
		next.SeenFolderID = id
	}
	if next.FolderID != b.FolderID || next.SeenFolderID != b.SeenFolderID {
		if err := q.SetFolderIDs(ctx, next); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if next.SeenFolderID != "" {
		return errFolderID
	}
	return nil
}

// handle applies one entry if its revision is newer than the last one that B
// handled, or if that one did not end yet.
func (d *Dest) handle(ctx context.Context, root *os.Root, e Entry, s *cycleSummary) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	row, err := d.state.queries.GetDestFile(ctx, e.Path)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	switch {
	case e.Revision < row.Revision, e.Revision == row.Revision && e.ObjectID != row.ObjectID:
		s.regressions++
		s.record("revision")
		return nil
	case e.Revision == row.Revision && final(row.Outcome):
		s.current++
		return nil
	}

	if err := d.fetch(ctx, e); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrIdentity) {
			return &remoteError{err}
		}
		s.failed++
		s.record("transfer")
		return nil
	}
	r, err := d.save(ctx, root, e, row.DeliveredID)
	if err != nil {
		return err
	}

	switch r.outcome {
	case OutcomeSaved:
		s.saved++
	case OutcomeConflict:
		s.conflicts++
	default:
		s.blocked++
		s.record(r.reason)
	}
	return nil
}

// fetch downloads the object of e unless B already has it.
func (d *Dest) fetch(ctx context.Context, e Entry) error {
	object, err := d.objects.Get(e.ObjectID)
	if err == nil {
		return object.Close()
	}
	if !errors.Is(err, store.ErrObjectNotFound) {
		return err
	}
	return d.remote.Fetch(ctx, e)
}
