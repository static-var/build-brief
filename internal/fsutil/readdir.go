package fsutil

import "os"

// ReadDirUnsorted returns entries in filesystem order, including partial results on error.
func ReadDirUnsorted(path string) ([]os.DirEntry, error) {
	dir, err := OpenDirectory(nil, path)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.ReadDir(-1)
}

// OpenDirectory rejects non-directories before a read can block on a pipe.
func OpenDirectory(root *os.Root, path string) (*os.File, error) {
	if root == nil {
		return os.OpenFile(path, os.O_RDONLY|directoryFlag, 0)
	}
	return root.OpenFile(path, os.O_RDONLY|directoryFlag, 0)
}
