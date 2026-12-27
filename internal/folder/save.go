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
	// partSuffix marks a copy that is still being written. Only B creates such
	// files, so recovery can delete them without looking inside.
	partSuffix = ".part"
)

var (
	errNameTaken = errors.New("name already in use")
	errBusy      = errors.New("destination keeps changing")
	errLongName  = errors.New("name too long")
	// errStagedEdit means that staging holds the only copy of a local edit.
	// Nothing may remove it, so the role stops until an operator intervenes.
	errStagedEdit = errors.New("local edit left in staging")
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
	case is(ErrObject):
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
// means that the cycle must stop. Recovery then finishes or undoes the change.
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

	r, err := d.place(root, e, delivered, staged)
	if err != nil {
		return result{}, err
	}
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
	// Without a pending row, recovery deletes whatever this leaves behind.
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
		return "", fmt.Errorf("%w: %w", ErrObject, err)
	}
	defer object.Close()
	if err := makeDirs(root, stagingDir); err != nil {
		return "", err
	}
	staged := stagingDir + "/" + newID()[:16]
	part := staged + partSuffix
	f, err := root.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, root.Remove(part))
		}
	}()

	h := sha256.New()
	r := &reader{ctx: ctx, r: object, left: e.Size}
	_, err = io.Copy(io.MultiWriter(f, h), r)
	if r.err != nil {
		err = fmt.Errorf("%w: %w", ErrObject, r.err)
	} else if err == nil && (r.left != 0 || hex.EncodeToString(h.Sum(nil)) != e.ObjectID) {
		err = ErrObject
	}
	if err != nil {
		return "", errors.Join(err, f.Close())
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return "", err
	}
	return staged, root.Rename(part, staged)
}

// inspect returns the digest and mode of a regular file. The digest is empty
// for a file that is larger than any object.
func inspect(root *os.Root, p string) (id string, mode fs.FileMode, err error) {
	dir, err := openDir(root, path.Dir(p))
	if err != nil {
		return "", 0, err
	}
	defer dir.Close()
	f, info, err := openRegular(dir, path.Base(p))
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	if info.Size() <= MaxFileSize {
		id, err = digest(f)
	}
	return id, info.Mode().Perm(), err
}

// place compares the destination and applies the matching row of the table in
// the specification. Its error always wraps errStagedEdit.
func (d *Dest) place(root *os.Root, e Entry, delivered, staged string) (result, error) {
	for range maxCompares {
		id, mode, err := inspect(root, e.Path)
		d.step("compared")
		switch {
		case errors.Is(err, fs.ErrNotExist):
			err = root.Link(staged, e.Path)
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			if err != nil {
				return blocked(err), nil
			}
			d.step("changed")
			return result{outcome: OutcomeSaved}, nil
		case err != nil:
			return blocked(err), nil
		case id == e.ObjectID:
			// The user may have written these bytes without syncing them.
			if err := syncFile(root, e.Path); err != nil {
				return blocked(err), nil
			}
			return result{outcome: OutcomeSaved}, nil
		case id != "" && id == delivered:
			r, retry, err := d.replace(root, e, delivered, staged, mode)
			if retry {
				continue
			}
			return r, err
		default:
			return d.keepBoth(root, e, staged), nil
		}
	}
	return blocked(errBusy), nil
}

func syncFile(root *os.Root, p string) error {
	f, err := root.Open(p)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// keepBoth leaves the destination alone and writes the new revision beside it.
func (d *Dest) keepBoth(root *os.Root, e Entry, staged string) result {
	p, err := conflictPath(e)
	if err == nil {
		err = root.Link(staged, p)
	}
	if errors.Is(err, fs.ErrExist) {
		// A replay finds the copy that it made before.
		if id, _, inspectErr := inspect(root, p); inspectErr != nil || id != e.ObjectID {
			err = errNameTaken
		} else {
			err = syncFile(root, p)
		}
	}
	if err != nil {
		return blocked(err)
	}
	d.step("changed")
	return result{outcome: OutcomeConflict}
}

// replace swaps the staged file with a destination that held the previous
// delivery. A user can edit the file just before the swap, so check what came
// out. retry means that the destination disappeared and nothing changed.
func (d *Dest) replace(root *os.Root, e Entry, delivered, staged string, mode fs.FileMode) (r result, retry bool, err error) {
	// Refuse the swap if a local edit could not be saved afterwards.
	if _, err := localPath(e, e.ObjectID); err != nil {
		return blocked(err), false, nil
	}
	if err := errors.Join(root.Chmod(staged, mode), syncFile(root, staged)); err != nil {
		return blocked(err), false, nil
	}
	if err := swap(root, staged, e.Path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return result{}, true, nil
		}
		return blocked(err), false, nil
	}
	d.step("changed")

	id, err := digestStaged(root, staged)
	if errors.Is(err, errNotRegular) {
		r, err := d.undo(root, e, staged)
		return r, false, err
	}
	if err != nil {
		return result{}, false, fmt.Errorf("%w: %w", errStagedEdit, err)
	}
	if id == delivered || id == e.ObjectID {
		return result{outcome: OutcomeSaved}, false, nil
	}
	return result{outcome: OutcomeConflict}, false, d.keepEdit(root, e, staged, id)
}

// undo swaps back a directory or special file that took the destination name
// just before the swap.
func (d *Dest) undo(root *os.Root, e Entry, staged string) (result, error) {
	if err := swap(root, staged, e.Path); err != nil {
		return result{}, fmt.Errorf("%w: %w", errStagedEdit, err)
	}
	id, err := digestStaged(root, staged)
	if err != nil {
		return result{}, fmt.Errorf("%w: %w", errStagedEdit, err)
	}
	if id != e.ObjectID {
		if err := d.keepEdit(root, e, staged, id); err != nil {
			return result{}, err
		}
	}
	return blocked(errNotRegular), nil
}

// digestStaged hashes a staged file of any size.
func digestStaged(root *os.Root, staged string) (string, error) {
	dir, err := openDir(root, stagingDir)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	f, _, err := openRegular(dir, path.Base(staged))
	if err != nil {
		return "", err
	}
	defer f.Close()
	return digest(f)
}

// keepEdit saves a local edit that a swap moved to staging. The hard link also
// keeps later writes from a program that still has the file open.
func (d *Dest) keepEdit(root *os.Root, e Entry, staged, id string) error {
	p, err := localPath(e, id)
	if err == nil {
		err = root.Link(staged, p)
	}
	if errors.Is(err, fs.ErrExist) {
		if same, inspectErr := sameContent(root, p, staged, id); inspectErr == nil && same {
			err = nil
		}
	}
	if err == nil {
		err = errors.Join(syncFile(root, p), syncPath(root, path.Dir(p)))
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errStagedEdit, err)
	}
	return nil
}

func sameContent(root *os.Root, p, staged, id string) (bool, error) {
	if sameFile(root, p, staged) {
		return true, nil
	}
	got, _, err := inspect(root, p)
	return got == id, err
}

func sameFile(root *os.Root, a, b string) bool {
	infoA, errA := root.Lstat(a)
	infoB, errB := root.Lstat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// conflictPath names the copy of e that B writes beside a local edit.
func conflictPath(e Entry) (string, error) {
	return besidePath(e.Path, fmt.Sprintf("%sr%d", conflictMark, e.Revision))
}

// localPath names a local edit with digest id that a swap moved to staging.
func localPath(e Entry, id string) (string, error) {
	return besidePath(e.Path, fmt.Sprintf("%sr%d-%s", localMark, e.Revision, id[:8]))
}

// besidePath inserts mark before the extension of the last component of p.
func besidePath(p, mark string) (string, error) {
	dir, name := path.Split(p)
	ext := path.Ext(name)
	if ext == name {
		ext = "" // A hidden file such as .env has no extension.
	}
	name = strings.TrimSuffix(name, ext) + mark + ext
	if len(name) > maxNameBytes {
		return "", errLongName
	}
	return dir + name, nil
}
