//go:build unix

package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// OpenConfinedDirectory pins a readable directory below a search-only ancestor.
// It returns nil without an error for missing directories and links.
func OpenConfinedDirectory(project *os.Root, rel string) (*os.Root, error) {
	handle, err := openConfined(project, rel, true)
	if handle == nil {
		return nil, err
	}
	defer handle.Close()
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

func openConfined(project *os.Root, rel string, directory bool) (*os.File, error) {
	if !filepath.IsLocal(rel) || rel != filepath.Clean(rel) {
		return nil, os.ErrPermission
	}
	projectDir := project.Name()
	curFD, err := openUnixNoEINTR(projectDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC)
	if err != nil {
		if isSkipDirProbeErr(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() {
		if curFD >= 0 {
			_ = unix.Close(curFD)
		}
	}()

	if err := verifyRoot(project, curFD); err != nil {
		return nil, err
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for len(parts) > 0 {
		flags := dirSearchFlag | unix.O_DIRECTORY
		if len(parts) == 1 {
			flags = unix.O_RDONLY | unix.O_DIRECTORY
			if !directory {
				var st unix.Stat_t
				if err := unix.Fstatat(curFD, parts[0], &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
					return nil, err
				}
				if st.Mode&unix.S_IFMT != unix.S_IFREG {
					return nil, os.ErrPermission
				}
				flags = unix.O_RDONLY | unix.O_NONBLOCK
			}
		}
		nextFD, err := openatUnixNoEINTR(curFD, parts[0], flags|unix.O_NOFOLLOW|unix.O_CLOEXEC)
		if errors.Is(err, unix.EACCES) && dirSearchFlag == unix.O_RDONLY && len(parts) > 1 {
			nextFD, err = openThroughSearchOnly(curFD, parts[0], parts[1])
			parts = parts[1:]
		}
		if err != nil {
			if isSkipDirProbeErr(err) {
				return nil, nil
			}
			return nil, err
		}
		_ = unix.Close(curFD)
		curFD = nextFD
		parts = parts[1:]
	}
	file := os.NewFile(uintptr(curFD), rel)
	curFD = -1
	return file, nil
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
	got, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(got.Dev) != uint64(want.Dev) || uint64(got.Ino) != uint64(want.Ino) {
		return os.ErrPermission
	}
	return nil
}

func openUnixNoEINTR(path string, flags int) (int, error) {
	for {
		fd, err := unix.Open(path, flags, 0)
		if err != unix.EINTR {
			return fd, err
		}
	}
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
