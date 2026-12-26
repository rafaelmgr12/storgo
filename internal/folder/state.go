package folder

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
	"github.com/rafaelmgr12/storgo/internal/sqlitedb"
	"github.com/rafaelmgr12/storgo/internal/store"
)

//go:embed migrations/*.sql
var migrations embed.FS

const rootIDFile = stateDir + "/id"

// errNotBound means that a folder does not carry the root ID it was bound to.
// The disk may be unmounted, leaving an empty directory in its place.
var errNotBound = errors.New("folder does not match its saved root ID")

type role string

const (
	roleSource role = "source"
	roleDest   role = "dest"
)

// state is the folder.db of one node. It records which folder the node syncs.
type state struct {
	db      *sql.DB
	queries *folderdb.Queries
	rootID  string
	// folderID identifies the revision history of a source. A destination
	// leaves it empty until it reads the first page.
	folderID string
}

// openState opens folder.db in dataDir. The first call binds it to root for
// one role. Later calls do not read root, so check it before each use.
func openState(ctx context.Context, dataDir string, root *os.Root, r role) (*state, error) {
	db, err := sqlitedb.Open(filepath.Join(dataDir, "folder.db"))
	if err != nil {
		return nil, fmt.Errorf("open folder state: %w", err)
	}
	s := &state{db: db, queries: folderdb.New(db)}
	if err := s.load(ctx, root, r); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return s, nil
}

func (s *state) close() error { return s.db.Close() }

func (s *state) load(ctx context.Context, root *os.Root, r role) error {
	if err := sqlitedb.Migrate(ctx, s.db, migrations); err != nil {
		return fmt.Errorf("folder schema: %w", err)
	}
	b, err := s.queries.GetBinding(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return s.bind(ctx, root, r)
	}
	if err != nil {
		return fmt.Errorf("read folder binding: %w", err)
	}
	if b.Role != string(r) {
		return fmt.Errorf("folder.db belongs to the %s role, not %s", b.Role, r)
	}
	s.rootID, s.folderID = b.RootID, b.FolderID
	return nil
}

// bind adopts an existing root ID, which is left when folder.db is lost or
// when a previous bind stopped before saving its row.
func (s *state) bind(ctx context.Context, root *os.Root, r role) error {
	rootID, err := readRootID(root)
	if errors.Is(err, fs.ErrNotExist) {
		rootID, err = createRootID(root)
	}
	if err != nil {
		return fmt.Errorf("bind folder: %w", err)
	}
	var folderID string
	if r == roleSource {
		folderID = newID()
	}
	if err := s.queries.Bind(ctx, folderdb.BindParams{Role: string(r), RootID: rootID, FolderID: folderID}); err != nil {
		return fmt.Errorf("save folder binding: %w", err)
	}
	s.rootID, s.folderID = rootID, folderID
	return nil
}

// checkRoot returns errNotBound unless root is the folder bound to s.
func (s *state) checkRoot(root *os.Root) error {
	id, err := readRootID(root)
	if err != nil {
		return fmt.Errorf("%w: %w", errNotBound, err)
	}
	if id != s.rootID {
		return errNotBound
	}
	return nil
}

func newID() string {
	var b [32]byte
	// Read never returns an error. It ends the program if the system fails.
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func readRootID(root *os.Root) (string, error) {
	dir, err := root.Lstat(stateDir)
	if err != nil {
		return "", err
	}
	// Check this first. A missing ID would otherwise be created through a link.
	if !dir.IsDir() {
		return "", fmt.Errorf("%s is not a directory", stateDir)
	}
	file, err := root.Lstat(rootIDFile)
	if err != nil {
		return "", err
	}
	if !file.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", rootIDFile)
	}
	f, err := root.Open(rootIDFile)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 66))
	if err != nil {
		return "", err
	}
	id := strings.TrimSuffix(string(b), "\n")
	if !store.ValidObjectID(id) {
		return "", fmt.Errorf("invalid root ID in %s", rootIDFile)
	}
	return id, nil
}

// createRootID publishes a complete file and never replaces an existing one.
func createRootID(root *os.Root) (id string, err error) {
	if err := root.Mkdir(stateDir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	id = newID()
	temp := rootIDFile + "-" + id[:8]
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, root.Remove(temp)) }()
	_, err = io.WriteString(f, id+"\n")
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return "", err
	}
	if err := root.Link(temp, rootIDFile); err != nil {
		return "", err
	}
	return id, errors.Join(syncDir(root, stateDir), syncDir(root, "."))
}

func syncDir(root *os.Root, name string) error {
	d, err := root.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
