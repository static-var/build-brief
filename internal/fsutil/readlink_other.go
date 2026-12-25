//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd

package fsutil

import "os"

func ReadlinkConfined(project *os.Root, rel string) (string, error) {
	return project.Readlink(rel)
}

// LookupSearchChild requires a descriptor-relative link read.
func LookupSearchChild(*os.Root, string, os.FileInfo, string) (os.FileInfo, string, error) {
	return nil, "", os.ErrPermission
}
