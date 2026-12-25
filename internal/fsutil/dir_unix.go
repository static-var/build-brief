//go:build unix

package fsutil

import (
	"os"
	"syscall"
)

// An ordinary open can block if a pipe replaces the directory.
const directoryFlag = syscall.O_DIRECTORY

// ReadPinnedDir reads native names and types from a confined directory.
// Callers must use the pinned root for subsequent metadata lookups.
func ReadPinnedDir(root *os.Root, rel string) ([]os.DirEntry, error) {
	dir, err := openConfinedDir(root, rel, syscall.O_RDONLY)
	if dir == nil {
		if err == nil {
			err = os.ErrNotExist
		}
		return nil, err
	}
	defer dir.Close()
	return dir.ReadDir(-1)
}
