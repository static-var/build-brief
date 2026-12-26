//go:build linux

package fsutil

import "golang.org/x/sys/unix"

const dirSearchFlag = unix.O_PATH
