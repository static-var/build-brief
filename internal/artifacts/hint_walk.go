package artifacts

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"build-brief/internal/fsutil"
)

func (h *directHint) walkDir(displayPath string, visit fs.WalkDirFunc) error {
	return h.walk(displayPath, visit, false)
}

func (h *directHint) walk(displayPath string, visit fs.WalkDirFunc, outputsOnly bool) error {
	entry := hintEntry{fs.FileInfoToDirEntry(h.info), filepath.Base(displayPath)}
	err := visit(displayPath, entry, h.openErr)
	if h.openErr == nil && err == nil {
		err = walkBundleDir(h.root, ".", displayPath, entry, visit, outputsOnly)
	}
	if err == fs.SkipDir || err == fs.SkipAll {
		return nil
	}
	return err
}

type bundleChild struct {
	entry fs.DirEntry
	err   error
}

// Close each directory before descending. Read native names even when they are not UTF-8.
func readBundleChildren(root *os.Root, rel string, entry fs.DirEntry, outputsOnly bool) ([]bundleChild, error) {
	dir := root
	if rel != "." {
		expected, err := entry.Info()
		if err != nil {
			return nil, err
		}
		dir, err = openBundleDirectory(root, rel, expected)
		if err != nil {
			return nil, err
		}
		defer dir.Close()
	}
	file, err := fsutil.OpenPinnedDir(dir, nil, ".")
	if err != nil {
		return nil, err
	}
	entries, readErr := file.ReadDir(-1)
	file.Close()
	if outputsOnly {
		// Directory snapshots need every bundle member. Discovery only
		// needs candidates, nested directories and links with explicit hints.
		entries = slices.DeleteFunc(entries, func(child fs.DirEntry) bool {
			if child.IsDir() || child.Type()&fs.ModeSymlink != 0 {
				return false
			}
			_, ok := artifactKind(child.Name(), false)
			return !ok
		})
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	children := make([]bundleChild, len(entries))
	for i, child := range entries {
		info, err := dir.Lstat(child.Name())
		if err == nil {
			child = fs.FileInfoToDirEntry(info)
		}
		children[i] = bundleChild{child, err}
	}
	return children, readErr
}

func walkBundleDir(root *os.Root, rel, path string, entry fs.DirEntry, visit fs.WalkDirFunc, outputsOnly bool) error {
	children, err := readBundleChildren(root, rel, entry, outputsOnly)
	if err != nil {
		if err := visit(path, entry, err); err != nil {
			return err
		}
	}
	for _, child := range children {
		item := child.entry
		next := filepath.Join(path, item.Name())
		if err := visit(next, item, child.err); err != nil {
			if err != fs.SkipDir {
				return err
			}
			if !item.IsDir() {
				break
			}
			continue
		}
		if child.err != nil || !item.IsDir() || item.Type()&fs.ModeSymlink != 0 {
			continue
		}
		childRel := filepath.Join(rel, item.Name())
		if err := walkBundleDir(root, childRel, next, item, visit, outputsOnly); err != nil && err != fs.SkipDir {
			return err
		}
	}
	return nil
}

func openBundleDirectory(parent *os.Root, name string, expected fs.FileInfo) (*os.Root, error) {
	child, err := parent.OpenRoot(name + string(filepath.Separator) + ".")
	if err != nil {
		return nil, err
	}
	actual, err := child.Stat(".")
	if err == nil && os.SameFile(expected, actual) {
		var current fs.FileInfo
		current, err = parent.Lstat(name)
		if err == nil && current.IsDir() && current.Mode()&fs.ModeSymlink == 0 && os.SameFile(current, actual) {
			return child, nil
		}
	}
	_ = child.Close()
	if err != nil {
		return nil, err
	}
	return nil, fs.ErrPermission
}
