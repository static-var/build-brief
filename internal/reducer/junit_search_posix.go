//go:build freebsd || aix || solaris

package reducer

import "golang.org/x/sys/unix"

const junitDirSearchFlag = unix.O_SEARCH
