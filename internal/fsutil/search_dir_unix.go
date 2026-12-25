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
		flags := access
		if more {
			flags = dirSearchFlag
		}
		var child *os.File
		var err error
		if parent == d.dir && d.name != "" {
			child, err = d.openVerifiedChild(name)
		} else {
			child, err = openChildDirWithAccess(parent, name, flags)
		}
		if more && (err == unix.ELOOP || err == unix.ENOTDIR) {
			// Some kernels report ENOTDIR for a no-follow open of a link.
			if err != unix.ENOTDIR || !nonDirectory(parent, name) {
				err = os.ErrPermission
			}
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

func nonDirectory(parent *os.File, name string) bool {
	st, err := searchStatAt(parent, name)
	kind := st.Mode & unix.S_IFMT
	return err == nil && kind != unix.S_IFDIR && kind != unix.S_IFLNK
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
