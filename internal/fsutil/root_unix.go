//go:build unix

package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// OpenConfinedDirectory pins a readable directory below a search-only ancestor.
// It returns nil without an error for missing directories and links.
func OpenConfinedDirectory(project *os.Root, rel string) (*os.Root, error) {
	handle, err := openConfinedDir(project, rel, unix.O_RDONLY)
	if handle == nil {
		return nil, err
	}
	defer handle.Close()
	r, err := project.OpenRoot(rel + "/.")
	if errors.Is(err, os.ErrPermission) {
		// Go may need read permission on intermediate directories. Duplicate
		// the directory reached via search access without resolving its path.
		r, err = os.OpenRoot("/dev/fd/" + strconv.Itoa(int(handle.Fd())))
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, os.ErrPermission) {
			return reopenWithoutFDPath(project, rel, handle)
		}
	}
	if err != nil {
		return nil, err
	}
	if err := verifyRoot(r, int(handle.Fd())); err != nil {
		_ = r.Close()
		return nil, err
	}
	return r, nil
}

// Minimal containers can lack /dev/fd. Accept a pathname lookup only
// when both the checkout and the opened child match their pinned handles.
func reopenWithoutFDPath(project *os.Root, rel string, handle *os.File) (*os.Root, error) {
	pinned, err := project.Stat(".")
	if err != nil {
		return nil, err
	}
	current, err := os.Stat(project.Name())
	if err != nil {
		return nil, err
	}
	if !os.SameFile(pinned, current) {
		return nil, os.ErrPermission
	}
	r, err := os.OpenRoot(filepath.Join(project.Name(), rel) + "/.")
	if err != nil {
		return nil, err
	}
	if err := verifyRoot(r, int(handle.Fd())); err != nil {
		_ = r.Close()
		return nil, err
	}
	return r, nil
}

func openConfinedDir(project *os.Root, rel string, finalAccess int) (*os.File, error) {
	if !filepath.IsLocal(rel) || rel != filepath.Clean(rel) {
		return nil, os.ErrPermission
	}
	dir, err := project.OpenFile(".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for len(parts) > 0 {
		flags := dirSearchFlag
		if len(parts) == 1 {
			flags = finalAccess
		}
		curFD := int(dir.Fd())
		nextFD, err := openatUnixNoEINTR(curFD, parts[0], flags|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC)
		if errors.Is(err, unix.EACCES) && dirSearchFlag == unix.O_RDONLY && len(parts) > 1 {
			nextFD, err = openThroughSearchOnly(curFD, parts[0], parts[1])
			parts = parts[1:]
		}
		_ = dir.Close()
		if err != nil {
			if isSkipDirProbeErr(err) {
				return nil, nil
			}
			return nil, err
		}
		dir = os.NewFile(uintptr(nextFD), parts[0])
		parts = parts[1:]
	}
	return dir, nil
}

func verifyRoot(r *os.Root, fd int) error {
	var want unix.Stat_t
	for {
		err := unix.Fstat(fd, &want)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		break
	}
	info, err := r.Stat(".")
	if err != nil {
		return err
	}
	return verifyIdentity(info, &want)
}

func verifyIdentity(info os.FileInfo, want *unix.Stat_t) error {
	got, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(got.Dev) != uint64(want.Dev) || uint64(got.Ino) != uint64(want.Ino) {
		return os.ErrPermission
	}
	return nil
}

func openatUnixNoEINTR(dirfd int, path string, flags int) (int, error) {
	for {
		fd, err := unix.Openat(dirfd, path, flags, 0)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

func isSkipDirProbeErr(err error) bool {
	return errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP)
}

// On Unix without O_SEARCH, cross a searchable directory in one lookup.
// Check the opened child's parent before using it.
func openThroughSearchOnly(parent int, dir, child string) (int, error) {
	var want, got unix.Stat_t
	if err := unix.Fstatat(parent, dir, &want, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return -1, err
	}
	if want.Mode&unix.S_IFMT != unix.S_IFDIR {
		return -1, unix.ENOTDIR
	}
	fd, err := openatUnixNoEINTR(parent, dir+"/"+child, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC)
	if err != nil {
		return -1, err
	}
	err = unix.Fstatat(fd, "..", &got, unix.AT_SYMLINK_NOFOLLOW)
	if err == nil && want.Dev == got.Dev && want.Ino == got.Ino {
		return fd, nil
	}
	_ = unix.Close(fd)
	if err != nil {
		return -1, err
	}
	return -1, os.ErrPermission
}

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
		return reopenWithoutFDPath(project, filepath.Join(parent, target), handle)
	}
	if err := verifyRoot(r, fd); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}
