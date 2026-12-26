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
