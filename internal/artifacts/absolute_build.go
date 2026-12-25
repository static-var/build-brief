package artifacts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"build-brief/internal/fsutil"
)

type buildParent struct {
	root *os.Root
	rel  string
}

type buildParents []buildParent

func (dirs *buildParents) close() {
	for _, parent := range *dirs {
		parent.root.Close()
	}
	*dirs = nil
}

func (dirs *buildParents) up() {
	last := len(*dirs) - 1
	parent := &(*dirs)[last]
	if parent.rel != "." {
		parent.rel = filepath.Dir(parent.rel)
	} else if last > 0 {
		parent.root.Close()
		*dirs = (*dirs)[:last]
	}
}

// Keep deep or search-only paths relative to the last open handle.
func (dirs *buildParents) enter(child string, info fs.FileInfo) error {
	const maxParents = 16
	parent := &(*dirs)[len(*dirs)-1]
	if parent.rel == "." && len(*dirs) < maxParents {
		dir, err := openBundleDirectory(parent.root, child, info)
		if err == nil {
			*dirs = append(*dirs, buildParent{dir, "."})
			return nil
		}
		if !errors.Is(err, syscall.EACCES) {
			return err
		}
	}
	parent.rel = child
	return nil
}

// A build link may select an external directory. Resolve links before parent
// steps, returning to the pinned checkout whenever the path enters it.
func (c *artifactCollector) openAbsoluteBuild(target string) (*os.Root, error) {
	if !filepath.IsAbs(target) {
		return nil, fs.ErrInvalid
	}
	var parents buildParents
	defer parents.close()
	sep := string(filepath.Separator)
	var path string
	hops := 0
	for target != "" {
		if filepath.IsAbs(target) {
			parents.close()
			path = filepath.VolumeName(target) + sep
			volume, err := os.OpenRoot(path)
			if err != nil {
				return nil, err
			}
			parents = append(parents, buildParent{volume, "."})
			target = strings.TrimPrefix(absoluteBuildPath(target), path)
		}
		part, rest, _ := strings.Cut(target, sep)
		target = strings.TrimLeft(rest, sep)
		parent := &parents[len(parents)-1]
		switch part {
		case "", ".":
			continue
		case "..":
			path = filepath.Dir(path)
			parents.up()
			continue
		}
		next := filepath.Join(path, part)
		local, err := c.checkoutAt(next)
		if err != nil {
			return nil, err
		}
		if local && (c.hintAlias == "" || strings.EqualFold(next, c.hintAlias)) {
			project, err := c.hintRoot.OpenRoot(".")
			if err != nil {
				return nil, err
			}
			parents = append(parents, buildParent{project, "."})
			path = next
			continue
		}
		child := filepath.Join(parent.rel, part)
		link := c.hintAlias
		if !local {
			info, err := fsutil.LstatConfined(parent.root, child)
			if err != nil {
				return nil, err
			}
			if info.IsDir() {
				path = next
				if err := parents.enter(child, info); err != nil {
					return nil, err
				}
				continue
			}
			if info.Mode()&fs.ModeSymlink == 0 {
				return nil, syscall.ENOTDIR
			}
			link, err = fsutil.ReadlinkConfined(parent.root, child)
			if err != nil {
				return nil, err
			}
		}
		hops++
		if hops > 40 {
			return nil, fs.ErrPermission
		}
		target = filepath.FromSlash(link) + sep + target
	}
	last := parents[len(parents)-1]
	return fsutil.OpenConfinedDirectory(last.root, last.rel)
}

// A case variant can be a distinct tree even when its leaf name matches.
// Accept it only while the original checkout can still be verified.
func (c *artifactCollector) checkoutAt(path string) (bool, error) {
	for _, name := range []string{c.hintRoot.Name(), c.hintAlias} {
		if !strings.EqualFold(name, path) {
			continue
		}
		if name == path || matchesRoot(c.hintRoot, path) {
			return true, nil
		}
		if !matchesRoot(c.hintRoot, name) || !distinctBuildNames(name, path) {
			return false, fs.ErrPermission
		}
	}
	return false, nil
}

// Prove the first different component names two entries in the same
// directory. Two successive stats can instead see a rename on one entry.
func distinctBuildNames(original, other string) bool {
	for filepath.Dir(original) != filepath.Dir(other) {
		a, b := filepath.Dir(original), filepath.Dir(other)
		if a == original || b == other {
			return false
		}
		original, other = a, b
	}
	dir, err := os.Open(filepath.Dir(original) + string(filepath.Separator) + ".")
	if err != nil {
		return false
	}
	defer dir.Close()
	original, other = filepath.Base(original), filepath.Base(other)
	var foundOriginal, foundOther bool
	for {
		names, err := dir.Readdirnames(128)
		for _, name := range names {
			foundOriginal = foundOriginal || name == original
			foundOther = foundOther || name == other
		}
		if foundOriginal && foundOther {
			return true
		}
		if err != nil {
			return false
		}
	}
}
