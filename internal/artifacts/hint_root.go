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

type rootedArtifactEntry struct {
	hintEntry
	hint *directHint
}

type linkedBuildRoot struct {
	projectPath string
	dir         string
	root        *os.Root
}

// A standard build directory can point to a separate output volume.
// Only the ordinary scanner can use that link, never a log hint.
func (c *artifactCollector) bindBuildLink(buildDir string) (func(), bool) {
	if c.hintRoot == nil || filepath.Base(buildDir) != "build" {
		return nil, true
	}
	rel, err := filepath.Rel(c.projectDir, buildDir)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, false
	}
	target, err := c.hintRoot.Readlink(rel)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			c.addError(buildDir, fs.ErrPermission)
			return nil, false
		}
		return nil, true
	}
	link, err := openBuildLink(c.hintRoot, rel, target)
	if err != nil {
		if !os.IsNotExist(err) && !errors.Is(err, syscall.ENOTDIR) {
			c.addError(buildDir, errors.New("could not verify linked build directory"))
		}
		return nil, false
	}
	link.dir = buildDir
	c.linkedBuild = link
	return func() {
		c.linkedBuild = nil
		_ = link.root.Close()
	}, true
}

// Resolve the link text once. The build link itself can change mid-scan.
func openBuildLink(project *os.Root, rel, target string) (*linkedBuildRoot, error) {
	parent := filepath.Dir(rel)
	sep := string(filepath.Separator)
	name := target
	if filepath.IsAbs(target) {
		// Keep parent steps intact until the kernel has followed any links.
		base := strings.TrimSuffix(project.Name(), sep) + sep
		if target == project.Name() || strings.HasPrefix(target, base) || filepath.Separator == '\\' && len(target) >= len(base) && strings.EqualFold(target[:len(base)], base) {
			name = "."
			if len(target) > len(base) {
				name += sep + strings.TrimLeft(target[len(base):], sep)
			}
			if up, err := filepath.Rel(parent, "."); err == nil && up != "." {
				name = up + sep + name
			}
		}
	}
	var dir *os.Root
	var err error
	if filepath.IsAbs(name) {
		dir, err = os.OpenRoot(name + sep + ".")
	} else {
		local := parent + sep + name
		dir, err = project.OpenRoot(local + sep + ".")
		if err != nil {
			dir, err = fsutil.OpenRelativeBuildTarget(project, parent, name)
		}
		target = project.Name() + sep + local
	}
	if err != nil {
		return nil, err
	}
	if dir == nil {
		return nil, fs.ErrPermission
	}
	link := &linkedBuildRoot{root: dir}
	// A checkout alias can spell a local target as external or vice versa.
	// Use the checkout for sibling aliases only after checking the identity.
	if local, ok := directoryWithin(project, target); ok && sameDirectory(project, local, dir) {
		link.projectPath = local
	}
	return link, nil
}

func sameDirectory(parent *os.Root, rel string, dir *os.Root) bool {
	info, err := parent.Stat(rel)
	if err != nil {
		return false
	}
	actual, err := dir.Stat(".")
	return err == nil && os.SameFile(info, actual)
}

// Match an absolute alias to the actual root, including a root opened via
// /dev/fd whose Name is unrelated to the build's path on disk.
func directoryWithin(root *os.Root, target string) (string, bool) {
	if rel, err := filepath.Rel(root.Name(), target); err == nil && filepath.IsLocal(rel) && !strings.HasPrefix(root.Name(), "/dev/fd/") {
		if info, err := root.Stat(rel); err == nil && info.IsDir() {
			return rel, true
		}
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", false
	}
	pinned, err := root.Stat(".")
	if err != nil {
		return "", false
	}
	for parent := resolved; ; parent = filepath.Dir(parent) {
		info, err := os.Stat(parent)
		if err != nil {
			return "", false
		}
		if os.SameFile(pinned, info) {
			rel, err := filepath.Rel(parent, resolved)
			return rel, err == nil && filepath.IsLocal(rel)
		}
		if parent == filepath.Dir(parent) {
			return "", false
		}
	}
}

// Keep the full checkout available to links between sibling output folders.
// Only an external build uses its own directory as the lookup boundary.
func (c *artifactCollector) artifactLocation(path string) (*os.Root, string, error) {
	base := c.projectDir
	link := c.linkedBuild
	if link != nil {
		base = link.dir
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, "", fs.ErrPermission
	}
	if link == nil {
		return c.hintRoot, rel, nil
	}
	if link.projectPath != "" && sameDirectory(c.hintRoot, link.projectPath, link.root) {
		return c.hintRoot, filepath.Join(link.projectPath, rel), nil
	}
	return link.root, rel, nil
}

func (c *artifactCollector) addWalkError(rootDir, path string, err error) {
	if c.hintRoot != nil {
		root, rel, lookupErr := c.artifactLocation(path)
		if lookupErr == nil {
			_, lookupErr = root.Lstat(rel)
		}
		if lookupErr != nil {
			c.addError(rootDir, errors.New("could not verify output directory"))
			return
		}
	}
	c.addError(path, err)
}

func (c *artifactCollector) rootedEntry(path string, entry fs.DirEntry) (*rootedArtifactEntry, error) {
	if c.hintRoot == nil || entry.Type()&fs.ModeSymlink != 0 {
		return nil, nil
	}
	if _, ok := artifactKind(entry.Name(), entry.IsDir()); !ok {
		return nil, nil
	}
	root, rel, err := c.artifactLocation(path)
	if err != nil {
		return nil, err
	}
	h := openRootedArtifact(root, rel)
	if h == nil {
		return nil, errors.New("could not verify artifact in the selected project")
	}
	if h.info.IsDir() != entry.IsDir() {
		h.close()
		return nil, errors.New("artifact type changed during discovery")
	}
	return &rootedArtifactEntry{hintEntry{fs.FileInfoToDirEntry(h.info), entry.Name()}, h}, nil
}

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

// The walk uses the project name. Hints use the pinned project. Never
// publish their combined results after a checkout replacement.
func (c *artifactCollector) finishScan() ScanMetadata {
	if c.hintRoot != nil {
		pinned, pinErr := c.hintRoot.Stat(".")
		current, err := os.Stat(c.hintRoot.Name())
		if pinErr != nil || err != nil || !os.SameFile(pinned, current) {
			c.rootChanged = true
			c.artifacts = nil
			c.metadata = ScanMetadata{
				Truncated:         true,
				HintsTruncated:    c.metadata.HintsTruncated,
				SnapshotTruncated: c.metadata.SnapshotTruncated,
			}
			c.addError(c.projectDir, errors.New("project directory changed during artifact discovery"))
		}
	}
	return c.finish()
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
	return openRootedArtifact(root, rel)
}

func statRootedOutput(root *os.Root, rel string) (string, fs.FileInfo, error) {
	info, err := root.Lstat(rel)
	for hops := 0; err != nil && !os.IsNotExist(err) && hops < 40; hops++ {
		next, ok := rewriteAbsoluteAlias(root, rel)
		if !ok || next == rel {
			break
		}
		rel = next
		info, err = root.Lstat(rel)
	}
	return rel, info, err
}

func openRootedArtifact(root *os.Root, rel string) *directHint {
	rel, info, err := statRootedOutput(root, rel)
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
		local, ok := directoryWithin(root, target)
		if !ok {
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
	return fsutil.SameFile(hint.info, info)
}

func (c *artifactCollector) canClaimResolvedHint(path string, info fs.FileInfo) bool {
	if c.coveredHints[path] {
		return false
	}
	for existing, covered := range c.coveredHints {
		if !covered || existing == path || !strings.EqualFold(existing, path) {
			continue
		}
		if len(c.scope) > 0 && !c.matchesScope(Artifact{Path: relativeArtifactPath(c.projectDir, existing)}) {
			continue
		}
		if c.sameHintFile(existing, info) {
			return false
		}
	}
	for _, claimed := range c.claimedHints {
		if claimed.path == path {
			return false
		}
		if strings.EqualFold(claimed.path, path) && claimed.info != nil && info != nil && fsutil.SameFile(claimed.info, info) {
			return false
		}
	}
	return true
}
