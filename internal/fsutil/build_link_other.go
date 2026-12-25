//go:build !unix && !windows

package fsutil

import "os"

// No parent-relative target verification is available on these platforms.
func OpenRelativeBuildTarget(project *os.Root, parent, target string) (*os.Root, error) {
	return nil, os.ErrPermission
}
