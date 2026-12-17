// Package files writes the files that LazyDev generates into the projects of
// the user. A content that LazyDev did not write itself is copied to its own
// folder before anything replaces it, so nobody loses work.
package files

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/ObstinateM/lazydev/internal/edit"
)

// File is a file to write, with its final values.
type File struct {
	// Service is the one that reads the file, by its id.
	Service string
	// Dir is the folder of the service, which the file must not leave.
	Dir string
	// Target is the path of the file, relative to Dir.
	Target string
	// Original asks for what the file had before LazyDev: another config of the
	// service writes it, and this one does not. The rest is then empty.
	Original bool
	// Content is the whole file, or nil when Changes say what to change in it.
	Content *string
	Format  edit.Format
	Changes []edit.Change
	// Private is for a file that receives a secret: a new one is for its owner
	// only.
	Private bool
	// Values are for the person who looks at the service: what the file received,
	// by the name that the workspace file or the template gives to it.
	Values map[string]string
}

// Equal tells whether two starts would write the same file.
func (f File) Equal(other File) bool {
	if (f.Content == nil) != (other.Content == nil) || (f.Content != nil && *f.Content != *other.Content) {
		return false
	}
	return f.Original == other.Original && f.Dir == other.Dir && f.Target == other.Target && f.Format == other.Format &&
		slices.EqualFunc(f.Changes, other.Changes, func(a, b edit.Change) bool {
			return slices.Equal(a.Key, b.Key) && a.Value == b.Value && a.Kind == b.Kind && a.Strict == b.Strict
		})
}

// Same tells whether two services, or two starts, would write the same files.
func Same(a, b []File) bool { return slices.EqualFunc(a, b, File.Equal) }

// Clashes tells whether two files are the same one on the disk and cannot both
// have what they ask for, so that the last one that is written wins.
func (f File) Clashes(other File) bool {
	path, err := locate(f.Dir, f.Target)
	if err != nil || f.Original || other.Original {
		return false
	}
	if same, err := locate(other.Dir, other.Target); err != nil || same != path {
		return false
	}
	first, err := f.next(place{path: path}, nil)
	if err != nil {
		return false
	}
	second, err := other.next(place{path: path}, first)
	if err != nil {
		return true // two formats
	}
	again, err := f.next(place{path: path}, second)
	return err != nil || string(again) != string(second)
}

// place is where a file really is, with what it has now.
type place struct {
	// path has no symbolic link.
	path string
	// current is nil when the file does not exist.
	current *content
}

// content is what a file has at one moment.
type content struct {
	text []byte
	// info is the file that had the text.
	info fs.FileInfo
}

func (c *content) mode() fs.FileMode { return c.info.Mode().Perm() }

// errChanged means that somebody saved a file while LazyDev prepared the next
// one.
var errChanged = errors.New("somebody saves it at the same time")

// is tells whether a file still is what was read before.
func (c *content) is(now fs.FileInfo) bool {
	return os.SameFile(c.info, now) && c.info.ModTime().Equal(now.ModTime()) && c.info.Size() == now.Size()
}

// unchanged returns errChanged when a file is not what was read before, where
// nil is a file that did not exist.
func (c *content) unchanged(path string) error {
	now, err := os.Lstat(path)
	switch {
	case c == nil && errors.Is(err, fs.ErrNotExist):
		return nil
	case c != nil && err == nil && c.is(now):
		return nil
	}
	return errChanged
}

// ErrNoFolder means that the folder of the service does not exist.
var ErrNoFolder = errors.New("the folder of the service does not exist")

// locate follows the links that lead to a file. A link is a normal way to share
// a file between two folders, but it must not take LazyDev out of the service.
func locate(dir, target string) (string, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", ErrNoFolder
	}
	written := filepath.Join(dir, target)
	// The file, and the folders that lead to it, may not exist yet.
	existing, missing := filepath.Join(root, target), ""
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("cannot reach %s: %w", written, reason(err))
		}
		existing, missing = filepath.Dir(existing), filepath.Join(filepath.Base(existing), missing)
	}
	path, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", fmt.Errorf("%s goes through the link %s, which leads nowhere", written, existing)
	}
	if path = filepath.Join(path, missing); !inside(root, path) {
		return "", fmt.Errorf("%s leads to %s, which is outside the folder of the service. LazyDev does not write there", written, path)
	}
	return path, nil
}

func inside(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(relative)
}

// find returns where a file is and what it has.
func find(dir, target string) (place, error) {
	path, err := locate(dir, target)
	if err != nil {
		return place{}, err
	}
	current, err := read(path)
	return place{path, current}, err
}

// read returns the content of a file, or nil when there is none.
func read(path string) (*content, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("cannot read %s: %w", path, reason(err))
	case info.IsDir():
		return nil, fmt.Errorf("%s is a folder, not a file", path)
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("%s is not a normal file", path)
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, reason(err))
	}
	return &content{text, info}, nil
}

// next returns what the file must have, where text is what it changes.
func (f File) next(at place, text []byte) ([]byte, error) {
	if f.Content != nil {
		return []byte(*f.Content), nil
	}
	result, err := edit.Apply(f.Format, text, f.Changes)
	var mistake *edit.Error
	switch {
	case errors.As(err, &mistake):
		return nil, fmt.Errorf("%s:%d:%d: %w", at.path, mistake.Line, mistake.Column, err)
	case err != nil:
		return nil, fmt.Errorf("cannot change %s: %w", at.path, err)
	}
	return result, nil
}

// writable says why a file cannot be replaced, before anything is tried. The
// replacement itself would ignore that the file is read-only.
func (at place) writable() error {
	if at.current != nil {
		if err := unix.Access(at.path, unix.W_OK); err != nil {
			return fmt.Errorf("cannot write %s: %w", at.path, err)
		}
	}
	folder := filepath.Dir(at.path)
	for {
		info, err := os.Stat(folder)
		if err == nil && !info.IsDir() {
			return fmt.Errorf("cannot write %s: %s is not a folder", at.path, folder)
		}
		if err == nil {
			break
		}
		folder = filepath.Dir(folder)
	}
	if err := unix.Access(folder, unix.W_OK|unix.X_OK); err != nil {
		return fmt.Errorf("cannot write %s in the folder %s: %w", filepath.Base(at.path), folder, err)
	}
	return nil
}

// reason takes the path away from an error, because the message has it.
func reason(err error) error {
	var detail *fs.PathError
	if errors.As(err, &detail) {
		return detail.Err
	}
	return err
}

// access is who can do what with a file.
type access struct {
	mode fs.FileMode
	// user and group are -1 for those of the daemon.
	user, group int
}

// private is for the files of LazyDev.
var private = &access{0o600, -1, -1}

func (c *content) access() *access {
	a := &access{c.mode(), -1, -1}
	if owner, ok := c.info.Sys().(*syscall.Stat_t); ok {
		a.user, a.group = int(owner.Uid), int(owner.Gid)
	}
	return a
}

// replace gives a new content to a file in one step: whoever reads it gets the
// old one or the new one, also after a crash or with a full disk. Without
// rights, the file gets those of any new file. was is what the new content comes
// from. When somebody saved the file since then, it keeps what they saved, and
// the error is errChanged.
func replace(path string, text []byte, rights *access, was *content) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return fmt.Errorf("cannot write %s: %w", path, reason(err))
	}
	err := was.guard(path, func() error {
		return fill(temporaryOf(path), path, text, rights, func() error { return was.unchanged(path) })
	})
	if err != nil {
		return fmt.Errorf("cannot write %s: %w", path, reason(err))
	}
	return nil
}

// remove deletes a file that has what was read before.
func remove(path string, was *content) error {
	err := was.guard(path, func() error {
		if err := was.unchanged(path); err != nil {
			return err
		}
		return os.Remove(path)
	})
	if err != nil {
		return fmt.Errorf("cannot remove %s: %w", path, reason(err))
	}
	return nil
}

// guard protects what somebody saves during the step that takes a file away.
// That step lasts a fraction of a millisecond, and an editor can still write to
// the old file in the meantime. Its version then comes back.
func (c *content) guard(path string, step func() error) error {
	if c == nil {
		return step()
	}
	old, err := os.Open(path)
	if err != nil {
		return err
	}
	defer old.Close()
	if err := step(); err != nil {
		return err
	}
	if now, err := old.Stat(); err != nil || c.is(now) {
		return nil
	}
	saved, err := io.ReadAll(old)
	if err == nil {
		err = fill(temporaryOf(path), path, saved, c.access(), nil)
	}
	return errors.Join(err, errChanged)
}

// temporaryOf is always the same for a file, so that a crash leaves one more at
// most, and the next write takes it away. Its extension keeps it out of the
// globs of the compilers.
func temporaryOf(path string) string {
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".lazydev-tmp")
}

// fill writes a text to a temporary file, then gives it its name once it is on
// the disk. last is asked right before that, and its error stops it.
func fill(temporary, path string, text []byte, rights *access, last func() error) error {
	if err := os.Remove(temporary); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	mode := fs.FileMode(0o666)
	if rights != nil {
		mode = 0o600
	}
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = file.Write(text)
	if err == nil && rights != nil {
		// It fails for a file of somebody else, unless the daemon is root. The new
		// one then belongs to the user.
		_ = file.Chown(rights.user, rights.group)
		err = file.Chmod(rights.mode)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err == nil && last != nil {
		err = last()
	}
	if err == nil {
		err = os.Rename(temporary, path)
	}
	if err != nil {
		_ = os.Remove(temporary)
		return err
	}
	syncFolder(filepath.Dir(path))
	return nil
}

// syncFolder puts the names of a folder on the disk. Some systems refuse it, and
// the content is safe without.
func syncFolder(dir string) {
	if folder, err := os.Open(dir); err == nil {
		_ = folder.Sync()
		folder.Close()
	}
}
