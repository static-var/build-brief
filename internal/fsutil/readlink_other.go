//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd

package fsutil

import "os"

func ReadlinkConfined(project *os.Root, rel string) (string, error) {
	return project.Readlink(rel)
}
