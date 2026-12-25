//go:build unix

package reducer

import "syscall"

const reportNonblock = syscall.O_NONBLOCK
