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
func (c *artifactCollector) bindBuildLink(buildDir string) func() {
	if c.hintRoot == nil || filepath.Base(buildDir) != "build" {
		return nil
	}
	rel, err := filepath.Rel(c.projectDir, buildDir)
	if err != nil || !filepath.IsLocal(rel) {
		return nil
	}
	target, err := c.hintRoot.Readlink(rel)
	if err != nil {
		return nil
	}
	link := &linkedBuildRoot{dir: buildDir}
	sep := string(filepath.Separator)
	if !filepath.IsAbs(target) {
		link.root, err = c.hintRoot.OpenRoot(rel + sep + ".")
		if err == nil {
			link.projectPath = rel
		} else {
			link.root, err = fsutil.OpenRelativeBuildTarget(c.hintRoot, filepath.Dir(rel), target)
		}
	} else if local, relErr := filepath.Rel(c.hintRoot.Name(), target); relErr == nil && filepath.IsLocal(local) && target == filepath.Clean(target) {
		link.projectPath = local
		link.root, err = c.hintRoot.OpenRoot(local + sep + ".")
	} else {
		link.root, err = os.OpenRoot(target + sep + ".")
	}
	if err != nil || link.root == nil {
		return nil
	}
	c.linkedBuild = link
	return func() {
		c.linkedBuild = nil
		_ = link.root.Close()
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
	if link.projectPath != "" {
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

func openRootedArtifact(root *os.Root, rel string) *directHint {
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
