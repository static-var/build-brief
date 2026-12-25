//go:build !unix

package fsutil

import "os"

// Without search handles, reject an unverified parent.
func OpenSearchChild(project *os.Root, rel, name string, expected os.FileInfo) (*os.Root, error) {
	return nil, os.ErrPermission
}
