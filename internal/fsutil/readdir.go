package fsutil

import "os"

// ReadDirUnsorted returns entries in filesystem order, including partial results on error.
func ReadDirUnsorted(path string) ([]os.DirEntry, error) {
	dir, err := os.OpenFile(path, os.O_RDONLY|directoryFlag, 0)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.ReadDir(-1)
}
