//go:build unix

package fsutil

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// WalkConfinedFiles visits accessible files below rel, skipping links.
// Paths passed to visit are slash-separated and relative to rel.
func WalkConfinedFiles(project *os.Root, rel string, visit func(string, os.FileInfo)) {
	dir, _ := openConfinedDir(project, rel, unix.O_RDONLY)
	if dir == nil {
		return
	}
	defer dir.Close()
	var walk func(*os.File, string, int)
	walk = func(parent *os.File, prefix string, depth int) {
		entries, _ := parent.Readdir(-1)
		for _, info := range entries {
			if info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			name := info.Name()
			if !info.IsDir() {
				visit(prefix+name, info)
				continue
			}
			childPath := prefix + name + "/"
			if depth >= 16 {
				// Bound open descriptors even for very deep generated trees.
				walkRootedFiles(project, filepath.Join(rel, childPath), childPath, visit)
				continue
			}
			fd, err := openatUnixNoEINTR(int(parent.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC)
			if err != nil {
				continue
			}
			child := os.NewFile(uintptr(fd), name)
			walk(child, childPath, depth+1)
			child.Close()
		}
	}
	walk(dir, "", 0)
}
