//go:build !unix

package fsutil

import "os"

func StatConfinedFile(project *os.Root, rel string) (os.FileInfo, error) {
	return project.Lstat(rel)
}
