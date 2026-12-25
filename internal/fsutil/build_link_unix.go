//go:build unix

package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// OpenRelativeBuildTarget resolves an explicit Gradle build link from its
// pinned parent. Unlike a hint, its target can be on another volume.
func OpenRelativeBuildTarget(project *os.Root, parent, target string) (*os.Root, error) {
	if filepath.IsAbs(target) {
		return nil, os.ErrPermission
	}
	dir, err := openConfinedDir(project, parent, dirSearchFlag)
	if dir == nil {
		return nil, err
	}
	defer dir.Close()
	fd, err := openatUnixNoEINTR(int(dir.Fd()), target, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC)
	if err != nil {
		return nil, err
	}
	handle := os.NewFile(uintptr(fd), target)
	defer handle.Close()
	r, err := os.OpenRoot("/dev/fd/" + strconv.Itoa(fd))
	if err != nil {
		return reopenBuildTarget(project, parent+"/"+target, handle)
	}
	if err := verifyRoot(r, fd); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

func reopenBuildTarget(project *os.Root, rel string, handle *os.File) (*os.Root, error) {
	root, err := reopenWithoutFDPath(project, rel, handle)
	if errors.Is(err, unix.ENAMETOOLONG) {
		// Cleaning can change the meaning of ".." after a link. Require
		// the shorter name to match the directory already opened by openat.
		return reopenWithoutFDPath(project, filepath.Clean(rel), handle)
	}
	return root, err
}
