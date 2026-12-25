package artifacts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"build-brief/internal/fsutil"
)

type directHint struct {
	root    *os.Root
	info    fs.FileInfo
	openErr error
}

func (h *directHint) close() {
	if h.root != nil {
		_ = h.root.Close()
	}
}

// A pinned bundle's root reports its name as ".". Classify it by the hint.
type hintEntry struct {
	fs.DirEntry
	name string
}

func (e hintEntry) Name() string { return e.name }

func (c *artifactCollector) pinHints() {
	project, err := filepath.Abs(c.projectDir)
	if err == nil {
		c.hintRoot, err = os.OpenRoot(project)
	}
	if err != nil {
		c.addError(c.projectDir, err)
	}
}

func (c *artifactCollector) closeHints() {
	if c.hintRoot != nil {
		_ = c.hintRoot.Close()
	}
}

func (c *artifactCollector) openHint(resolvedPath string) *directHint {
	root := c.hintRoot
	if root == nil {
		return nil
	}
	rel, err := filepath.Rel(root.Name(), resolvedPath)
	if err != nil || !filepath.IsLocal(rel) {
		return nil
	}
	info, err := root.Lstat(rel)
	for hops := 0; err != nil && !os.IsNotExist(err) && hops < 40; hops++ {
		next, ok := rewriteAbsoluteAlias(root, rel)
		if !ok || next == rel {
			break
		}
		rel = next
		info, err = root.Lstat(rel)
	}
	if errors.Is(err, fs.ErrPermission) {
		if _, bundle := artifactKind(filepath.Base(rel), true); bundle {
			dir, dirErr := fsutil.OpenConfinedDirectory(root, rel)
			if dirErr != nil || dir == nil {
				return nil
			}
			info, err = dir.Stat(".")
			if err != nil {
				dir.Close()
				return nil
			}
			return &directHint{root: dir, info: info}
		}
		info, err = fsutil.StatConfinedFile(root, rel)
	}
	if err != nil || info == nil || info.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	h := &directHint{info: info}
	if info.IsDir() {
		h.root, h.openErr = openBundleDirectory(root, rel, info)
	}
	return h
}

// os.Root rejects absolute links. Translate one verified local target at a
// time, leaving all subsequent lookups relative to the same project handle.
func rewriteAbsoluteAlias(root *os.Root, rel string) (string, bool) {
	for i := range rel {
		if rel[i] != filepath.Separator {
			continue
		}
		target, err := root.Readlink(rel[:i])
		if err != nil || !filepath.IsAbs(target) {
			continue
		}
		if filepath.Clean(target) != target {
			break
		}
		local, err := filepath.Rel(root.Name(), target)
		if err != nil || !filepath.IsLocal(local) {
			break
		}
		return filepath.Join(local, rel[i+1:]), true
	}
	return "", false
}

func (c *artifactCollector) sameHintFile(path string, info fs.FileInfo) bool {
	hint := c.openHint(path)
	if hint == nil {
		return false
	}
	defer hint.close()
	return os.SameFile(hint.info, info)
}
