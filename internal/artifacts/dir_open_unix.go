//go:build unix

package artifacts

import (
	"os"
	"syscall"
)

func openDirOnly(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
}
