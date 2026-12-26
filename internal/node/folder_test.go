package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func identity(t *testing.T, root string) string {
	t.Helper()
	id, err := LoadIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestFolderSyncOptions(t *testing.T) {
	parent := t.TempDir()
	root, folder := filepath.Join(parent, "data"), filepath.Join(parent, "sync")
	for _, dir := range []string{root, folder, filepath.Join(root, "inner")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	file, link := filepath.Join(parent, "file"), filepath.Join(parent, "link")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "inner"), link); err != nil {
		t.Fatal(err)
	}
	local, peer := identity(t, root), strings.Repeat("a", 64)

	source := Options{SyncSource: folder, SyncToID: peer}
	dest := Options{SyncDest: folder, SyncFrom: "127.0.0.1:1", SyncFromID: peer}
	for name, opts := range map[string]Options{
		"source without destination ID": {SyncSource: folder},
		"destination ID without source": {SyncToID: peer},
		"malformed destination ID":      {SyncSource: folder, SyncToID: "abc"},
		"local destination ID":          {SyncSource: folder, SyncToID: local},
		"destination without source":    {SyncDest: folder},
		"destination without address":   {SyncDest: folder, SyncFromID: peer},
		"destination without source ID": {SyncDest: folder, SyncFrom: "127.0.0.1:1"},
		"source address without folder": {SyncFrom: "127.0.0.1:1", SyncFromID: peer},
		"invalid source address":        {SyncDest: folder, SyncFrom: "127.0.0.1", SyncFromID: peer},
		"local source ID":               {SyncDest: folder, SyncFrom: "127.0.0.1:1", SyncFromID: local},
		"both roles": {SyncSource: folder, SyncToID: peer,
			SyncDest: folder, SyncFrom: "127.0.0.1:1", SyncFromID: peer},
		"missing folder":           {SyncSource: filepath.Join(parent, "none"), SyncToID: peer},
		"file as folder":           {SyncSource: file, SyncToID: peer},
		"data directory":           {SyncSource: root, SyncToID: peer},
		"folder contains the data": {SyncSource: parent, SyncToID: peer},
		"folder inside the data":   {SyncSource: filepath.Join(root, "inner"), SyncToID: peer},
		"link into the data":       {SyncSource: link, SyncToID: peer},
	} {
		t.Run(name, func(t *testing.T) {
			if err := opts.validateSync(root, local); err == nil {
				t.Errorf("accepted %+v", opts)
			}
		})
	}
	for name, opts := range map[string]Options{"off": {}, "source": source, "destination": dest} {
		if err := opts.validateSync(root, local); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := NewWithOptions(t.Context(), root, "127.0.0.1:0", Options{SyncToID: peer}); err == nil {
		t.Error("started with an incomplete role")
	}
}
