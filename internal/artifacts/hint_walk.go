package artifacts

import (
	"io/fs"
	"os"
	"path/filepath"
)

func (h *directHint) walkDir(displayPath string, visit fs.WalkDirFunc) error {
	entry := hintEntry{fs.FileInfoToDirEntry(h.info), filepath.Base(displayPath)}
	err := visit(displayPath, entry, h.openErr)
	if h.openErr == nil && err == nil {
		err = walkBundleDir(h.root, ".", displayPath, entry, visit)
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

// Close each directory before descending. Only "." passes through io/fs,
// so native Unix names remain valid even when they contain non-UTF-8 bytes.
func readBundleChildren(root *os.Root, rel string, entry fs.DirEntry) ([]bundleChild, error) {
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
	entries, readErr := fs.ReadDir(dir.FS(), ".")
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

func walkBundleDir(root *os.Root, rel, path string, entry fs.DirEntry, visit fs.WalkDirFunc) error {
	children, err := readBundleChildren(root, rel, entry)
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
		if err := walkBundleDir(root, childRel, next, item, visit); err != nil && err != fs.SkipDir {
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

func (h *directHint) openedBundle(base, path string, entry fs.DirEntry) (*rootedArtifactEntry, error) {
	if _, ok := artifactKind(entry.Name(), true); !ok {
		return nil, nil
	}
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return nil, err
	}
	info, err := entry.Info()
	if err != nil {
		return nil, err
	}
	dir, err := openBundleDirectory(h.root, rel, info)
	bundle := &directHint{root: dir, info: info, openErr: err}
	return &rootedArtifactEntry{hintEntry{entry, entry.Name()}, bundle}, nil
}
