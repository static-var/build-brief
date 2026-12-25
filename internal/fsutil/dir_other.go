//go:build !unix

package fsutil

import "os"

const directoryFlag = 0

// OpenPinnedDir opens the native path relative to the original checkout.
func OpenPinnedDir(root *os.Root, _ *os.File, rel string) (*os.File, error) {
	return root.Open(rel)
}
