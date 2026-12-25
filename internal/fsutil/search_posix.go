//go:build freebsd || aix || solaris

package fsutil

import "golang.org/x/sys/unix"

const dirSearchFlag = unix.O_SEARCH
