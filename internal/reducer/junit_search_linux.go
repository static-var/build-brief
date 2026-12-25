//go:build linux

package reducer

import "golang.org/x/sys/unix"

const junitDirSearchFlag = unix.O_PATH
