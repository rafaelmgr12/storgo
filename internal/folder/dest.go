package folder

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
)

// Remote errors that decide how a cycle continues. Any other error counts as
// a failed transfer.
var (
	// ErrIdentity means that another node answered at the source address.
	ErrIdentity = errors.New("unexpected source identity")
	// ErrProtocol means that the source sent an invalid reply.
	ErrProtocol = errors.New("invalid folder response")
	// ErrUnavailable means that the source offers no folder to this node.
	ErrUnavailable = errors.New("folder unavailable on the source")
	// ErrObject means that no object matches an entry.
	ErrObject = errors.New("object does not match its entry")
	// ErrNotPaired means that the source gives this node no access.
	ErrNotPaired = errors.New("not paired with the source")
	// ErrChanged means that the source no longer publishes an object. Its next
	// list names another revision or omits the file.
	ErrChanged = errors.New("object no longer published")
)

// Remote talks to the source. It validates identities and complete pages.
type Remote interface {
	List(ctx context.Context, after string) (Page, error)
	// Unconfirmed lists the entries without a final outcome on the source. It
	// returns ErrUnavailable if the source is too old to answer.
	Unconfirmed(ctx context.Context, after string) (Page, error)
	// Fetch stores the verified object of e in the local object store.
	Fetch(ctx context.Context, e Entry) error
	// Confirm returns nil only after the source committed r.
	Confirm(ctx context.Context, r Receipt) error
}

// DestObjects opens the verified objects that the destination has received.
type DestObjects interface {
	Get(id string) (io.ReadCloser, error)
}

// Dest saves the revisions of one source into one folder.
type Dest struct {
	state   *state
	objects DestObjects
	remote  Remote
	log     *slog.Logger
	wait    func(context.Context, time.Duration)
	now     func() time.Time
	// step runs after each point where a crash leaves a different state.
	step func(point string)

	mu        sync.Mutex
	last      cycleSummary
	completed time.Time // Start of the last cycle that read every page.
}

// OpenDest binds the folder at path to <data>/folder.db. Start Run once and
// wait for it before calling Close.
func OpenDest(ctx context.Context, data, path string, objects DestObjects, remote Remote, log *slog.Logger) (*Dest, error) {
	s, err := openState(ctx, data, path, RoleDest)
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	return &Dest{state: s, objects: objects, remote: remote, log: log,
		wait: wait, now: time.Now, step: func(string) {}}, nil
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
