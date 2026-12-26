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
	file    *os.File
	root    *os.Root
	info    fs.FileInfo
	openErr error
}

func (h *directHint) close() {
	if h.file != nil {
		_ = h.file.Close()
	}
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
	search      *fsutil.SearchDirectory
	aliases     []string
	parents     map[string]outputParent
	projectPath string
	projectLink string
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
	entry, err := c.hintRoot.Lstat(rel)
	if err != nil || !isBuildRedirect(entry) {
		if errors.Is(err, fs.ErrPermission) {
			c.addError(buildDir, fs.ErrPermission)
			return nil, false
		}
		return nil, true
	}
	link, err := c.readBuildLink(rel)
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
		link.close()
	}, true
}

// Ignore repeated separators and dots when comparing an absolute build
// link to the checkout. Only the filesystem can resolve a parent step.
func absoluteBuildPath(target string) string {
	sep := string(filepath.Separator)
	target = filepath.FromSlash(target)
	volume := filepath.VolumeName(target)
	parts := strings.Split(target[len(volume):], sep)
	kept := parts[:0]
	for _, part := range parts {
		if part != "" && part != "." {
			kept = append(kept, part)
		}
	}
	return volume + sep + strings.Join(kept, sep)
}

// Match whole components without cleaning parent steps in the suffix.
func buildPrefix(target, name string) (string, bool) {
	if name == "" {
		return "", false
	}
	sep := string(filepath.Separator)
	base := strings.TrimSuffix(name, sep)
	if strings.HasPrefix(target, base) && (len(target) == len(base) || target[len(base)] == filepath.Separator) {
		return base, true
	}
	// Folded names can have different byte lengths.
	remaining := strings.Count(base, sep)
	for i, ch := range target {
		if ch == filepath.Separator {
			if remaining == 0 {
				target = target[:i]
				break
			}
			remaining--
		}
	}
	return target, strings.EqualFold(target, base)
}

func buildSuffix(root *os.Root, target string, names ...string) (string, bool) {
	for _, name := range names {
		prefix, ok := buildPrefix(target, name)
		if !ok {
			continue
		}
		if prefix == strings.TrimSuffix(name, string(filepath.Separator)) || matchesRoot(root, prefix) {
			return "." + target[len(prefix):], true
		}
	}
	return "", false
}

func (c *artifactCollector) readBuildLink(rel string) (*linkedBuildRoot, error) {
	parents, err := c.buildLinkParents(rel)
	if err != nil {
		return nil, err
	}
	defer parents.close()
	_, target, err := parents[len(parents)-1].lookup(filepath.Base(rel))
	if err != nil {
		return nil, err
	}
	if target == "" {
		return nil, fs.ErrPermission
	}
	return c.resolveBuildLink(rel, target, parents)
}

func (c *artifactCollector) resolveBuildLink(rel, target string, parents buildParents) (*linkedBuildRoot, error) {
	project := c.hintRoot
	sep := string(filepath.Separator)
	var dir *os.Root
	var err error
	if filepath.IsAbs(target) {
		target = absoluteBuildPath(target)
		if local, ok := buildSuffix(project, target, project.Name(), c.hintAlias); ok {
			dir, err = project.OpenRoot(local + sep + ".")
		}
		if dir == nil {
			dir, err = c.openAbsoluteBuild(target)
		}
	} else {
		target = filepath.FromSlash(target)
		parent := parents[len(parents)-1]
		if parent.rel == "." {
			dir, err = parent.root.OpenRoot(target + sep + ".")
		}
		if dir == nil {
			dir, err = c.walkBuildPath(target, parents, false)
		}
		target = filepath.Join(project.Name(), filepath.Dir(rel)) + sep + target
	}
	if err != nil {
		return nil, err
	}
	if dir == nil {
		return nil, fs.ErrPermission
	}
	link := &linkedBuildRoot{root: dir, projectLink: rel}
	// An output may point back through the original build link.
	for _, checkout := range []string{project.Name(), c.hintAlias} {
		if checkout != "" {
			link.aliases = append(link.aliases, filepath.Join(checkout, rel))
		}
	}
	// Only the explicit build link can select a separate output volume.
	// Record its verified names before processing any output aliases.
	real, _ := filepath.EvalSymlinks(target)
	via, _ := os.Readlink(target)
	for _, candidate := range []string{real, filepath.Clean(target), via} {
		if !filepath.IsAbs(candidate) {
			continue
		}
		if link.projectPath == "" {
			if local, ok := localAlias(candidate, project.Name(), c.hintAlias); ok && sameDirectory(project, local, dir) {
				link.projectPath = local
			}
		}
		if matchesRoot(dir, candidate) {
			link.aliases = append(link.aliases, candidate)
		}
	}
	probe := artifactCollector{hintRoot: project, hintAlias: c.hintAlias, linkedBuild: link}
	probe.bindOutputParents()
	return link, nil
}

func matchesRoot(root *os.Root, path string) bool {
	actual, err := os.Stat(path)
	if err != nil {
		return false
	}
	expected, err := root.Stat(".")
	return err == nil && os.SameFile(expected, actual)
}

func resolvedRootName(root *os.Root, name string) string {
	resolved, err := filepath.EvalSymlinks(name)
	if err == nil && matchesRoot(root, resolved) {
		return resolved
	}
	return ""
}

func sameDirectory(parent *os.Root, rel string, dir *os.Root) bool {
	info, err := parent.Stat(rel)
	if err != nil {
		return false
	}
	return sameDirectoryInfo(dir, info)
}

// Only compare path components here. An absolute target from a hint must
// never trigger a filesystem lookup outside the selected directory.
func localAlias(target string, bases ...string) (string, bool) {
	if !filepath.IsAbs(target) || filepath.Clean(target) != target {
		return "", false
	}
	for _, base := range bases {
		if base == "" {
			continue
		}
		if rel, err := filepath.Rel(base, target); err == nil && filepath.IsLocal(rel) {
			return rel, true
		}
	}
	return "", false
}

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

	first, rest, found := strings.Cut(rel, string(filepath.Separator))
	if parent, ok := link.parents[first]; found && ok {
		if parent.children != nil {
			name, suffix, _ := strings.Cut(rest, string(filepath.Separator))
			child, ok := parent.children[name]
			if !ok {
				return nil, "", fs.ErrPermission
			}
			if child == nil {
				return nil, "", fs.ErrNotExist
			}
			return child, filepath.Clean(suffix), nil
		}
		if parent.err != nil {
			return nil, "", parent.err
		}
		return parent.root, filepath.Join(parent.rel, rest), nil
	}
	return link.root, rel, nil
}

func (link *linkedBuildRoot) close() {
	if link.search != nil {
		link.search.Close()
	}
	for _, p := range link.parents {
		for _, child := range p.children {
			if child != nil {
				child.Close()
			}
		}
		if p.pinned {
			p.root.Close()
		}
	}
	if link.root != nil {
		link.root.Close()
	}
}

type outputParent struct {
	children map[string]*os.Root
	pinned   bool
	root     *os.Root
	rel      string
	err      error
}

// Bind intermediate links once, including failed resolutions. No later
// lookup should consult a replacement outputs or tmp link.
func (c *artifactCollector) bindOutputParents() {
	link := c.linkedBuild
	link.parents = make(map[string]outputParent, 2)
	for _, name := range []string{"outputs", "tmp"} {
		p := c.resolveOutputParent(name)
		if p.err == nil && p.root != nil && p.rel != "." {
			expected, statErr := fsutil.LstatConfined(p.root, p.rel)
			dir, err := fsutil.OpenConfinedDirectory(p.root, p.rel)
			switch {
			case dir != nil && sameDirectoryInfo(dir, expected):
				p = outputParent{root: dir, rel: ".", pinned: true}
			case statErr == nil && errors.Is(err, syscall.EACCES):
				p = p.pinChildren(name, expected)
			default:
				if dir != nil {
					dir.Close()
				}
				p = outputParent{err: fs.ErrPermission}
			}
		}
		link.parents[name] = p
	}
}

func sameDirectoryInfo(dir *os.Root, expected fs.FileInfo) bool {
	info, err := dir.Stat(".")
	return err == nil && expected != nil && fsutil.SameFile(info, expected)
}

// A search-only directory cannot become an os.Root. Bind its readable
// children now and check their parent through the opened handles.
func (p outputParent) pinChildren(name string, expected fs.FileInfo) outputParent {
	children := make(map[string]*os.Root)
	pin := func(child string) {
		dir, err := fsutil.OpenSearchChild(p.root, p.rel, child, expected)
		if err == nil {
			children[child] = dir
		}
	}
	if name == "tmp" {
		pin("kotlin-classes")
	} else {
		for _, root := range artifactRoots {
			if len(root.parts) == 2 && root.parts[0] == name {
				pin(root.parts[1])
			}
		}
	}
	return outputParent{children: children}
}

func (c *artifactCollector) resolveOutputParent(name string) outputParent {
	link := c.linkedBuild
	if link.search != nil {
		target, err := link.search.Readlink(name)
		if errors.Is(err, syscall.EINVAL) || errors.Is(err, fs.ErrPermission) {
			// OpenDir verifies a direct child even without a search handle.
			return outputParent{rel: name}
		}
		if err != nil {
			return outputParent{err: err}
		}
		root, dir, err := c.resolveOutputDir(target)
		return outputParent{root: root, rel: dir, err: err}
	}
	target, err := link.root.Readlink(name)
	if err != nil {
		if os.IsNotExist(err) {
			return outputParent{err: fs.ErrNotExist}
		}
		info, statErr := link.root.Lstat(name)
		if statErr != nil || isBuildRedirect(info) {
			return outputParent{err: fs.ErrPermission}
		}
		if !info.IsDir() {
			return outputParent{err: fs.ErrNotExist}
		}
		return outputParent{root: link.root, rel: name}
	}
	root, dir, err := c.resolveOutputDir(target)
	return outputParent{root: root, rel: dir, err: err}
}

// Compare the two spellings to each other. After a rename neither one
// need point to the original build, but they can still name the same entry.
func (c *artifactCollector) isSelectedBuild(path string) bool {
	link := c.linkedBuild
	for _, name := range []string{link.projectPath, link.projectLink} {
		if name == path {
			return true
		}
		if !strings.EqualFold(name, path) {
			continue
		}
		a, err := fsutil.LstatConfined(c.hintRoot, name)
		if err != nil {
			continue
		}
		b, err := fsutil.LstatConfined(c.hintRoot, path)
		if err == nil && fsutil.SameFile(a, b) {
			return true
		}
	}
	return false
}

// Resolve only the intermediate directory link. Follow a link before its
// parent step, and switch back to the selected build whenever we enter it.
func (c *artifactCollector) resolveOutputDir(target string) (*os.Root, string, error) {
	link := c.linkedBuild
	root, dir := c.hintRoot, "."
	if link != nil {
		root = link.root
	}
	hops := 0
	var resolve func(string) error
	resolve = func(path string) error {
		hops++
		if hops > 40 {
			return fs.ErrPermission
		}
		if filepath.IsAbs(path) {
			path = absoluteBuildPath(path)
			if link == nil {
				rel, ok := buildSuffix(c.hintRoot, path, c.hintRoot.Name(), c.hintAlias)
				if !ok {
					return fs.ErrPermission
				}
				root, dir, path = c.hintRoot, ".", rel
			} else if rel, ok := buildSuffix(link.root, path, link.aliases...); ok {
				root, dir, path = link.root, ".", rel
			} else if rel, ok := buildSuffix(c.hintRoot, path, c.hintRoot.Name(), c.hintAlias); ok && link.projectPath != "" {
				root, dir, path = c.hintRoot, ".", rel
			} else {
				return fs.ErrPermission
			}
		}
		for part := range strings.SplitSeq(filepath.FromSlash(path), string(filepath.Separator)) {
			switch part {
			case "", ".":
				continue
			case "..":
				if dir != "." {
					dir = filepath.Dir(dir)
				} else if link != nil && root == link.root && link.projectPath != "" && link.projectPath != "." {
					root, dir = c.hintRoot, filepath.Dir(link.projectPath)
				} else {
					return fs.ErrPermission
				}
				continue
			}
			next := filepath.Join(dir, part)
			if link != nil && root == c.hintRoot && c.isSelectedBuild(next) {
				root, dir = link.root, "."
				continue
			}
			var info fs.FileInfo
			var err error
			if root == nil {
				info, err = link.search.Lstat(next)
			} else {
				info, err = fsutil.LstatConfined(root, next)
			}
			if err != nil {
				return err
			}
			if info.IsDir() {
				dir = next
				continue
			}
			if info.Mode()&fs.ModeSymlink == 0 {
				return syscall.ENOTDIR
			}
			var to string
			if root == nil {
				to, err = link.search.Readlink(next)
			} else {
				to, err = fsutil.ReadlinkConfined(root, next)
			}
			if err != nil {
				return err
			}
			if err := resolve(to); err != nil {
				return err
			}
		}
		return nil
	}
	err := resolve(target)
	// Keep the target's private path out of scan diagnostics.
	if e, ok := err.(*fs.PathError); ok {
		err = e.Err
	}
	return root, dir, err
}

func (c *artifactCollector) addWalkError(rootDir, path string, err error) {
	if c.hintRoot != nil {
		root, rel, lookupErr := c.artifactLocation(path)
		if lookupErr == nil {
			if root == nil {
				_, lookupErr = c.linkedBuild.search.Lstat(rel)
			} else {
				_, lookupErr = root.Lstat(rel)
			}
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
	if root == nil {
		// A changed alias no longer names the directory we enumerated.
		return nil, fs.ErrPermission
	}
	h, _ := c.openRootedArtifact(root, rel)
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
		if err == nil {
			c.hintAlias = resolvedRootName(c.hintRoot, project)
			if c.hintAlias != "" {
				if err := c.hintParents.checkoutParents(c.hintAlias, c.hintRoot); err != nil {
					c.hintParents.close()
				}
			}
			if c.hintAlias != "" && c.hintAlias != project {
				if entry, e := os.Lstat(project); e == nil && isBuildRedirect(entry) && matchesRoot(c.hintRoot, project) {
					c.hintEntry = entry
				}
			}
		}
	}
	if err != nil {
		c.addError(c.projectDir, err)
	}
}

func (c *artifactCollector) closeHints() {
	c.hintParents.close()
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
	hint, err := c.lookupHint(resolvedPath)
	if err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return hint
	}
	_, bundle := artifactKind(filepath.Base(resolvedPath), true)
	if !bundle || !c.matchesScope(Artifact{Path: relativeArtifactPath(c.projectDir, resolvedPath)}) {
		return nil
	}
	// Suppress duplicate diagnostics without claiming an unverified artifact.
	if c.failedHints == nil {
		c.failedHints = make(map[string]fs.FileInfo)
	}
	info, reported := c.failedHints[resolvedPath]
	if failure, ok := err.(*bundleOpenError); ok {
		info = failure.info
	}
	c.failedHints[resolvedPath] = info
	if reported {
		return nil
	}
	if info != nil {
		for name, previous := range c.failedHints {
			if name != resolvedPath && strings.EqualFold(name, resolvedPath) && fsutil.SameFile(previous, info) {
				return nil
			}
		}
	}
	c.addError(resolvedPath, err)
	return nil
}

func (c *artifactCollector) lookupHint(resolvedPath string) (*directHint, error) {
	root := c.hintRoot
	if root == nil {
		return nil, nil
	}
	rel, err := filepath.Rel(root.Name(), resolvedPath)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, nil
	}
	return c.openRootedArtifact(root, rel)
}

func (c *artifactCollector) statRootedOutput(root *os.Root, rel string) (string, fs.FileInfo, error) {
	info, err := root.Lstat(rel)
	for hops := 0; err != nil && !os.IsNotExist(err) && hops < 40; hops++ {
		next, ok := c.rewriteAbsoluteAlias(root, rel)
		if !ok || next == rel {
			break
		}
		rel = next
		info, err = root.Lstat(rel)
	}
	return rel, info, err
}

func (c *artifactCollector) openRootedArtifact(root *os.Root, rel string) (*directHint, error) {
	rel, info, err := c.statRootedOutput(root, rel)
	if errors.Is(err, fs.ErrPermission) {
		if _, bundle := artifactKind(filepath.Base(rel), true); bundle {
			dir, dirErr := fsutil.OpenConfinedDirectory(root, rel)
			if dirErr != nil || dir == nil {
				return nil, dirErr
			}
			info, err = dir.Stat(".")
			if err != nil {
				dir.Close()
				return nil, err
			}
			return &directHint{root: dir, info: info}, nil
		}
		info, err = fsutil.StatConfinedFile(root, rel)
	}
	if err != nil {
		// A rejected link is not a filesystem failure.
		var errno syscall.Errno
		if errors.As(err, &errno) && !errors.Is(err, syscall.ELOOP) {
			return nil, err
		}
		return nil, nil
	}
	if info == nil || info.Mode()&fs.ModeSymlink != 0 {
		return nil, nil
	}
	if info.IsDir() {
		hint, err := openBundleHint(root, rel, info)
		if err != nil {
			return nil, &bundleOpenError{err, info}
		}
		return hint, nil
	}
	return &directHint{info: info}, nil
}

type bundleOpenError struct {
	error
	info fs.FileInfo
}

func (e *bundleOpenError) Unwrap() error { return e.error }

func openBundleHint(root *os.Root, rel string, expected fs.FileInfo) (*directHint, error) {
	dir, err := openBundleDirectory(root, rel, expected)
	if err != nil {
		// An identity mismatch also returns fs.ErrPermission. Only an OS
		// access denial can leave a verified but unreadable bundle.
		var errno syscall.Errno
		if !errors.As(err, &errno) || !errors.Is(errno, fs.ErrPermission) {
			return nil, err
		}
		current, statErr := root.Lstat(rel)
		if statErr != nil || !current.IsDir() || current.Mode()&fs.ModeSymlink != 0 || !os.SameFile(expected, current) {
			return nil, err
		}
	}
	return &directHint{root: dir, info: expected, openErr: err}, nil
}

// os.Root rejects absolute links. Translate one verified local target at a
// time, leaving all subsequent lookups relative to the same project handle.
func (c *artifactCollector) rewriteAbsoluteAlias(root *os.Root, rel string) (string, bool) {
	for i := range rel {
		if rel[i] != filepath.Separator {
			continue
		}
		target, err := root.Readlink(rel[:i])
		if err != nil || !filepath.IsAbs(target) {
			continue
		}
		var local string
		var ok bool
		if root == c.hintRoot {
			local, ok = localAlias(target, root.Name(), c.hintAlias)
		} else if link := c.linkedBuild; link != nil && root == link.root {
			local, ok = localAlias(target, link.aliases...)
		}
		if ok {
			return local + rel[i:], true
		}
		break
	}
	return "", false
}

func (c *artifactCollector) sameHintFile(path string, info fs.FileInfo) bool {
	hint, _ := c.lookupHint(path)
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
