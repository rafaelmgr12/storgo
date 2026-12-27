package folder

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
)

// recover finishes a change that a crash or an error interrupted. It removes a
// staged file only when the same bytes exist elsewhere or can be fetched again.
func (d *Dest) recover(ctx context.Context, root *os.Root) error {
	pending, err := d.state.queries.GetPending(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err := d.cleanStaging(root, pending.StagedName); err != nil {
		return fmt.Errorf("%w: %w", errFolder, err)
	}
	if pending.StagedName == "" {
		return nil
	}

	ctx = context.WithoutCancel(ctx)
	e := Entry{Path: pending.Path, Revision: pending.Revision, ObjectID: pending.ObjectID}
	staged := stagingDir + "/" + pending.StagedName
	r, err := d.interrupted(root, e, pending, staged)
	if err != nil {
		return err
	}
	if final(r.outcome) {
		return d.settle(ctx, root, e, r, staged)
	}
	// Nothing changed. The cycle handles the entry again.
	if err := d.state.queries.ClearPending(ctx); err != nil {
		return err
	}
	if err := root.Remove(staged); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %w", errFolder, err)
	}
	return nil
}

// cleanStaging deletes every staged file except keep, which the database knows.
// It stops at a file that may be the only copy of a local edit, which happens
// when folder.db was lost or restored from an older backup.
func (d *Dest) cleanStaging(root *os.Root, keep string) error {
	dir, err := openDir(root, stagingDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	names, err := readNames(dir)
	if err != nil {
		return err
	}
	for _, name := range names {
		info, err := dir.Lstat(name)
		if err != nil {
			return err
		}
		if name == keep || !info.Mode().IsRegular() {
			continue
		}
		disposable := strings.HasSuffix(name, partSuffix) || hasOtherName(info) || d.isStored(root, name)
		if !disposable {
			return errStagedEdit
		}
		if err := dir.Remove(name); err != nil {
			return err
		}
	}
	return nil
}

// isStored reports whether the object store has the bytes of a staged file. Any
// doubt counts as no, because the caller deletes the file.
func (d *Dest) isStored(root *os.Root, name string) bool {
	id, err := digestStaged(root, name)
	if err != nil {
		return false
	}
	object, err := d.objects.Get(id)
	if err != nil {
		return false
	}
	defer object.Close()
	got, err := digest(object)
	return err == nil && got == id
}

// interrupted works out how far the change of e got. An empty result means
// that the destination did not change. Deciding it here, and not by comparing
// the destination again, keeps a file that B delivered from looking like a
// local edit when the source has already moved to another revision.
func (d *Dest) interrupted(root *os.Root, e Entry, pending folderdb.GetPendingRow, staged string) (result, error) {
	saved, both := result{outcome: OutcomeSaved}, result{outcome: OutcomeConflict}
	id, err := digestStaged(root, staged)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return result{}, nil
	case errors.Is(err, errNotRegular):
		_, err := d.undo(root, e, staged)
		return result{}, err
	case err != nil:
		return result{}, fmt.Errorf("%w: %w", errStagedEdit, err)
	}

	conflict, conflictErr := conflictPath(e)
	switch {
	case sameFile(root, staged, e.Path): // Linked. The user may have edited it since.
		return saved, nil
	case conflictErr == nil && sameFile(root, staged, conflict):
		return both, nil
	case id == e.ObjectID: // Not swapped, or swapped with the same bytes.
		if got, _, err := inspect(root, e.Path); err == nil && got == id {
			return saved, nil
		}
		return result{}, nil
	case id == pending.PreviousID: // Swapped.
		return saved, nil
	default:
		return both, d.keepEdit(root, e, staged, id)
	}
}
