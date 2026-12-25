//go:build unix && !linux && !darwin

package reducer

import "golang.org/x/sys/unix"

const junitDirSearchFlag = unix.O_RDONLY
