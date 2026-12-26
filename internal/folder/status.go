package folder

import (
	"context"
	"errors"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
)

// States of a file besides the outcomes of its current revision.
const (
	stateWaiting   = "waiting"
	stateNotSynced = "not_synced"
)

// ErrInvalidCursor means that a status cursor is not a valid path.
var ErrInvalidCursor = errors.New("invalid cursor")

// Status summarizes one role and lists one page of files in path order.
type Status struct {
	Role     string `json:"role"`
	FolderID string `json:"folder_id"`
	// ScannedAt is when the last finished scan or cycle started. A later edit
	// is not covered.
	ScannedAt *time.Time       `json:"scanned_at"`
	AllSaved  bool             `json:"all_saved"`
	LastError string           `json:"last_error"`
	Counts    map[string]int64 `json:"counts"`
	Files     []FileStatus     `json:"files"`
	Next      *string          `json:"next_cursor"`
}

// FileStatus describes the current revision of one file. SavedRevision and
// SavedAt describe the last one with a final outcome, which can be older.
type FileStatus struct {
	Path          string     `json:"path"`
	Revision      int64      `json:"revision"`
	State         string     `json:"state"`
	Reason        string     `json:"reason"`
	SavedRevision int64      `json:"saved_revision"`
	SavedAt       *time.Time `json:"saved_at"`
}

func newStatus(role, outcome, first string, completed time.Time) Status {
	st := Status{Role: role, Files: []FileStatus{}, Counts: map[string]int64{
		stateWaiting: 0, OutcomeBlocked: 0, OutcomeSaved: 0, OutcomeConflict: 0,
	}}
	if first != "none" {
		st.LastError = first
	}
	if !completed.IsZero() {
		completed = completed.UTC()
		st.ScannedAt = &completed
		// A partial scan or cycle left something out.
		st.AllSaved = outcome == "complete"
	}
	return st
}

func (st *Status) add(f FileStatus) {
	if len(st.Files) == PageSize {
		if st.Next == nil {
			st.Next = &st.Files[PageSize-1].Path
		}
		return
	}
	st.Files = append(st.Files, f)
}

func checkCursor(after string) error {
	if after != "" && !ValidPath(after) {
		return ErrInvalidCursor
	}
	return nil
}

// Status reports what the destination confirmed. Read the result of the last
// scan before the database, so that a revision recorded meanwhile can only
// make AllSaved false.
func (s *Source) Status(ctx context.Context, after string) (Status, error) {
	if err := checkCursor(after); err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	last, completed := s.last, s.completed
	s.mu.Unlock()
	st := newStatus(RoleSource, last.outcome, last.first, completed)
	// Read the counts and the files at one moment. A receipt that arrives in
	// between would make them disagree.
	tx, err := s.state.db.BeginTx(ctx, nil)
	if err != nil {
		return Status{}, err
	}
	defer tx.Rollback()
	q := s.state.queries.WithTx(tx)
	b, err := q.GetBinding(ctx)
	if err != nil {
		return Status{}, err
	}
	st.FolderID = b.FolderID
	st.Counts[stateNotSynced] = 0
	for name, n := range map[string]int{
		"ignored": last.ignored, "unsupported": last.unsupported, "symlinks": last.symlinks,
		"special": last.special, "unreadable_dirs": last.unreadableDirs,
	} {
		st.Counts[name] = int64(n)
	}

	states, err := q.CountSourceStates(ctx)
	if err != nil {
		return Status{}, err
	}
	for _, row := range states {
		st.Counts[row.State] = row.Files
		if row.Files > 0 && !final(row.State) {
			st.AllSaved = false
		}
	}
	rows, err := q.ListSourceStatus(ctx, folderdb.ListSourceStatusParams{After: after, PageSize: PageSize + 1})
	if err != nil {
		return Status{}, err
	}
	for _, row := range rows {
		f := FileStatus{Path: row.Path, Revision: row.Revision, State: row.Outcome, Reason: row.Reason, SavedRevision: row.SavedRevision}
		if row.Outcome == "" {
			f.State = stateWaiting
		}
		if row.Problem != "" {
			f.State, f.Reason = stateNotSynced, row.Problem
		}
		if row.SavedRevision > 0 {
			at := time.Unix(0, row.SavedAt).UTC()
			f.SavedAt = &at
		}
		st.add(f)
	}
	return st, nil
}
