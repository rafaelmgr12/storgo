package folder

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openTestState(t *testing.T, data, path, role string) *state {
	t.Helper()
	s, err := openState(t.Context(), data, path, role)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.close() })
	return s
}

func checkRoot(s *state) error {
	root, err := s.openRoot()
	if err != nil {
		return err
	}
	return root.Close()
}

func TestStateKeepsItsBindingAndRejectsTheOtherRole(t *testing.T) {
	data, path := t.TempDir(), t.TempDir()
	first := openTestState(t, data, path, RoleSource)
	before, err := first.queries.GetBinding(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := first.close(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(data, "folder.db")); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("folder.db mode = %v, %v, want 0600", info, err)
	}

	if _, err := openState(t.Context(), data, path, RoleDest); err == nil {
		t.Error("opened a source database for the destination role")
	}
	after, err := openTestState(t, data, path, RoleSource).queries.GetBinding(t.Context())
	if err != nil || after != before {
		t.Errorf("binding after reopening = %+v, %v, want %+v", after, err, before)
	}
}

func TestStateRejectsForeignDatabaseWithoutReplacingIt(t *testing.T) {
	t.Run("unreadable", func(t *testing.T) {
		data := t.TempDir()
		file := filepath.Join(data, "folder.db")
		content := strings.Repeat("not a database ", 100)
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := openState(t.Context(), data, t.TempDir(), RoleSource); err == nil {
			t.Error("opened a file that is not a database")
		}
		if got, err := os.ReadFile(file); err != nil || string(got) != content {
			t.Errorf("the rejected file changed (%v)", err)
		}
	})
	t.Run("newer schema", func(t *testing.T) {
		data, path := t.TempDir(), t.TempDir()
		s := openTestState(t, data, path, RoleSource)
		if _, err := s.db.Exec("PRAGMA user_version=99"); err != nil {
			t.Fatal(err)
		}
		s.close()
		if _, err := openState(t.Context(), data, path, RoleSource); err == nil {
			t.Error("opened a newer schema")
		}
	})
}

func TestStateDetectsAnotherFolder(t *testing.T) {
	tests := []struct {
		name   string
		change func(t *testing.T, path string)
		want   error
	}{
		{"unchanged", func(*testing.T, string) {}, nil},
		{"missing ID", func(t *testing.T, path string) {
			if err := os.Remove(filepath.Join(path, stateDir, "id")); err != nil {
				t.Fatal(err)
			}
		}, errBinding},
		{"other ID", func(t *testing.T, path string) {
			if err := os.WriteFile(filepath.Join(path, stateDir, "id"), []byte(newID()+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}, errBinding},
		{"linked state directory", func(t *testing.T, path string) {
			if err := os.Rename(filepath.Join(path, stateDir), filepath.Join(path, "moved")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("moved", filepath.Join(path, stateDir)); err != nil {
				t.Fatal(err)
			}
		}, errBinding},
		{"missing folder", func(t *testing.T, path string) {
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
		}, os.ErrNotExist},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := t.TempDir()
			s := openTestState(t, t.TempDir(), path, RoleDest)
			tt.change(t, path)
			if err := checkRoot(s); !errors.Is(err, tt.want) {
				t.Errorf("openRoot error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestStateFollowsMovedFolder(t *testing.T) {
	data, parent := t.TempDir(), t.TempDir()
	before, after := filepath.Join(parent, "before"), filepath.Join(parent, "after")
	if err := os.Mkdir(before, 0700); err != nil {
		t.Fatal(err)
	}
	openTestState(t, data, before, RoleSource).close()
	if err := os.Rename(before, after); err != nil {
		t.Fatal(err)
	}
	if err := checkRoot(openTestState(t, data, after, RoleSource)); err != nil {
		t.Errorf("openRoot after moving the folder = %v, want nil", err)
	}
}

func TestLostDatabaseKeepsRootIDWithNewFolderID(t *testing.T) {
	data, path := t.TempDir(), t.TempDir()
	first := openTestState(t, data, path, RoleSource)
	before, err := first.queries.GetBinding(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first.close()
	if err := os.Remove(filepath.Join(data, "folder.db")); err != nil {
		t.Fatal(err)
	}
	after, err := openTestState(t, data, path, RoleSource).queries.GetBinding(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if after.RootID != before.RootID {
		t.Errorf("root ID = %s, want the existing %s", after.RootID, before.RootID)
	}
	if after.FolderID == before.FolderID || after.FolderID == "" {
		t.Errorf("folder ID = %q, want a new one", after.FolderID)
	}
}
