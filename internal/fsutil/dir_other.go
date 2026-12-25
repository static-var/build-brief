//go:build !unix

package fsutil

import "os"

const directoryFlag = 0

// ReadPinnedDir reads native names and types relative to the open checkout.
func ReadPinnedDir(root *os.Root, rel string) ([]os.DirEntry, error) {
	dir, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.ReadDir(-1)
}
