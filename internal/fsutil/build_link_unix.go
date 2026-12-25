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
	return rootFromBuildHandle(project, parent+"/"+target, handle)
}

func rootFromBuildHandle(project *os.Root, rel string, handle *os.File) (*os.Root, error) {
	fd := int(handle.Fd())
	r, err := os.OpenRoot("/dev/fd/" + strconv.Itoa(fd))
	if err != nil {
		return reopenBuildTarget(project, rel, handle)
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
		retry, retryErr := reopenWithoutFDPath(project, filepath.Clean(rel), handle)
		if errors.Is(retryErr, os.ErrNotExist) || errors.Is(retryErr, unix.ENOTDIR) {
			// Only the shorter spelling was missing. The original target was open.
			return nil, err
		}
		return retry, retryErr
	}
	return root, err
}
