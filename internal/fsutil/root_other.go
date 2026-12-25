//go:build !unix

package fsutil

import (
	"os"
	"path/filepath"
	"strings"
)

// OpenConfinedDirectory checks and pins each component before using it
// as a parent. OpenRoot on its own follows links within the project.
func OpenConfinedDirectory(project *os.Root, rel string) (*os.Root, error) {
	if !filepath.IsLocal(rel) || rel != filepath.Clean(rel) {
		return nil, os.ErrPermission
	}
	parent := project
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		next, err := openDirectoryChild(parent, part)
		if parent != project {
			_ = parent.Close()
		}
		if next == nil {
			return nil, err
		}
		parent = next
	}
	return parent, nil
}

func openDirectoryChild(parent *os.Root, name string) (*os.Root, error) {
	expected, err := parent.Lstat(name)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !expected.IsDir() || expected.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return nil, nil
	}
	child, err := parent.OpenRoot(name)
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
	return nil, os.ErrPermission
}
