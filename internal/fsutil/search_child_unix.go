//go:build unix

package fsutil

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// OpenSearchChild pins a readable child when its parent permits search
// but not listing. Only a verified parent can establish a missing child.
func OpenSearchChild(project *os.Root, rel, name string, expected os.FileInfo) (*os.Root, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
		return nil, os.ErrPermission
	}
	path := filepath.Join(rel, name)
	parent, err := openConfinedDir(project, rel, dirSearchFlag)
	if dirSearchFlag == unix.O_RDONLY && errors.Is(err, unix.EACCES) {
		child, err := openConfinedDir(project, path, unix.O_RDONLY)
		if err != nil || child == nil {
			return nil, os.ErrPermission
		}
		defer child.Close()
		info, err := lstatAt(child, "..")
		if err != nil || !SameFile(info, expected) {
			return nil, os.ErrPermission
		}
		return verifiedSearchRoot(project, path, child)
	}
	if parent == nil {
		return nil, os.ErrPermission
	}
	defer parent.Close()
	info, err := parent.Stat()
	if err != nil || !SameFile(info, expected) {
		return nil, os.ErrPermission
	}
	child, err := openChildDir(parent, name)
	if isSkipDirProbeErr(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer child.Close()
	return verifiedSearchRoot(project, path, child)
}

func verifiedSearchRoot(project *os.Root, path string, child *os.File) (*os.Root, error) {
	root, err := OpenConfinedDirectory(project, path)
	if err != nil || root == nil {
		return nil, os.ErrPermission
	}
	if err := verifyRoot(root, int(child.Fd())); err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}
