//go:build unix && !linux && !darwin && !freebsd && !aix && !solaris

package fsutil

import "golang.org/x/sys/unix"

const dirSearchFlag = unix.O_RDONLY
