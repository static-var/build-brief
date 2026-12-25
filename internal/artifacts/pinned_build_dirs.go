package artifacts

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"build-brief/internal/fsutil"
)

// Use native names below the pinned checkout. io/fs rejects non-UTF-8 names.
func (c *artifactCollector) walkBuildDirs(visit func(string, error)) {
	if c.hintRoot == nil {
		walkBuildDirs(c.projectDir, visit)
		return
	}
	var walk func(*os.File, string, int)
	walk = func(parent *os.File, rel string, depth int) {
		dir, err := fsutil.OpenPinnedDir(c.hintRoot, parent, rel)
		if err != nil {
			visit(filepath.Join(c.projectDir, rel), err)
			return
		}
		children, err := dir.ReadDir(-1)
		if depth >= 16 {
			dir.Close()
			dir = nil
		} else {
			defer dir.Close()
		}
		if err != nil {
			visit(filepath.Join(c.projectDir, rel), err)
		}
		dirs := children[:0]
		for _, child := range children {
			if child.IsDir() && !ShouldSkipDir(child) || child.Name() == "build" && child.Type()&fs.ModeSymlink != 0 {
				dirs = append(dirs, child)
			}
		}
		slices.SortFunc(dirs, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		for _, child := range dirs {
			next := filepath.Join(rel, child.Name())
			if child.Name() == "build" {
				visit(filepath.Join(c.projectDir, next), nil)
			} else {
				walk(dir, next, depth+1)
			}
		}
	}
	info, err := c.hintRoot.Stat(".")
	if err != nil {
		visit(c.projectDir, err)
		return
	}
	root := hintEntry{fs.FileInfoToDirEntry(info), filepath.Base(c.projectDir)}
	if root.Name() == "build" {
		visit(c.projectDir, nil)
	} else if !ShouldSkipDir(root) {
		walk(nil, ".", 0)
	}
}
