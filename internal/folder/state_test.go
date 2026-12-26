package folder

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rafaelmgr12/storgo/internal/sqlitedb"
	"github.com/rafaelmgr12/storgo/internal/store"
)

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

// bound opens the state once and closes it, returning the saved values.
func bound(t *testing.T, data string, root *os.Root, r role) *state {
	t.Helper()
	s, err := openState(t.Context(), data, root, r)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestStateKeepsBindingAcrossRestarts(t *testing.T) {
	data, root := t.TempDir(), openRoot(t, t.TempDir())
	first := bound(t, data, root, roleSource)
	if !store.ValidObjectID(first.rootID) || !store.ValidObjectID(first.folderID) || first.rootID == first.folderID {
		t.Fatalf("root ID %q and folder ID %q must be distinct 32-byte IDs", first.rootID, first.folderID)
	}
	again := bound(t, data, root, roleSource)
	if again.rootID != first.rootID || again.folderID != first.folderID {
		t.Errorf("reopened IDs = %s, %s, want %s, %s", again.rootID, again.folderID, first.rootID, first.folderID)
	}
	if _, err := openState(t.Context(), data, root, roleDest); err == nil {
		t.Error("opened a source database as a destination")
	}
}

func TestDestinationStartsWithoutFolderID(t *testing.T) {
	s := bound(t, t.TempDir(), openRoot(t, t.TempDir()), roleDest)
	if s.folderID != "" {
		t.Errorf("folder ID = %q, want none before the first page", s.folderID)
	}
}

func TestLostStateStartsNewHistoryInSameFolder(t *testing.T) {
	root := openRoot(t, t.TempDir())
	first := bound(t, t.TempDir(), root, roleSource)
	second := bound(t, t.TempDir(), root, roleSource)
	if second.rootID != first.rootID {
		t.Errorf("root ID = %s, want the existing %s", second.rootID, first.rootID)
	}
	if second.folderID == first.folderID {
		t.Error("a new database reused the old folder ID")
	}
}

func TestCheckRootDetectsAnotherFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "docs")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s := bound(t, t.TempDir(), openRoot(t, dir), roleDest)

	moved := dir + "-moved"
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	root := openRoot(t, moved)
	if err := s.checkRoot(root); err != nil {
		t.Errorf("checkRoot after moving the folder = %v, want nil", err)
	}
	if err := s.checkRoot(openRoot(t, t.TempDir())); !errors.Is(err, errNotBound) {
		t.Errorf("checkRoot of an empty folder = %v, want %v", err, errNotBound)
	}
	for _, content := range []string{newID() + "\n", "damaged"} {
		write(t, root, rootIDFile, content)
		if err := s.checkRoot(root); !errors.Is(err, errNotBound) {
			t.Errorf("checkRoot with ID %q = %v, want %v", content, err, errNotBound)
		}
	}
}

func TestBindRejectsLinkedStateDirectory(t *testing.T) {
	root := openRoot(t, t.TempDir())
	if err := root.Mkdir("other", 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("other", stateDir); err != nil {
		t.Fatal(err)
	}
	if _, err := openState(t.Context(), t.TempDir(), root, roleDest); err == nil {
		t.Error("bound a folder through a symlink")
	}
	if entries, err := os.ReadDir(filepath.Join(root.Name(), "other")); err != nil || len(entries) != 0 {
		t.Errorf("linked directory = %v, %v, want it empty", entries, err)
	}
}

func TestOpenStatePreservesUnusableDatabase(t *testing.T) {
	data, root := t.TempDir(), openRoot(t, t.TempDir())
	path := filepath.Join(data, "folder.db")
	bound(t, data, root, roleSource)
	db, err := sqlitedb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version=99"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	newer, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"newer schema": newer, "damaged": []byte("not a database")} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(path, content, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := openState(t.Context(), data, root, roleSource); err == nil {
				t.Error("opened an unusable database")
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, content) {
				t.Errorf("database changed after a failed open: %v", err)
			}
		})
	}
}
