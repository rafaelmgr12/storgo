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

// Roles of a node in folder sync.
const (
	RoleSource = "source"
	RoleDest   = "dest"
)

// errBinding means that the folder is not the one recorded in folder.db. An
// unmounted disk looks like this, because its mount point is an empty folder.
var errBinding = errors.New("folder does not match its recorded ID")

// state is an open folder.db and the folder bound to it.
type state struct {
	db      *sql.DB
	queries *folderdb.Queries
	path    string
	rootID  string
}

// openState opens <data>/folder.db for one role. On first use it binds the
// database to the folder at path, adopting an ID that the folder already has.
func openState(ctx context.Context, data, path, role string) (*state, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	db, err := sqlitedb.Open(filepath.Join(data, "folder.db"))
	if err != nil {
		return nil, err
	}
	s := &state{db: db, queries: folderdb.New(db), path: path}
	if err := s.bind(ctx, role); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *state) close() error { return s.db.Close() }

func (s *state) bind(ctx context.Context, role string) error {
	if err := sqlitedb.Migrate(ctx, s.db, migrations); err != nil {
		return fmt.Errorf("folder schema: %w", err)
	}
	b, err := s.queries.GetBinding(ctx)
	if err == nil {
		if b.Role != role {
			return fmt.Errorf("folder.db belongs to the %s role", b.Role)
		}
		// Each scan or cycle compares the ID in the folder, which may be on a
		// disk that is not mounted yet.
		s.rootID = b.RootID
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read folder binding: %w", err)
	}

	if s.rootID, err = adoptRootID(s.path); err != nil {
		return fmt.Errorf("bind folder: %w", err)
	}
	folderID := ""
	if role == RoleSource {
		folderID = newID()
	}
	return s.queries.CreateBinding(ctx, folderdb.CreateBindingParams{
		Role: role, RootID: s.rootID, FolderID: folderID,
	})
}

// acceptReceiptsFrom forgets the receipts of any other destination than dest.
// They say nothing about the files on dest. An empty dest forgets them all,
// including those from before the database recorded their sender.
func (s *state) acceptReceiptsFrom(ctx context.Context, dest string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.queries.WithTx(tx)
	b, err := q.GetBinding(ctx)
	if err != nil || dest != "" && b.ReceiptsFrom == dest {
		return err
	}
	if err := q.ForgetReceipts(ctx); err != nil {
		return err
	}
	if err := q.SetReceiptsFrom(ctx, dest); err != nil {
		return err
	}
	return tx.Commit()
}

// openRoot opens the folder after checking that it is still the bound one.
func (s *state) openRoot() (*os.Root, error) {
	root, err := os.OpenRoot(s.path)
	if err != nil {
		return nil, err
	}
	id, err := readRootID(root)
	if err != nil {
		err = fmt.Errorf("%w: %w", errBinding, err)
	} else if id != s.rootID {
		err = errBinding
	}
	if err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}

// newID returns 32 random bytes in hexadecimal.
func newID() string {
	var b [32]byte
	_, _ = rand.Read(b[:]) // It never fails since Go 1.24.
	return hex.EncodeToString(b[:])
}

func readRootID(root *os.Root) (string, error) {
	dir, err := openChild(root, stateDir)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	f, _, err := openRegular(dir, "id")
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
		return "", errors.New("invalid folder ID file")
	}
	return id, nil
}

// adoptRootID returns the ID in the folder and creates one if it has none.
func adoptRootID(path string) (string, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	id, err := readRootID(root)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return id, err
	}

	if err := root.Mkdir(stateDir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	dir, err := openChild(root, stateDir)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	id = newID()
	temp := "id-" + id
	if err := writeSynced(dir, temp, id+"\n"); err != nil {
		return "", errors.Join(err, dir.Remove(temp))
	}
	// A source folder can be on a filesystem without hard links.
	if err := dir.Rename(temp, "id"); err != nil {
		return "", errors.Join(err, dir.Remove(temp))
	}
	return id, errors.Join(syncDir(dir), syncDir(root))
}

func writeSynced(dir *os.Root, name, content string) error {
	f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, content)
	return errors.Join(err, f.Sync(), f.Close())
}
