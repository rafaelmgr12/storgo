package folder

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"

	"github.com/rafaelmgr12/storgo/internal/folder/folderdb"
)

const (
	stagingDir = stateDir + "/staging"
	// maxCompares bounds the work on a file that keeps changing.
	maxCompares = 3
)

var (
	errObject    = errors.New("object does not match its entry")
	errNameTaken = errors.New("name already in use")
	errBusy      = errors.New("destination keeps changing")
	errLongName  = errors.New("name too long")
)

func reasonOf(err error) string {
	is := func(targets ...error) bool {
		for _, target := range targets {
			if errors.Is(err, target) {
				return true
			}
		}
		return false
	}
	switch {
	case is(errObject):
		return reasonObject
	case is(errNameTaken):
		return reasonNameTaken
	case is(errBusy):
		return reasonBusy
	case is(errSwapUnsupported, syscall.EXDEV):
		return reasonNoSwap
	case is(syscall.ENOSPC, syscall.EDQUOT):
		return reasonDiskFull
	case is(syscall.EACCES, syscall.EPERM, syscall.EROFS):
		return reasonPermission
	case is(errNotDirectory, errNotRegular, errLongName, syscall.ENOTDIR, syscall.EISDIR,
		syscall.ENAMETOOLONG, syscall.ELOOP, syscall.EILSEQ):
		return reasonPath
	default:
		return reasonIO
	}
}

// save writes e, whose object is already stored, and commits the result.
// delivered is the object that B last wrote to this path, or empty. An error
// means that the cycle must stop.
func (d *Dest) save(ctx context.Context, root *os.Root, e Entry, delivered string) (result, error) {
	staged, err := d.stage(ctx, root, e)
	if ctx.Err() != nil {
		return result{}, ctx.Err()
	}
	if err == nil {
		if err = makeDirs(root, path.Dir(e.Path)); err != nil {
			err = errors.Join(err, root.Remove(staged))
		}
	}
	if err != nil {
		r := blocked(err)
		return r, d.commit(ctx, e, r)
	}
	d.step("staged")

	// Finish what follows even if the node is closing. It is short, because
	// all the bytes are already on this disk.
	ctx = context.WithoutCancel(ctx)
	if err := d.state.queries.SetPending(ctx, folderdb.SetPendingParams{
		Path: e.Path, Revision: e.Revision, ObjectID: e.ObjectID,
		PreviousID: delivered, StagedName: path.Base(staged),
	}); err != nil {
		return result{}, err
	}
	d.step("pending")

	r := d.place(root, e, staged)
	return r, d.settle(ctx, root, e, r, staged)
}

// settle makes the change durable, commits it and removes the staged file.
func (d *Dest) settle(ctx context.Context, root *os.Root, e Entry, r result, staged string) error {
	if final(r.outcome) {
		if err := errors.Join(syncPath(root, path.Dir(e.Path)), syncPath(root, stagingDir)); err != nil {
			r = blocked(err)
		}
	}
	if err := d.commit(ctx, e, r); err != nil {
		return err
	}
	d.step("committed")
	_ = root.Remove(staged)
	d.step("removed")
	return nil
}

func syncPath(root *os.Root, dir string) error {
	opened, err := openDir(root, dir)
	if err != nil {
		return err
	}
	defer opened.Close()
	return syncDir(opened)
}

// makeDirs creates the missing directories of dir and refuses symlinks.
func makeDirs(root *os.Root, dir string) error {
	current, err := root.OpenRoot(".")
	if err != nil {
		return err
	}
	defer func() { current.Close() }()
	if dir == "." {
		return nil
	}
	for name := range strings.SplitSeq(dir, "/") {
		next, err := openChild(current, name)
		if errors.Is(err, fs.ErrNotExist) {
			if err := current.Mkdir(name, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
			if err := syncDir(current); err != nil {
				return err
			}
			next, err = openChild(current, name)
		}
		if err != nil {
			return err
		}
		current.Close()
		current = next
	}
	return nil
}

// stage copies the object of e into the staging directory, verifies it during
// the copy and syncs it. It returns the path of the copy below root.
func (d *Dest) stage(ctx context.Context, root *os.Root, e Entry) (_ string, err error) {
	object, err := d.objects.Get(e.ObjectID)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errObject, err)
	}
	defer object.Close()
	if err := makeDirs(root, stagingDir); err != nil {
		return "", err
	}
	staged := stagingDir + "/" + newID()[:16]
	f, err := root.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, root.Remove(staged))
		}
	}()

	h := sha256.New()
	r := &reader{ctx: ctx, r: object, left: e.Size}
	_, err = io.Copy(io.MultiWriter(f, h), r)
	if r.err != nil {
		err = fmt.Errorf("%w: %w", errObject, r.err)
	} else if err == nil && (r.left != 0 || hex.EncodeToString(h.Sum(nil)) != e.ObjectID) {
		err = errObject
	}
	if err != nil {
		return "", errors.Join(err, f.Close())
	}
	return staged, errors.Join(f.Sync(), f.Close())
}

// inspect returns the digest of a regular file. The digest is empty
// for a file that is larger than any object.
func inspect(root *os.Root, p string) (id string, err error) {
	dir, err := openDir(root, path.Dir(p))
	if err != nil {
		return "", err
	}
	defer dir.Close()
	f, info, err := openRegular(dir, path.Base(p))
	if err != nil {
		return "", err
	}
	defer f.Close()
	if info.Size() <= MaxFileSize {
		id, err = digest(f)
	}
	return id, err
}

// place links the staged file to a free name. It accepts a destination that
// already has the new content and never replaces any other one.
func (d *Dest) place(root *os.Root, e Entry, staged string) result {
	for range maxCompares {
		id, err := inspect(root, e.Path)
		d.step("compared")
		switch {
		case errors.Is(err, fs.ErrNotExist):
			err = root.Link(staged, e.Path)
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			if err != nil {
				return blocked(err)
			}
			d.step("changed")
			return result{outcome: OutcomeSaved}
		case err != nil:
			return blocked(err)
		case id == e.ObjectID:
			// The user may have written these bytes without syncing them.
			if err := syncFile(root, e.Path); err != nil {
				return blocked(err)
			}
			return result{outcome: OutcomeSaved}
		default:
			return blocked(errNameTaken)
		}
	}
	return blocked(errBusy)
}

func syncFile(root *os.Root, p string) error {
	f, err := root.Open(p)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
