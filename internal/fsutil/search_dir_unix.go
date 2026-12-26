//go:build unix

package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// SearchDirectory holds the selected build, or its parent and verified
// identity on systems that cannot open a directory for search alone.
type SearchDirectory struct {
	dir      *os.File
	name     string
	expected os.FileInfo
}

func (d *SearchDirectory) Close() error { return d.dir.Close() }

func OpenSearchDirectory(project *os.Root, path string, expected os.FileInfo) (*SearchDirectory, error) {
	return openSearchDirectory(project, path, expected, dirSearchFlag)
}

func openSearchDirectory(project *os.Root, path string, expected os.FileInfo, access int) (*SearchDirectory, error) {
	var name string
	dir, err := openConfinedDir(project, path, access)
	if access == unix.O_RDONLY && errors.Is(err, unix.EACCES) {
		dir, err = openConfinedDir(project, filepath.Dir(path), access)
		name = filepath.Base(path)
	}
	if err != nil {
		return nil, err
	}
	if dir == nil {
		return nil, os.ErrPermission
	}
	d := &SearchDirectory{dir: dir, name: name, expected: expected}
	if err := d.verify(); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

func (d *SearchDirectory) verify() error {
	return d.verifyAt(d.dir, filepath.Clean(d.name))
}

func (d *SearchDirectory) verifyAt(dir *os.File, name string) error {
	st, err := searchStatAt(dir, name)
	if err != nil {
		return err
	}
	return verifyIdentity(d.expected, &st)
}

func searchStatAt(dir *os.File, name string) (unix.Stat_t, error) {
	var st unix.Stat_t
	for {
		err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if err != unix.EINTR {
			return st, err
		}
	}
}

// OpenDir returns a readable output handle. A missing output is ordinary,
// but an unresolved intermediate link could hide a second artifact.
func (d *SearchDirectory) OpenDir(rel string) (*os.File, error) {
	child, err := d.openDir(rel, unix.O_RDONLY)
	if isSkipDirProbeErr(err) {
		return nil, nil
	}
	return child, err
}

func (d *SearchDirectory) openDir(rel string, access int) (*os.File, error) {
	if !filepath.IsLocal(rel) || rel != filepath.Clean(rel) {
		return nil, os.ErrPermission
	}
	parent := d.dir
	for rest := rel; ; {
		name, next, more := strings.Cut(rest, "/")
		var child *os.File
		var err error
		switch {
		case parent == d.dir && d.name != "":
			child, err = d.openVerifiedChild(name)
		case more:
			child, err = openSearchParent(parent, name)
		default:
			child, err = openChildDirWithAccess(parent, name, access)
		}
		if parent != d.dir {
			parent.Close()
		}
		if err != nil || !more {
			return child, err
		}
		parent, rest = child, next
	}
}

// Only the first no-follow lookup can establish absence. A failed
// directory open must not be downgraded by looking up the name again.
func openSearchParent(parent *os.File, name string) (*os.File, error) {
	expected, err := searchStatAt(parent, name)
	if err != nil {
		return nil, err
	}
	switch expected.Mode & unix.S_IFMT {
	case unix.S_IFLNK:
		return nil, os.ErrPermission
	case unix.S_IFDIR:
	default:
		return nil, unix.ENOTDIR
	}
	child, err := openChildDirWithAccess(parent, name, dirSearchFlag)
	if err != nil {
		return nil, os.ErrPermission
	}
	info, err := child.Stat()
	if err != nil || verifyIdentity(info, &expected) != nil {
		child.Close()
		return nil, os.ErrPermission
	}
	return child, nil
}

func (d *SearchDirectory) openVerifiedChild(name string) (*os.File, error) {
	if err := d.verify(); err != nil {
		return nil, os.ErrPermission
	}
	fd, err := openThroughSearchOnly(int(d.dir.Fd()), d.name, name)
	if err != nil {
		// Without a child handle we cannot prove which build lacked it.
		return nil, os.ErrPermission
	}
	child := os.NewFile(uintptr(fd), name)
	if err := d.verifyAt(child, ".."); err != nil {
		child.Close()
		return nil, os.ErrPermission
	}
	return child, nil
}

func (d *SearchDirectory) parentOf(rel string) (*os.File, string, error) {
	if !filepath.IsLocal(rel) || rel != filepath.Clean(rel) {
		return nil, "", os.ErrPermission
	}
	if filepath.Dir(rel) == "." {
		if d.name != "" {
			return nil, "", os.ErrPermission
		}
		return d.dir, rel, nil
	}
	parent, err := d.openDir(filepath.Dir(rel), dirSearchFlag)
	return parent, filepath.Base(rel), err
}

func (d *SearchDirectory) Lstat(rel string) (os.FileInfo, error) {
	parent, name, err := d.parentOf(rel)
	if err != nil {
		return nil, err
	}
	if parent != d.dir {
		defer parent.Close()
	}
	st, err := searchStatAt(parent, name)
	if err != nil {
		return nil, err
	}
	return &confinedFileInfo{name: filepath.Base(rel), stat: st}, nil
}

func (d *SearchDirectory) Readlink(rel string) (string, error) {
	parent, name, err := d.parentOf(rel)
	if err != nil {
		return "", err
	}
	if parent != d.dir {
		defer parent.Close()
	}
	return readSearchLink(parent, name)
}
