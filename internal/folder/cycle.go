package folder

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"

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
