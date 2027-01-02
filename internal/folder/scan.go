package folder

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"sync"
	"time"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
)

const (
	// MaxFileSize equals the limit of an object transfer.
	MaxFileSize int64 = 64 << 20

	interval    = 30 * time.Second
	settleDelay = 2 * time.Second
)

// Problems that keep the last scan from recording a file.
const (
	problemTooLarge   = "too_large"
	problemUnreadable = "unreadable"
	problemUnstable   = "unstable"
	problemObject     = "object"
)

var errTooLarge = errors.New("file exceeds the size limit")

// SourceObjects stores the bytes of each revision. Put must never replace an
// object, and OpenVerified must check the content of the one it returns.
type SourceObjects interface {
	Put(r io.Reader) (string, error)
	OpenVerified(id string) (body io.ReadCloser, size int64, err error)
}

// Source records revisions of the files in one folder for one destination.
type Source struct {
	state   *state
	objects SourceObjects
	log     *slog.Logger
	wait    func(context.Context, time.Duration)
	now     func() time.Time
	full    bool // The next scan reads every file. Only Run uses it.

	mu        sync.Mutex
	last      scanSummary
	completed time.Time // Start of the last scan that finished.
}

// OpenSource binds the folder at path to <data>/folder.db. Receipts count only
// for the destination dest, so a new one starts without any. Without a dest,
// none count. Start Run once and wait for it before calling Close.
func OpenSource(ctx context.Context, data, path, dest string, objects SourceObjects, log *slog.Logger) (*Source, error) {
	s, err := OpenPairedSource(ctx, data, path, objects, log)
	if err != nil {
		return nil, err
	}
	if err := s.AcceptReceiptsFrom(ctx, dest); err != nil {
		s.Close()
		return nil, fmt.Errorf("set folder destination: %w", err)
	}
	return s, nil
}

// OpenPairedSource is like OpenSource, but keeps the recorded sender of the
// receipts. Call AcceptReceiptsFrom before anyone can send one.
func OpenPairedSource(ctx context.Context, data, path string, objects SourceObjects, log *slog.Logger) (*Source, error) {
	s, err := openState(ctx, data, path, RoleSource)
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	return &Source{state: s, objects: objects, log: log, wait: wait, now: time.Now, full: true}, nil
}

// Close closes the database.
func (s *Source) Close() error { return s.state.close() }

func wait(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// Run scans the folder until ctx is canceled. The wait starts after each scan.
func (s *Source) Run(ctx context.Context) {
	for ctx.Err() == nil {
		start := s.now()
		r := s.scan(ctx)
		s.finish(start, r)
		s.log.Info("folder_scan", "outcome", r.outcome, "duration_ms", s.now().Sub(start).Milliseconds(),
			"files", r.files, "recorded", r.recorded, "not_synced", r.problems, "ignored", r.ignored,
			"unsupported", r.unsupported, "symlinks", r.symlinks, "special", r.special,
			"unreadable_dirs", r.unreadableDirs, "first_error", r.first)
		if ctx.Err() == nil {
			s.wait(ctx, interval)
		}
	}
}

func (s *Source) finish(start time.Time, r scanSummary) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !r.finished() {
		s.last.outcome, s.last.first = r.outcome, r.first
		return
	}
	s.last, s.completed = r, start
}

type scanSummary struct {
	outcome, first                          string
	files, recorded, problems               int
	ignored, unsupported, symlinks, special int
	unreadableDirs                          int
}

func (r scanSummary) finished() bool { return r.outcome == "complete" || r.outcome == "partial" }

func (r *scanSummary) record(class string) {
	if r.first == "none" {
		r.first = class
	}
	r.outcome = "partial"
}

// scan holds the state of one pass over the folder.
type scan struct {
	*Source
	root     *os.Root
	result   scanSummary
	selected []observation
}

type observation struct {
	path string
	info fs.FileInfo
}

func (s *Source) scan(ctx context.Context) scanSummary {
	c := &scan{Source: s, result: scanSummary{outcome: "complete", first: "none"}}
	err := c.run(ctx)
	switch {
	case err == nil:
		s.full = false
		return c.result
	case ctx.Err() != nil:
		c.result.record("canceled")
		c.result.outcome = "interrupted"
	default:
		class := "database"
		if errors.Is(err, errFolder) {
			class = "folder"
		}
		c.result.record(class)
		c.result.outcome = "failed"
	}
	return c.result
}

// errFolder means that the folder itself is missing, unreadable or not the
// bound one, so the scan must not conclude that files disappeared.
var errFolder = errors.New("folder unavailable")

func (c *scan) run(ctx context.Context) error {
	root, err := c.state.openRoot()
	if err != nil {
		return fmt.Errorf("%w: %w", errFolder, err)
	}
	defer root.Close()
	c.root = root
	if err := c.resetSeen(ctx); err != nil {
		return err
	}
	if err := c.walk(ctx, root, ""); err != nil {
		return err
	}
	if len(c.selected) > 0 {
		c.wait(ctx, settleDelay)
	}
	for _, o := range c.selected {
		if err := c.capture(ctx, o); err != nil {
			return err
		}
	}
	return c.unlistMissing(ctx)
}

// walk visits the entries of dir, whose path is prefix without its final
// slash. It returns only errors that must stop the scan.
func (c *scan) walk(ctx context.Context, dir *os.Root, prefix string) error {
	names, err := readNames(dir)
	if err != nil {
		if prefix == "" {
			return fmt.Errorf("%w: %w", errFolder, err)
		}
		return c.unreadableDir(ctx, prefix)
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := path.Join(prefix, name)
		switch {
		case p == stateDir:
			continue
		case ignoredName(name):
			c.result.ignored++
			continue
		case !ValidPath(p):
			c.result.unsupported++
			c.result.record("unsupported")
			continue
		}
		info, err := dir.Lstat(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			err = c.problem(ctx, p, problemUnreadable)
		case info.Mode().IsRegular():
			err = c.inspect(ctx, dir, p, info)
		case info.IsDir():
			err = c.descend(ctx, dir, p, name)
		case info.Mode()&fs.ModeSymlink != 0:
			c.result.symlinks++
		default:
			c.result.special++
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func readNames(dir *os.Root) ([]string, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

func (c *scan) descend(ctx context.Context, parent *os.Root, p, name string) error {
	dir, err := openChild(parent, name)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, errNotDirectory):
		return nil // It changed since Lstat. The next scan sees what it became.
	case err != nil:
		return c.unreadableDir(ctx, p)
	}
	defer dir.Close()
	return c.walk(ctx, dir, p)
}

// unreadableDir keeps the files below p listed, because their absence from the
// walk proves nothing.
func (c *scan) unreadableDir(ctx context.Context, p string) error {
	c.result.unreadableDirs++
	c.result.record("unreadable")
	low, high := p+"/", p+"0" // '0' follows '/' in ASCII.
	if err := c.state.queries.SetUnreadableBetween(ctx, folderdb.SetUnreadableBetweenParams{Low: low, High: high}); err != nil {
		return err
	}
	return c.exec(ctx, `INSERT OR IGNORE INTO temp.seen SELECT path FROM source_files WHERE path > ? AND path < ?`, low, high)
}

// inspect selects a file whose content may differ from its last revision.
func (c *scan) inspect(ctx context.Context, dir *os.Root, p string, info fs.FileInfo) error {
	c.result.files++
	if info.Size() > MaxFileSize {
		return c.problem(ctx, p, problemTooLarge)
	}
	if err := c.see(ctx, p); err != nil {
		return err
	}
	row, err := c.state.queries.GetSourceFile(ctx, p)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	unchanged := err == nil && row.Listed && row.Problem == "" &&
		row.Size == info.Size() && row.MtimeNs == info.ModTime().UnixNano()
	if unchanged && (!c.full || c.stored(ctx, dir, info.Name(), row.ObjectID)) {
		return nil
	}
	c.selected = append(c.selected, observation{p, info})
	return nil
}

// stored reports whether the file and the object both still hold id.
func (c *scan) stored(ctx context.Context, dir *os.Root, name, id string) bool {
	f, _, err := openRegular(dir, name)
	if err != nil {
		return false
	}
	defer f.Close()
	if got, err := digest(&reader{ctx: ctx, r: f, left: MaxFileSize}); err != nil || got != id {
		return false
	}
	object, _, err := c.objects.OpenVerified(id)
	if err != nil {
		return false
	}
	return object.Close() == nil
}

// capture stores a stable file and records a revision if its content changed.
func (c *scan) capture(ctx context.Context, o observation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := openDir(c.root, path.Dir(o.path))
	if err != nil {
		return c.openFailed(ctx, o.path, err)
	}
	defer dir.Close()
	f, info, err := openRegular(dir, path.Base(o.path))
	if err != nil {
		return c.openFailed(ctx, o.path, err)
	}
	defer f.Close()
	if !sameVersion(o.info, info) {
		return c.problem(ctx, o.path, problemUnstable)
	}

	r := &reader{ctx: ctx, r: f, left: MaxFileSize}
	id, err := c.objects.Put(r)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(r.err, errTooLarge):
		return c.problem(ctx, o.path, problemTooLarge)
	case r.err != nil:
		return c.problem(ctx, o.path, problemUnreadable)
	case err != nil:
		return c.problem(ctx, o.path, problemObject)
	}
	// Check the open file and the name, which an editor may have replaced.
	after, err := f.Stat()
	if err != nil {
		return c.problem(ctx, o.path, problemUnreadable)
	}
	named, err := dir.Lstat(path.Base(o.path))
	if err != nil || !sameVersion(info, after) || !sameVersion(info, named) || MaxFileSize-r.left != info.Size() {
		return c.problem(ctx, o.path, problemUnstable)
	}
	return c.save(ctx, o.path, id, info)
}

// openFailed handles a selected file that can no longer be opened.
func (c *scan) openFailed(ctx context.Context, p string, err error) error {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNotDirectory) || errors.Is(err, errNotRegular) {
		return c.exec(ctx, `DELETE FROM temp.seen WHERE path = ?`, p)
	}
	return c.problem(ctx, p, problemUnreadable)
}

func sameVersion(a, b fs.FileInfo) bool {
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

func (c *scan) save(ctx context.Context, p, id string, info fs.FileInfo) error {
	tx, err := c.state.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := c.state.queries.WithTx(tx)
	row, err := q.GetSourceFile(ctx, p)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	revision := row.Revision
	if row.ObjectID != id {
		revision++
		if err := q.AddSourceRevision(ctx, folderdb.AddSourceRevisionParams{Path: p, Revision: revision, ObjectID: id}); err != nil {
			return err
		}
	}
	if err := q.SaveSourceFile(ctx, folderdb.SaveSourceFileParams{
		Path: p, Revision: revision, ObjectID: id, Size: info.Size(), MtimeNs: info.ModTime().UnixNano(),
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c.result.recorded += int(revision - row.Revision)
	return nil
}

// problem keeps the last revision listed and makes the next scan retry p.
func (c *scan) problem(ctx context.Context, p, problem string) error {
	c.result.problems++
	c.result.record(problem)
	if err := c.see(ctx, p); err != nil {
		return err
	}
	return c.state.queries.SetSourceProblem(ctx, folderdb.SetSourceProblemParams{Path: p, Problem: problem})
}

// The paths of one scan go to a temporary table, so memory does not grow with
// the folder. sqlc sees only the migrations, which leaves these queries here.

func (c *scan) resetSeen(ctx context.Context) error {
	if err := c.exec(ctx, `CREATE TEMP TABLE IF NOT EXISTS seen (path TEXT PRIMARY KEY COLLATE BINARY) WITHOUT ROWID`); err != nil {
		return err
	}
	return c.exec(ctx, `DELETE FROM temp.seen`)
}

func (c *scan) see(ctx context.Context, p string) error {
	return c.exec(ctx, `INSERT OR IGNORE INTO temp.seen VALUES (?)`, p)
}

func (c *scan) unlistMissing(ctx context.Context) error {
	return c.exec(ctx, `UPDATE source_files SET listed = 0
		WHERE listed = 1 AND path NOT IN (SELECT path FROM temp.seen)`)
}

func (c *scan) exec(ctx context.Context, query string, args ...any) error {
	_, err := c.state.db.ExecContext(ctx, query, args...)
	return err
}

// reader stops at a size limit or on cancellation. It keeps its error so that
// the caller can tell a failed read from a failed write.
type reader struct {
	ctx  context.Context
	r    io.Reader
	left int64
	err  error
}

func (r *reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		r.err = err
		return 0, err
	}
	// Read one byte more than allowed to notice a file that is too large.
	if int64(len(p)) > r.left+1 {
		p = p[:r.left+1]
	}
	n, err := r.r.Read(p)
	r.left -= int64(n)
	if r.left < 0 {
		n, err = 0, errTooLarge
	}
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

func digest(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
