//go:build unix

package fsutil

import "os"

// StatConfinedFile reads metadata for a regular file below a search-only directory.
func StatConfinedFile(project *os.Root, rel string) (os.FileInfo, error) {
	file, err := openConfined(project, rel, false)
	if file == nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, os.ErrPermission
	}
	return info, nil
}
