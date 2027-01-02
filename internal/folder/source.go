package folder

import (
	"context"
	"database/sql"
	"errors"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
	"github.com/rafaelmgr12/storgo/internal/store"
)

// PageSize limits the entries of one Page.
const PageSize = 256

// Outcomes of a revision on the destination. Saved and conflict are final.
const (
	OutcomeSaved    = "saved"
	OutcomeConflict = "conflict"
	OutcomeBlocked  = "blocked"
)

// Reasons for a blocked revision.
const (
	reasonDiskFull   = "disk_full"
	reasonPermission = "permission"
	reasonPath       = "path"
	reasonNameTaken  = "name_taken"
	reasonNoSwap     = "no_swap"
	reasonObject     = "object"
	reasonBusy       = "busy"
	reasonIO         = "io"
)

// ErrUnknownRevision means that the source never recorded what a receipt names.
var ErrUnknownRevision = errors.New("unknown revision")

// Entry is the current revision of one file on the source.
type Entry struct {
	Path     string
	Revision int64
	ObjectID string
	Size     int64
}

// Page holds entries in increasing byte order of their paths. Next is the
// cursor of the following page, or empty on the last one.
type Page struct {
	FolderID string
	Entries  []Entry
	Next     string
}

// Receipt reports what the destination did with one revision.
type Receipt struct {
	FolderID string
	Path     string
	Revision int64
	ObjectID string
	Outcome  string
	Reason   string
}

func (r Receipt) valid() bool {
	if !ValidPath(r.Path) || r.Revision < 1 || !store.ValidObjectID(r.ObjectID) {
		return false
	}
	switch r.Outcome {
	case OutcomeSaved, OutcomeConflict:
		return r.Reason == ""
	case OutcomeBlocked:
		// The peer is not authenticated, so its text never reaches the status.
		switch r.Reason {
		case reasonDiskFull, reasonPermission, reasonPath, reasonNameTaken,
			reasonNoSwap, reasonObject, reasonBusy, reasonIO:
			return true
		}
	}
	return false
}

func final(outcome string) bool { return outcome == OutcomeSaved || outcome == OutcomeConflict }

// Page lists up to PageSize current entries whose paths follow after.
func (s *Source) Page(ctx context.Context, after string) (Page, error) {
	b, err := s.state.queries.GetBinding(ctx)
	if err != nil {
		return Page{}, err
	}
	rows, err := s.state.queries.ListEntries(ctx, folderdb.ListEntriesParams{After: after, PageSize: PageSize + 1})
	if err != nil {
		return Page{}, err
	}
	p := Page{FolderID: b.FolderID, Entries: make([]Entry, 0, len(rows))}
	for _, row := range rows {
		p.Entries = append(p.Entries, Entry(row))
	}
	return p.cut(), nil
}

// Unconfirmed lists the entries of Page that have no final outcome. The
// destination uses it to notice receipts that this database has lost.
func (s *Source) Unconfirmed(ctx context.Context, after string) (Page, error) {
	b, err := s.state.queries.GetBinding(ctx)
	if err != nil {
		return Page{}, err
	}
	rows, err := s.state.queries.ListUnconfirmed(ctx, folderdb.ListUnconfirmedParams{After: after, PageSize: PageSize + 1})
	if err != nil {
		return Page{}, err
	}
	p := Page{FolderID: b.FolderID, Entries: make([]Entry, 0, len(rows))}
	for _, row := range rows {
		p.Entries = append(p.Entries, Entry(row))
	}
	return p.cut(), nil
}

// cut limits p to PageSize entries and sets the cursor if it had more.
func (p Page) cut() Page {
	if len(p.Entries) > PageSize {
		p.Entries = p.Entries[:PageSize]
		p.Next = p.Entries[PageSize-1].Path
	}
	return p
}

// IsPublished reports whether an object is the current revision of a listed
// file and the folder still has the ID that the caller was authorized for. An
// older revision or a removed file is not published, even if its bytes are
// still stored.
func (s *Source) IsPublished(ctx context.Context, folderID, objectID string) (bool, error) {
	return s.state.queries.IsPublished(ctx, folderdb.IsPublishedParams{FolderID: folderID, ObjectID: objectID})
}

// Binding returns the ID of the folder and the sender whose receipts count.
func (s *Source) Binding(ctx context.Context) (folderID, receiptsFrom string, err error) {
	b, err := s.state.queries.GetBinding(ctx)
	return b.FolderID, b.ReceiptsFrom, err
}

// AcceptReceiptsFrom makes the receipts of dest the only ones that count and
// forgets those of any other destination. An empty dest accepts none.
func (s *Source) AcceptReceiptsFrom(ctx context.Context, dest string) error {
	return s.state.acceptReceiptsFrom(ctx, dest)
}

// Confirm commits a receipt of the destination from. Repeating one changes
// nothing, and a blocked receipt never replaces a final outcome.
func (s *Source) Confirm(ctx context.Context, from string, r Receipt) error {
	if from == "" || !r.valid() {
		return ErrUnknownRevision
	}
	tx, err := s.state.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.state.queries.WithTx(tx)
	b, err := q.GetBinding(ctx)
	if err != nil {
		return err
	}
	row, err := q.GetSourceRevision(ctx, folderdb.GetSourceRevisionParams{Path: r.Path, Revision: r.Revision})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUnknownRevision
	}
	if err != nil {
		return err
	}
	// The destination can change after the caller checked it. Comparing it in
	// this transaction keeps a late receipt out.
	if b.ReceiptsFrom != from || b.FolderID != r.FolderID || row.ObjectID != r.ObjectID {
		return ErrUnknownRevision
	}
	if row.Outcome == r.Outcome && row.Reason == r.Reason || final(row.Outcome) && !final(r.Outcome) {
		return nil
	}
	if err := q.ConfirmSourceRevision(ctx, folderdb.ConfirmSourceRevisionParams{
		Outcome: r.Outcome, Reason: r.Reason, ConfirmedAt: s.now().UnixNano(), Path: r.Path, Revision: r.Revision,
	}); err != nil {
		return err
	}
	return tx.Commit()
}
