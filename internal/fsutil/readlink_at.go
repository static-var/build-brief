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
	var buf [unix.PathMax]byte
	for {
		n, err := unix.Readlinkat(int(dir.Fd()), filepath.Base(rel), buf[:])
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
