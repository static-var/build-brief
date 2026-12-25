//go:build unix && !linux && !darwin && !freebsd && !netbsd && !openbsd

package fsutil

import (
	"os"

	"golang.org/x/sys/unix"
)

func readSearchLink(parent *os.File, name string) (string, error) {
	st, err := searchStatAt(parent, name)
	if err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return "", os.ErrPermission
	}
	return "", unix.EINVAL
}
