//go:build !unix

package fsutil

import "os"

func StatConfinedFile(project *os.Root, rel string) (os.FileInfo, error) {
	return project.Lstat(rel)
}

// SameFile compares two hints by file identity.
func SameFile(a, b os.FileInfo) bool {
	return os.SameFile(a, b)
}
