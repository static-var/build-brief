package artifacts

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"build-brief/internal/fsutil"
)

// Walk only directories and named build links. Ordinary source files do not
// need a full path. Preserve lexical order and any partial directory results.
func walkBuildDirs(projectDir string, visit func(string, error)) {
	info, err := os.Lstat(projectDir)
	if err != nil {
		visit(projectDir, err)
		return
	}
	var walk func(string, fs.DirEntry)
	walk = func(path string, entry fs.DirEntry) {
		if entry.Name() == "build" {
			if entry.IsDir() {
				visit(path, nil)
			} else if entry.Type()&fs.ModeSymlink != 0 {
				if target, err := os.Stat(path); err == nil && target.IsDir() {
					visit(path, nil)
				}
			}
			return
		}
		if !entry.IsDir() || ShouldSkipDir(entry) {
			return
		}
		children, err := fsutil.ReadDirUnsorted(path)
		if err != nil {
			visit(path, err)
		}
		dirs := children[:0]
		for _, child := range children {
			if child.IsDir() || child.Name() == "build" {
				dirs = append(dirs, child)
			}
		}
		slices.SortFunc(dirs, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		for _, child := range dirs {
			walk(filepath.Join(path, child.Name()), child)
		}
	}
	walk(projectDir, fs.FileInfoToDirEntry(info))
}
