//go:build linux || darwin || freebsd || netbsd || openbsd

package fsutil

import (
	"os"

	"golang.org/x/sys/unix"
)

func readSearchLink(parent *os.File, name string) (string, error) {
	var buf [unix.PathMax]byte
	for {
		n, err := unix.Readlinkat(int(parent.Fd()), name, buf[:])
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
