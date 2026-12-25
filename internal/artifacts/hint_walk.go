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
		err = walkBundleDir(h.root, displayPath, entry, visit)
	}
	if err == fs.SkipDir || err == fs.SkipAll {
		return nil
	}
	return err
}

// Only "." passes through io/fs. Child names can contain arbitrary Unix bytes.
func walkBundleDir(root *os.Root, path string, entry fs.DirEntry, visit fs.WalkDirFunc) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		if err := visit(path, entry, err); err != nil {
			return err
		}
	}
	for _, child := range entries {
		next := filepath.Join(path, child.Name())
		info, err := root.Lstat(child.Name())
		if err != nil {
			if err := visit(next, child, err); err != nil && err != fs.SkipDir {
				return err
			}
			continue
		}
		item := fs.FileInfoToDirEntry(info)
		if err := visit(next, item, nil); err != nil {
			if err != fs.SkipDir {
				return err
			}
			if !item.IsDir() {
				break
			}
			continue
		}
		if !item.IsDir() {
			continue
		}
		dir, err := openBundleDirectory(root, child.Name(), info)
		if err != nil {
			err = visit(next, item, err)
		} else {
			err = walkBundleDir(dir, next, item, visit)
			_ = dir.Close()
		}
		if err != nil && err != fs.SkipDir {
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
		return child, nil
	}
	_ = child.Close()
	if err != nil {
		return nil, err
	}
	return nil, fs.ErrPermission
}
