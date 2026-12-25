//go:build unix

package fsutil

import (
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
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

func openChildDir(parent *os.File, name string) (*os.File, error) {
	fd, err := openatUnixNoEINTR(int(parent.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}
