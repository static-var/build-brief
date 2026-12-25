//go:build !unix

package artifacts

import "os"

func openDirOnly(path string) (*os.File, error) {
	return os.Open(path)
}
