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
	walkOpenedFiles(dir, project, rel, visit)
}

// WalkFiles skips directory links, including a link at the walk root.
func WalkFiles(path string, visit func(string, os.FileInfo)) {
	dir, err := os.OpenFile(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return
	}
	walkOpenedFiles(dir, nil, path, visit)
}

func walkOpenedFiles(dir *os.File, project *os.Root, rel string, visit func(string, os.FileInfo)) {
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
				path := filepath.Join(rel, childPath)
				if project != nil {
					walkRootedFiles(project, path, childPath, visit)
				} else {
					walkPathFiles(path, childPath, visit)
				}
				continue
			}
			child, err := openChildDir(parent, name)
			if err != nil {
				continue
			}
			walk(child, childPath, depth+1)
			child.Close()
		}
	}
	walk(dir, "", 0)
}

func openChildDir(parent *os.File, name string) (*os.File, error) {
	return openChildDirWithAccess(parent, name, unix.O_RDONLY)
}

func openChildDirWithAccess(parent *os.File, name string, access int) (*os.File, error) {
	fd, err := openatUnixNoEINTR(int(parent.Fd()), name, access|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}
