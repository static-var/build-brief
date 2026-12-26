//go:build unix

package fsutil

import "syscall"

// An ordinary open can block if a pipe replaces the directory.
const directoryFlag = syscall.O_DIRECTORY
