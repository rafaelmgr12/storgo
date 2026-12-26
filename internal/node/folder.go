package node

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rafaelmgr12/storgo/internal/node/pull"
	"github.com/rafaelmgr12/storgo/internal/store"
)

// validateSync accepts no role or one complete role whose folder exists and
// does not overlap the data directory at root.
func (o Options) validateSync(root, local string) error {
	source := o.SyncSource != "" || o.SyncToID != ""
	dest := o.SyncDest != "" || o.SyncFrom != "" || o.SyncFromID != ""
	path := o.SyncSource
	switch {
	case !source && !dest:
		return nil
	case source && dest:
		return errors.New("folder sync accepts either sync_source or sync_dest on one node")
	case source:
		if path == "" || !store.ValidObjectID(o.SyncToID) {
			return errors.New("sync_source requires a folder and sync_to_id a 64-character lowercase hex node ID")
		}
		if o.SyncToID == local {
			return errors.New("sync_to_id is the local node")
		}
	default:
		path = o.SyncDest
		if path == "" || o.SyncFrom == "" {
			return errors.New("sync_dest requires a folder, sync_from and sync_from_id")
		}
		if err := pull.Validate(o.SyncFrom, o.SyncFromID, local); err != nil {
			return fmt.Errorf("sync_from and sync_from_id: %w", err)
		}
	}
	return separateDirs(path, root)
}

// separateDirs rejects a missing folder and one that contains data or is
// inside it. It compares files instead of names, which can differ in case.
func separateDirs(path, data string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("sync folder: %w", err)
	}
	if !info.IsDir() {
		return errors.New("sync folder is not a directory")
	}
	for _, pair := range [][2]string{{path, data}, {data, path}} {
		inside, err := isInside(pair[0], pair[1])
		if err != nil {
			return fmt.Errorf("sync folder: %w", err)
		}
		if inside {
			return errors.New("the sync folder and the data directory must not contain one another")
		}
	}
	return nil
}

// isInside reports whether child is parent or below it, after resolving symlinks.
func isInside(child, parent string) (bool, error) {
	want, err := os.Stat(parent)
	if err != nil {
		return false, err
	}
	if child, err = filepath.EvalSymlinks(child); err != nil {
		return false, err
	}
	if child, err = filepath.Abs(child); err != nil {
		return false, err
	}
	for {
		info, err := os.Stat(child)
		if err != nil {
			return false, err
		}
		if os.SameFile(info, want) {
			return true, nil
		}
		next := filepath.Dir(child)
		if next == child {
			return false, nil
		}
		child = next
	}
}
