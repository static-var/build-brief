//go:build unix

package fsutil

import (
	"os"
	"path/filepath"
	"syscall"
)

// An ordinary open can block if a pipe replaces the directory.
const directoryFlag = syscall.O_DIRECTORY

// OpenPinnedDir opens a child of parent, or resolves the full path from root
// when the caller has reached its limit of open directory descriptors.
func OpenPinnedDir(root *os.Root, parent *os.File, rel string) (*os.File, error) {
	if parent != nil {
		return openChildDir(parent, filepath.Base(rel))
	}
	dir, err := openConfinedDir(root, rel, syscall.O_RDONLY)
	if dir == nil && err == nil {
		err = os.ErrNotExist
	}
	return dir, err
}

// SearchDirectory pins a directory that permits lookup but not listing.
type SearchDirectory struct {
	*os.File
	project *os.Root
	path    string
}

func OpenSearchDirectory(project *os.Root, path string, expected os.FileInfo) (*SearchDirectory, error) {
	dir, err := openConfinedDir(project, path, dirSearchFlag)
	if err != nil {
		return nil, err
	}
	if dir == nil {
		return nil, os.ErrPermission
	}
	current, err := dir.Stat()
	if err != nil || !os.SameFile(current, expected) {
		dir.Close()
		return nil, os.ErrPermission
	}
	return &SearchDirectory{dir, project, path}, nil
}

func (d *SearchDirectory) OpenRoot(rel string) (*os.Root, error) {
	handle, err := openBelow(d.File, rel, syscall.O_RDONLY)
	if handle == nil {
		return nil, err
	}
	defer handle.Close()
	return rootFromHandle(d.project, filepath.Join(d.path, rel), handle)
}
