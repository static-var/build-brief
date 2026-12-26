package artifacts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"build-brief/internal/fsutil"
)

type buildParent struct {
	root     *os.Root
	rel      string
	info     fs.FileInfo
	borrowed bool
}

type buildParents []buildParent

func (dirs *buildParents) close() {
	for len(*dirs) != 0 {
		dirs.pop()
	}
}

func (dirs *buildParents) pop() {
	last := len(*dirs) - 1
	if parent := (*dirs)[last]; parent.rel == "." && !parent.borrowed {
		parent.root.Close()
	}
	*dirs = (*dirs)[:last]
}

// Alias verification must follow the current parent of the opened child.
func (dirs buildParents) hasCurrentParent() bool {
	child := dirs[len(dirs)-1].info
	if child == nil {
		return false
	}
	entry, _, err := dirs[len(dirs)-2].lookup(child.Name())
	return err == nil && fsutil.SameFile(entry, child)
}

// Keep the descriptor budget bounded. When reopening a deeper parent,
// verify its identity before reading any of its entries.
func (p buildParent) open() (*os.Root, error) {
	if p.rel == "." {
		return p.root.OpenRoot(".")
	}
	dir, err := fsutil.OpenConfinedDirectory(p.root, p.rel)
	if err != nil {
		return nil, err
	}
	if dir == nil {
		return nil, fs.ErrPermission
	}
	info, err := dir.Stat(".")
	if err != nil || !fsutil.SameFile(p.info, info) {
		dir.Close()
		return nil, fs.ErrPermission
	}
	return dir, nil
}

func (p buildParent) lookup(name string) (fs.FileInfo, string, error) {
	dir := p.root
	if p.rel != "." {
		var err error
		dir, err = p.open()
		if errors.Is(err, syscall.EACCES) {
			return fsutil.LookupSearchChild(p.root, p.rel, p.info, name)
		}
		if err != nil {
			return nil, "", err
		}
		defer dir.Close()
	}
	info, err := dir.Lstat(name)
	if err != nil || !isBuildRedirect(info) {
		return info, "", err
	}
	target, err := dir.Readlink(name)
	return info, target, err
}

func (dirs *buildParents) enter(name string, info fs.FileInfo) error {
	const maxParents = 16
	parent := (*dirs)[len(*dirs)-1]
	if parent.rel == "." && len(*dirs) < maxParents {
		dir, err := openBundleDirectory(parent.root, name, info)
		if err == nil {
			*dirs = append(*dirs, buildParent{root: dir, rel: ".", info: info})
			return nil
		}
		if !errors.Is(err, syscall.EACCES) {
			return err
		}
	}
	*dirs = append(*dirs, buildParent{root: parent.root, rel: filepath.Join(parent.rel, name), info: info})
	return nil
}

// A build link may select an external directory. Resolve links before parent
// steps, returning to the pinned checkout whenever the path enters it.
func (c *artifactCollector) openAbsoluteBuild(target string) (*os.Root, error) {
	if !filepath.IsAbs(target) {
		return nil, fs.ErrInvalid
	}
	return c.walkBuildPath(target, nil, false)
}

// A module path comes from the directory walk, which skips symlinks.
// Only the build link itself may select a directory outside the project.
func (c *artifactCollector) buildLinkParents(rel string) (buildParents, error) {
	parents := buildParents{{root: c.hintRoot, rel: ".", borrowed: true}}
	module := filepath.Dir(rel)
	if module == "." {
		return parents, nil
	}
	for name := range strings.SplitSeq(module, string(filepath.Separator)) {
		info, _, err := parents[len(parents)-1].lookup(name)
		if err != nil {
			parents.close()
			return nil, err
		}
		if !info.IsDir() || isBuildRedirect(info) {
			parents.close()
			return nil, fs.ErrPermission
		}
		if err := parents.enter(name, info); err != nil {
			parents.close()
			return nil, err
		}
	}
	return parents, nil
}

// An alias check must follow links to the current destination. A build
// target starts at its selected module and can use the pinned checkout.
func (c *artifactCollector) walkBuildPath(target string, from buildParents, checkAlias bool) (*os.Root, error) {
	var parents buildParents
	defer parents.close()
	parents.borrow(from)
	sep := string(filepath.Separator)
	var path string
	canonical := c.hintAlias
	if canonical == "" {
		canonical = c.hintRoot.Name()
	}
	if !checkAlias && !filepath.IsAbs(target) {
		path = canonical
		for _, parent := range from[1:] {
			path = filepath.Join(path, parent.info.Name())
		}
	}
	hops := 0
	for target != "" {
		if filepath.IsAbs(target) {
			path = filepath.VolumeName(target) + sep
			switch {
			case checkAlias && strings.EqualFold(path, from[0].root.Name()):
				parents.borrow(from[:1])
			case checkAlias && len(c.hintParents) != 0 && strings.EqualFold(path, c.hintParents[0].root.Name()):
				parents.borrow(c.hintParents[:1])
			default:
				// Own the handle for an intermediate volume until the next switch.
				parents.close()
				volume, err := openBuildVolume(path, checkAlias)
				if err != nil {
					return nil, err
				}
				parents = append(parents, buildParent{root: volume, rel: "."})
			}
			target = strings.TrimPrefix(absoluteBuildPath(target), path)
		}
		part, rest, _ := strings.Cut(target, sep)
		target = strings.TrimLeft(rest, sep)
		parent := &parents[len(parents)-1]
		switch part {
		case "", ".":
			continue
		case "..":
			if !checkAlias && path == canonical && filepath.Dir(path) != path {
				if err := parents.leaveCheckout(c); err != nil {
					return nil, fs.ErrPermission
				}
				path = filepath.Dir(path)
				continue
			}
			path = filepath.Dir(path)
			if len(parents) > 1 {
				if checkAlias && !parents.hasCurrentParent() {
					return nil, fs.ErrPermission
				}
				parents.pop()
			}
			continue
		}
		next := filepath.Join(path, part)
		local := !checkAlias && (next == canonical || next == c.hintRoot.Name())
		var info fs.FileInfo
		var link string
		if !local {
			var err error
			info, link, err = parent.lookup(part)
			if variant := c.variantOf(next); !checkAlias && variant != "" {
				switch {
				case err != nil:
					return nil, fs.ErrPermission
				case isBuildRedirect(info):
					if !c.checkoutRedirect(parents, part, info, link) {
						return nil, fs.ErrPermission
					}
					local = true
				case !info.IsDir() || !parents.verifyVariant(variant, next, c, info):
					return nil, fs.ErrPermission
				}
			}
			if err != nil {
				return nil, err
			}
		}
		if local {
			project, err := c.hintRoot.OpenRoot(".")
			if err != nil {
				return nil, err
			}
			parents = append(parents, buildParent{root: project, rel: "."})
			path = canonical
			continue
		}
		if info.IsDir() && !isBuildRedirect(info) {
			if err := parents.enter(part, info); err != nil {
				return nil, err
			}
			path = next
			continue
		}
		if link == "" {
			return nil, syscall.ENOTDIR
		}
		hops++
		if hops > 40 {
			return nil, fs.ErrPermission
		}
		target = filepath.FromSlash(link) + sep + target
	}
	return parents[len(parents)-1].open()
}

// Select physical parents at the same time as the checkout. Never reopen
// them by pathname when a later build link steps above the checkout.
func (dirs *buildParents) checkoutParents(canonical string, checkout *os.Root) error {
	dirs.close()
	volume := filepath.VolumeName(canonical) + string(filepath.Separator)
	root, err := os.OpenRoot(volume)
	if err != nil {
		return err
	}
	*dirs = append(*dirs, buildParent{root: root, rel: "."})
	parent := filepath.Dir(canonical)
	for name := range strings.SplitSeq(strings.TrimPrefix(parent, volume), string(filepath.Separator)) {
		if name == "" {
			continue
		}
		info, link, err := (*dirs)[len(*dirs)-1].lookup(name)
		if err != nil || link != "" || !info.IsDir() {
			return fs.ErrPermission
		}
		if err := dirs.enter(name, info); err != nil {
			return err
		}
	}
	pinned, err := checkout.Stat(".")
	if err != nil {
		return err
	}
	entry, _, err := (*dirs)[len(*dirs)-1].lookup(filepath.Base(canonical))
	if err != nil || !fsutil.SameFile(entry, pinned) {
		return fs.ErrPermission
	}
	return nil
}

func (dirs *buildParents) leaveCheckout(c *artifactCollector) error {
	saved := c.hintParents
	if len(saved) == 0 || !matchesRoot(c.hintRoot, c.hintAlias) {
		return fs.ErrPermission
	}
	entry, _, err := saved[len(saved)-1].lookup(filepath.Base(c.hintAlias))
	if err != nil || !sameDirectoryInfo(c.hintRoot, entry) {
		return fs.ErrPermission
	}
	dirs.pop()
	// Keep the walker's handles when it followed the physical path.
	if len(*dirs) == len(saved) && sameDirectory((*dirs)[0].root, ".", saved[0].root) &&
		slices.EqualFunc((*dirs)[1:], saved[1:], func(a, b buildParent) bool {
			return fsutil.SameFile(a.info, b.info)
		}) {
		return nil
	}
	// An alias can have entirely different ancestors.
	dirs.borrow(saved)
	return nil
}

func (dirs *buildParents) borrow(saved buildParents) {
	dirs.close()
	*dirs = append(*dirs, saved...)
	for i := range *dirs {
		(*dirs)[i].borrowed = true
	}
}

func (c *artifactCollector) checkoutRedirect(parents buildParents, name string, info fs.FileInfo, target string) bool {
	if filepath.IsAbs(target) {
		target = absoluteBuildPath(target)
	}
	if fsutil.SameFile(info, c.hintEntry) || target == c.hintRoot.Name() || target == c.hintAlias && target != "" {
		return true
	}
	return c.resolvesCheckout(parents, name)
}

func (c *artifactCollector) resolvesCheckout(parents buildParents, rel string) bool {
	dir, err := c.walkBuildPath(rel, parents, true)
	if err != nil {
		return false
	}
	defer dir.Close()
	return sameDirectory(dir, ".", c.hintRoot)
}

func (c *artifactCollector) variantOf(path string) string {
	for _, name := range []string{c.hintAlias, c.hintRoot.Name()} {
		if strings.EqualFold(name, path) {
			return name
		}
	}
	return ""
}

// Check both names under the same ancestor that selected the candidate.
func (dirs buildParents) verifyVariant(original, other string, c *artifactCollector, candidate fs.FileInfo) bool {
	project := c.hintRoot
	if pinned, err := project.Stat("."); err == nil && fsutil.SameFile(pinned, candidate) {
		return true
	}
	owner := original
	i := len(dirs) - 1
	for filepath.Dir(original) != filepath.Dir(other) {
		a, b := filepath.Dir(original), filepath.Dir(other)
		if a == original || b == other || i == 0 {
			return false
		}
		original, other = a, b
		i--
	}
	common, err := dirs[i].open()
	if err != nil {
		return false
	}
	defer common.Close()
	rel, err := filepath.Rel(filepath.Dir(original), owner)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	if !sameDirectory(common, rel, project) && !c.resolvesCheckout(dirs[:i+1], rel) {
		return false
	}
	dir, err := common.Open(".")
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
