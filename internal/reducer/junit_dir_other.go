//go:build !unix

package reducer

import "os"

func openDirOnly(path string) (*os.File, error) {
	return os.Open(path)
}
