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
	if err := checkDirectoryChild(parent, child, name, expected); err != nil {
		_ = child.Close()
		return nil, err
	}
	return child, nil
}

func checkDirectoryChild(parent, child *os.Root, name string, expected os.FileInfo) error {
	actual, err := child.Stat(".")
	if err != nil {
		return err
	}
	// Windows Lstat opens the entry itself, even if a new link now points
	// to the same directory that we opened.
	entry, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if !entry.IsDir() || entry.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || !os.SameFile(expected, actual) || !os.SameFile(entry, actual) {
		return os.ErrPermission
	}
	return nil
}

// Without search handles, reject an unverified parent.
func OpenSearchChild(project *os.Root, rel, name string, expected os.FileInfo) (*os.Root, error) {
	return nil, os.ErrPermission
}
