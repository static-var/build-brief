//go:build !unix

package fsutil

import (
	"os"
	"path/filepath"
)

// OpenRelativeBuildTarget keeps the parent open and checks that the
// pathname still reaches that parent before and after opening the target.
func OpenRelativeBuildTarget(project *os.Root, parent, target string) (*os.Root, error) {
	if filepath.IsAbs(target) {
		return nil, os.ErrPermission
	}
	dir, err := project.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	pinned, err := dir.Stat(".")
	if err != nil {
		return nil, err
	}
	current := func() bool {
		info, err := os.Stat(dir.Name())
		return err == nil && os.SameFile(info, pinned)
	}
	if !current() {
		return nil, os.ErrPermission
	}
	r, err := os.OpenRoot(dir.Name() + string(filepath.Separator) + target)
	if err != nil {
		return nil, err
	}
	if !current() {
		r.Close()
		return nil, os.ErrPermission
	}
	return r, nil
}
