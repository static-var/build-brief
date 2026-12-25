//go:build unix && !linux && !darwin && !freebsd && !aix && !solaris

package reducer

import "golang.org/x/sys/unix"

const junitDirSearchFlag = unix.O_RDONLY
