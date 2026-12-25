//go:build !unix

package fsutil

import "os"

const directoryFlag = 0

// OpenPinnedDir opens the native path relative to the original checkout.
func OpenPinnedDir(root *os.Root, _ *os.File, rel string) (*os.File, error) {
	return root.Open(rel)
}

// Platforms without a separate search handle require a readable root.
type SearchDirectory = os.Root

func OpenSearchDirectory(_ *os.Root, _ string, _ os.FileInfo) (*SearchDirectory, error) {
	return nil, os.ErrPermission
}
