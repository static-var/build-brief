//go:build unix

package fsutil

import (
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// WalkConfinedFiles visits accessible files below rel, skipping links.
// Paths passed to visit are slash-separated and relative to rel.
func WalkConfinedFiles(project *os.Root, rel string, visit func(string, os.FileInfo)) {
	dir, _ := openConfinedDir(project, rel, unix.O_RDONLY)
	if dir == nil {
		return
	}
	walkOpenedFiles(dir, visit)
}

// WalkFiles skips directory links, including a link at the walk root.
func WalkFiles(path string, visit func(string, os.FileInfo)) {
	dir, err := os.OpenFile(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return
	}
	walkOpenedFiles(dir, visit)
}

func walkOpenedFiles(dir *os.File, visit func(string, os.FileInfo)) {
	// Share the path buffer across frames, even beyond the OS path limit.
	var path []byte
	var walk func(*os.File, int)
	walk = func(parent *os.File, depth int) {
		defer func() {
			if parent != nil {
				parent.Close()
			}
		}()
		prefix := len(path)
		var children []os.FileInfo
		for {
			entries, err := parent.Readdir(128)
			for _, info := range entries {
				if info.IsDir() {
					children = append(children, info)
				} else if info.Mode()&os.ModeSymlink == 0 {
					path = append(path[:prefix], info.Name()...)
					visit(string(path), info)
				}
			}
			if err != nil {
				break
			}
		}
		for i, info := range children {
			children[i] = nil
			name := info.Name()
			path = append(path[:prefix], name...)
			path = append(path, '/')
			var child *os.File
			if parent == nil {
				child = reopenWalkDir(dir, string(path), info)
			} else {
				child, _ = openChildDir(parent, name)
			}
			if child == nil {
				continue
			}
			// Drop deep parents before descending. Reopen siblings relative
			// to the selected output, never its live pathname.
			if depth >= 16 && parent != nil {
				parent.Close()
				parent = nil
			}
			walk(child, depth+1)
		}
	}
	walk(dir, 0)
}

func reopenWalkDir(root *os.File, path string, expected os.FileInfo) *os.File {
	dir := root
	for name := range strings.SplitSeq(strings.TrimSuffix(path, "/"), "/") {
		next, err := openChildDir(dir, name)
		if dir != root {
			dir.Close()
		}
		if err != nil {
			return nil
		}
		dir = next
	}
	current, err := dir.Stat()
	if err != nil || !os.SameFile(current, expected) {
		dir.Close()
		return nil
	}
	return dir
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

// WalkOutputDirectory borrows a rooted directory or an open search result.
func WalkOutputDirectory(root *os.Root, file *os.File, visit func(string, os.FileInfo)) {
	if file == nil {
		WalkConfinedFiles(root, ".", visit)
		return
	}
	if dir, err := openChildDir(file, "."); err == nil {
		walkOpenedFiles(dir, visit)
	}
}
