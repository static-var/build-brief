//go:build linux || darwin || freebsd || netbsd || openbsd

package fsutil

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// ReadlinkConfined reads the link itself even under a search-only directory.
func ReadlinkConfined(project *os.Root, rel string) (string, error) {
	target, err := project.Readlink(rel)
	if !errors.Is(err, os.ErrPermission) || !filepath.IsLocal(rel) || rel != filepath.Clean(rel) {
		return target, err
	}
	dir, openErr := openConfinedDir(project, filepath.Dir(rel), dirSearchFlag)
	if openErr != nil {
		return "", openErr
	}
	if dir == nil {
		return "", err
	}
	defer dir.Close()
	return readLinkAt(dir, filepath.Base(rel))
}

// LookupSearchChild inspects one entry through a verified search handle.
func LookupSearchChild(root *os.Root, rel string, expected os.FileInfo, name string) (os.FileInfo, string, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return nil, "", os.ErrPermission
	}
	dir, err := openConfinedDir(root, rel, dirSearchFlag)
	if err != nil {
		return nil, "", err
	}
	if dir == nil {
		return nil, "", os.ErrPermission
	}
	defer dir.Close()
	parent, err := dir.Stat()
	if err != nil || !SameFile(parent, expected) {
		return nil, "", os.ErrPermission
	}
	info, err := lstatAt(dir, name)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return info, "", err
	}
	target, err := readLinkAt(dir, name)
	return info, target, err
}

func readLinkAt(dir *os.File, name string) (string, error) {
	var buf [unix.PathMax]byte
	for {
		n, err := unix.Readlinkat(int(dir.Fd()), name, buf[:])
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return "", err
		}
		if n == len(buf) {
			return "", unix.ENAMETOOLONG
		}
		return string(buf[:n]), nil
	}
}
