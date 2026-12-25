package artifacts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"build-brief/internal/fsutil"
)

type directHint struct {
	root *os.Root
	rel  string
	info fs.FileInfo
}

// A pinned bundle's root reports its name as ".". Classify it by the hint.
type hintEntry struct {
	fs.DirEntry
	name string
}

func (e hintEntry) Name() string { return e.name }

func openHint(projectDir, resolvedPath string) *directHint {
	project, err := filepath.Abs(projectDir)
	if err != nil {
		return nil
	}
	rel, err := filepath.Rel(project, resolvedPath)
	if err != nil || !filepath.IsLocal(rel) {
		return nil
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		return nil
	}
	info, err := root.Lstat(rel)
	if err != nil && !os.IsNotExist(err) {
		// os.Root rejects absolute links. Retry a local module alias using
		// the same root and the target's project-relative spelling.
		for i := range rel {
			if rel[i] != filepath.Separator {
				continue
			}
			target, readErr := root.Readlink(rel[:i])
			if readErr != nil || !filepath.IsAbs(target) {
				continue
			}
			if filepath.Clean(target) != target {
				break
			}
			local, relErr := filepath.Rel(project, target)
			if relErr != nil || !filepath.IsLocal(local) {
				break
			}
			rel = filepath.Join(local, rel[i+1:])
			info, err = root.Lstat(rel)
			break
		}
	}
	if errors.Is(err, fs.ErrPermission) {
		if _, bundle := artifactKind(filepath.Base(rel), true); bundle {
			dir, dirErr := fsutil.OpenConfinedDirectory(root, rel)
			root.Close()
			if dirErr != nil || dir == nil {
				return nil
			}
			root, rel = dir, "."
			info, err = dir.Stat(".")
		} else {
			info, err = fsutil.StatConfinedFile(root, rel)
		}
	}
	if err != nil || info == nil || info.Mode()&fs.ModeSymlink != 0 {
		root.Close()
		return nil
	}
	return &directHint{root: root, rel: filepath.ToSlash(rel), info: info}
}

func sameHintFile(projectDir, path string, info fs.FileInfo) bool {
	hint := openHint(projectDir, path)
	if hint == nil {
		return false
	}
	defer hint.root.Close()
	return os.SameFile(hint.info, info)
}

func (h *directHint) walkDir(displayPath string, visit fs.WalkDirFunc) error {
	return fs.WalkDir(h.root.FS(), h.rel, func(path string, entry fs.DirEntry, err error) error {
		suffix := strings.TrimPrefix(path, h.rel)
		if h.rel == "." && path != "." {
			suffix = "/" + path
		}
		return visit(displayPath+filepath.FromSlash(suffix), entry, err)
	})
}
