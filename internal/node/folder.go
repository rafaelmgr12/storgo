package node

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rafaelmgr12/storgo/internal/folder"
	"github.com/rafaelmgr12/storgo/internal/node/pull"
	"github.com/rafaelmgr12/storgo/internal/store"
)

// folderSync owns the configured role of folder sync. At most one of source
// and dest is set.
type folderSync struct {
	source *folder.Source
	toID   string // The only node that may read source.
	dest   *folder.Dest
	cancel context.CancelFunc
	done   chan struct{}
}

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

// openFolder opens the database of the configured role, if any.
func (n *Node) openFolder(ctx context.Context, opts Options) error {
	var err error
	switch {
	case opts.SyncSource != "":
		n.folder.toID = opts.SyncToID
		n.folder.source, err = folder.OpenSource(ctx, n.root, opts.SyncSource, opts.SyncToID, n.store, opts.Logger)
	case opts.SyncDest != "":
		source := pull.Source{Addr: opts.SyncFrom, NodeID: opts.SyncFromID, Peer: n.transfers()}
		remote := pull.Folder(func(context.Context) (pull.Source, error) { return source, nil })
		n.folder.dest, err = folder.OpenDest(ctx, n.root, opts.SyncDest, n.store, remote, opts.Logger)
	}
	if err != nil {
		return fmt.Errorf("folder sync: %w", err)
	}
	return nil
}

// start runs the role in the only goroutine that scans or saves files.
func (f *folderSync) start(parent context.Context) {
	var run func(context.Context)
	switch {
	case f.source != nil:
		run = f.source.Run
	case f.dest != nil:
		run = f.dest.Run
	default:
		return
	}
	ctx, cancel := context.WithCancel(parent)
	f.cancel, f.done = cancel, make(chan struct{})
	go func() {
		defer close(f.done)
		run(ctx)
	}()
}

func (f *folderSync) stop() {
	if f.cancel != nil {
		f.cancel()
	}
}

// close waits for the role and closes its database. Call stop first, and close
// the peer listener so that no request still reads the database.
func (f *folderSync) close() error {
	if f.done != nil {
		<-f.done
	}
	switch {
	case f.source != nil:
		return f.source.Close()
	case f.dest != nil:
		return f.dest.Close()
	}
	return nil
}

// ErrNoFolder means that the requested role of folder sync is off.
var ErrNoFolder = errors.New("folder sync role not configured")

// SyncStatus reports the configured role and the files after one path.
func (n *Node) SyncStatus(ctx context.Context, after string) (folder.Status, error) {
	switch {
	case n.folder.source != nil:
		return n.folder.source.Status(ctx, after)
	case n.folder.dest != nil:
		return n.folder.dest.Status(ctx, after)
	}
	return folder.Status{}, ErrNoFolder
}

// ReceivesFolder reports whether this node has the destination role.
func (n *Node) ReceivesFolder() bool { return n.folder.dest != nil }

// AcceptFolder lets the destination continue after the source changed its
// folder ID to id.
func (n *Node) AcceptFolder(ctx context.Context, id string) error {
	if n.folder.dest == nil {
		return ErrNoFolder
	}
	return n.folder.dest.Accept(ctx, id)
}
