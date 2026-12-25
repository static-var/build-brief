package reducer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"build-brief/internal/artifacts"
	"build-brief/internal/fsutil"
	"build-brief/internal/gradle"
)

type rootedReport struct {
	root *os.Root
	rel  string
}

type checkoutRoot struct {
	aliases []string
	project *os.Root
	roots   map[*os.Root]bool
}

func (c *checkoutRoot) track(r *os.Root) {
	if r == c.project {
		return
	}
	if c.roots == nil {
		c.roots = make(map[*os.Root]bool)
	}
	c.roots[r] = true
}

func (c *checkoutRoot) close() {
	if c.project != nil {
		_ = c.project.Close()
		c.project = nil
	}
	for r := range c.roots {
		_ = r.Close()
	}
	c.roots = nil
}

type junitDirEvent struct {
	path string
	err  error
}

const junitStreamChannelCap = 16

func junitCheckoutInfo(path string) (fs.FileInfo, error) {
	if runtime.GOOS != "windows" {
		return os.Lstat(path)
	}
	// Windows Lstat defers the file ID lookup. Root.Lstat gets the ID
	// from the handle while the directory entry is still open.
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(abs)
	parent, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	name, err := filepath.Rel(dir, abs)
	if err != nil {
		return nil, err
	}
	return parent.Lstat(name)
}

func openJUnitCheckout(path string, expected fs.FileInfo) (*os.Root, error) {
	root, err := os.OpenRoot(path + string(filepath.Separator) + ".")
	if err != nil {
		return nil, err
	}
	actual, err := root.Stat(".")
	if err == nil && os.SameFile(expected, actual) {
		return root, nil
	}
	_ = root.Close()
	if err != nil {
		return nil, err
	}
	return nil, errors.New("project directory changed during JUnit discovery")
}

// Resolve all components under the pinned checkout, then check that its
// name still denotes the same directory before accepting the results.
func (c *checkoutRoot) openReportDirectory(rel string) (*os.Root, error) {
	dir, err := fsutil.OpenConfinedDirectory(c.project, rel)
	if err != nil || dir == nil {
		return nil, err
	}
	if err := c.checkName(); err != nil {
		_ = dir.Close()
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return dir, nil
}

func (c *checkoutRoot) checkName() error {
	// Strip the trailing "/." used to open a directory, but keep parent
	// steps so the kernel still resolves them relative to symlink targets.
	name := c.project.Name()
	if runtime.GOOS == "windows" {
		name = filepath.Clean(name)
	} else {
		for len(name) > 1 && (strings.HasSuffix(name, "/") || strings.HasSuffix(name, "/.")) {
			name = name[:len(name)-1]
		}
	}
	current, err := junitCheckoutInfo(name)
	if err != nil {
		return err
	}
	if !current.IsDir() || current.Mode()&fs.ModeSymlink != 0 {
		return fs.ErrNotExist
	}
	pinned, err := c.project.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(current, pinned) {
		return errors.New("project directory changed during JUnit discovery")
	}
	return nil
}

// Return the original target prefix so the identity check uses the same
// spelling as the link. Never collapse parent steps across symlinks.
func junitCheckoutPrefix(dir, target string) string {
	if !filepath.IsAbs(dir) {
		return ""
	}
	if runtime.GOOS == "windows" {
		prefix := strings.TrimRight(dir, `\`) + `\`
		if len(target) < len(prefix) || !strings.EqualFold(target[:len(prefix)], prefix) {
			return ""
		}
		return target[:len(prefix)]
	}
	rest := skipJUnitSeparators(target)
	for part := range strings.SplitSeq(dir, "/") {
		if part == "" || part == "." {
			continue
		}
		name, next, ok := strings.Cut(rest, "/")
		if !ok || name != part {
			return ""
		}
		rest = skipJUnitSeparators(next)
	}
	return target[:len(target)-len(rest)]
}

func skipJUnitSeparators(path string) string {
	path = strings.TrimLeft(path, "/")
	for strings.HasPrefix(path, "./") {
		path = strings.TrimLeft(path[2:], "/")
	}
	return path
}

func (c *checkoutRoot) linkTarget(projectDir, link, target string) (string, error) {
	target = filepath.FromSlash(target)
	if !filepath.IsAbs(target) {
		parent, _ := filepath.Split(link)
		return parent + target, nil
	}
	project, err := gradle.ResolveProject(projectDir)
	if err != nil {
		return "", err
	}
	pinned, err := c.project.Stat(".")
	if err != nil {
		return "", err
	}
	// A nested alias consumes more of the target even if the parent
	// spelling contains more separators.
	var best string
	match := func(dir string) {
		prefix := junitCheckoutPrefix(dir, target)
		if len(prefix) <= len(best) {
			return
		}
		current, err := junitCheckoutInfo(prefix)
		if err == nil && os.SameFile(pinned, current) {
			best = prefix
		}
	}
	match(project.Dir)
	for _, dir := range project.Aliases {
		match(dir)
	}
	for _, dir := range c.aliases {
		match(dir)
	}
	if best == "" {
		real, err := filepath.EvalSymlinks(c.project.Name())
		if err != nil {
			return "", err
		}
		real, err = filepath.Abs(real)
		if err != nil {
			return "", err
		}
		match(real)
		// macOS paths such as /var and /tmp can resolve under /private.
		if runtime.GOOS == "darwin" && strings.HasPrefix(real, "/private/") {
			match(strings.TrimPrefix(real, "/private"))
		}
	}
	if best == "" {
		return "", fs.ErrPermission
	}
	return strings.TrimLeft(target[len(best):], string(filepath.Separator)), nil
}

// Only remove leading steps from a parent we reached without symlinks.
func searchableLinkPath(link, target string) string {
	parent := filepath.Dir(link)
	for {
		part, rest, ok := strings.Cut(target, string(filepath.Separator))
		if !ok {
			break
		}
		if part == ".." && parent != "." {
			parent = filepath.Dir(parent)
		} else if part != "." && part != "" {
			break
		}
		target = rest
	}
	if parent == "." {
		return target
	}
	return parent + string(filepath.Separator) + target
}

func (c *checkoutRoot) resolveReport(projectDir, path string, report rootedReport) (rootedReport, error) {
	link, err := filepath.Rel(projectDir, path)
	if err != nil {
		return rootedReport{}, err
	}
	for hop := 0; hop < 40; hop++ {
		verifiedParent := hop == 0 || report.root != c.project
		target, err := report.root.Readlink(report.rel)
		if report.root != c.project && hop > 0 {
			_ = report.root.Close()
		}
		if err != nil {
			return rootedReport{}, err
		}
		rel, err := c.linkTarget(projectDir, link, target)
		if err != nil {
			return rootedReport{}, err
		}
		report = rootedReport{root: c.project, rel: rel}
		info, err := c.project.Lstat(rel)
		if errors.Is(err, fs.ErrPermission) && verifiedParent && !filepath.IsAbs(target) {
			rel = searchableLinkPath(link, target)
			report.rel = rel
			info, err = c.project.Lstat(rel)
		}
		if errors.Is(err, fs.ErrPermission) {
			parent, name := filepath.Split(rel)
			parent = strings.TrimSuffix(parent, string(filepath.Separator))
			if parent == "" || parent != filepath.Clean(parent) || !filepath.IsLocal(parent) {
				return rootedReport{}, err
			}
			r, openErr := c.openReportDirectory(parent)
			if openErr != nil {
				return rootedReport{}, openErr
			}
			if r == nil {
				return rootedReport{}, fs.ErrNotExist
			}
			report = rootedReport{root: r, rel: name}
			info, err = r.Lstat(name)
			if err != nil {
				_ = r.Close()
			}
		}
		if err != nil {
			return rootedReport{}, err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			return report, nil
		}
		link = rel
	}
	if report.root != c.project {
		_ = report.root.Close()
	}
	return rootedReport{}, errors.New("too many JUnit report links")
}

type junitWalk struct {
	projectDir   string
	threshold    time.Time
	freshOnly    bool
	matchesScope func(string) bool
	onStale      func(string, rootedReport)
	candidates   int
	selection    *junitReportSelection
	roots        *checkoutRoot
}

func junitChildPath(base, rel string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(base, filepath.FromSlash(rel))
	}
	if rel == "." {
		return base
	}
	return strings.TrimSuffix(base, "/") + "/" + rel
}

func (w *junitWalk) results(buildPath string) bool {
	resultsPath := junitChildPath(buildPath, "test-results")
	rel, err := filepath.Rel(w.projectDir, resultsPath)
	if err != nil || !filepath.IsLocal(rel) {
		return true
	}
	r, err := w.roots.openReportDirectory(rel)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			addSelectionError(w.selection, w.projectDir, resultsPath, err)
		}
		return true
	}
	if r == nil {
		return true
	}
	defer w.roots.closeUnused(r)
	return w.walk(resultsPath, r, true)
}

func (c *checkoutRoot) closeUnused(r *os.Root) {
	if r != c.project && !c.roots[r] {
		_ = r.Close()
	}
}

func (w *junitWalk) walk(base string, r *os.Root, rooted bool) bool {
	stopped := false
	visit := func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if isJUnitScanErrorPath(w.projectDir, path) {
				addSelectionError(w.selection, w.projectDir, path, walkErr)
			}
			if path != base && entry != nil && entry.IsDir() && entry.Name() == "build" && errors.Is(walkErr, fs.ErrPermission) {
				if !w.results(path) {
					stopped = true
					return fs.SkipAll
				}
				return fs.SkipDir
			}
			return nil
		}
		if path != base && isJUnitReportPath(w.projectDir, path, entry.Name()) {
			if w.matchesScope != nil && !w.matchesScope(path) {
				return nil
			}
			w.candidates++
			if w.candidates > maxJUnitWalkEntries {
				w.selection.walkTruncated = true
				stopped = true
				return fs.SkipAll
			}
			if err := w.consider(base, path, r, entry); err != nil {
				addSelectionError(w.selection, w.projectDir, path, err)
			}
			return nil
		}
		if path != base && entry.IsDir() && artifacts.ShouldSkipDir(entry) {
			return fs.SkipDir
		}
		return nil
	}
	if !rooted {
		_ = filepath.WalkDir(base, visit)
	} else {
		_ = fs.WalkDir(r.FS(), ".", func(rel string, entry fs.DirEntry, err error) error {
			return visit(junitChildPath(base, rel), entry, err)
		})
	}
	return !stopped
}

func (w *junitWalk) consider(base, path string, r *os.Root, entry fs.DirEntry) error {
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return err
	}
	report := rootedReport{root: r, rel: rel}
	if entry.Type()&fs.ModeSymlink != 0 {
		report, err = w.roots.resolveReport(w.projectDir, path, report)
		if err != nil {
			return err
		}
		if report.root != r {
			defer w.roots.closeUnused(report.root)
		}
	}
	if w.freshOnly {
		info, err := report.root.Stat(report.rel)
		if err != nil {
			return err
		}
		if info.ModTime().Before(w.threshold) {
			if w.onStale != nil && w.selection.discovered == 0 {
				w.onStale(path, report)
			}
			return nil
		}
	}
	w.selection.addRooted(path, report, w.roots)
	return nil
}

func readDirUnsorted(path string) ([]fs.DirEntry, error) {
	f, err := openDirOnly(path)
	if err != nil {
		return nil, err
	}
	entries, readErr := f.ReadDir(-1)
	closeErr := f.Close()
	if readErr != nil {
		return entries, readErr
	}
	return entries, closeErr
}

func filterAndSortJUnitSubdirs(children []fs.DirEntry) []fs.DirEntry {
	dirs := children[:0]
	for _, child := range children {
		if child.IsDir() {
			if child.Name() == "build" || !artifacts.ShouldSkipDir(child) {
				dirs = append(dirs, child)
			}
		}
	}
	slices.SortFunc(dirs, func(a, b fs.DirEntry) int {
		return strings.Compare(a.Name(), b.Name())
	})
	return dirs
}

func visitJUnitResults(path string, visit func(string, error) bool) bool {
	testResults := filepath.Join(path, "test-results")
	trInfo, err := os.Lstat(testResults)
	if err != nil {
		if !os.IsNotExist(err) {
			return visit(testResults, err)
		}
		return true
	}
	if !trInfo.IsDir() {
		return true
	}
	return visit(testResults, nil)
}

func walkJUnitTestResultsSequential(path string, entry fs.DirEntry, done <-chan struct{}, visit func(string, error) bool) bool {
	if done != nil {
		select {
		case <-done:
			return false
		default:
		}
	}
	if !entry.IsDir() {
		return true
	}
	if entry.Name() == "build" {
		return visitJUnitResults(path, visit)
	}
	if artifacts.ShouldSkipDir(entry) {
		return true
	}
	children, err := readDirUnsorted(path)
	if err != nil {
		if !visit(path, err) {
			return false
		}
	}
	for _, child := range filterAndSortJUnitSubdirs(children) {
		if !walkJUnitTestResultsSequential(filepath.Join(path, child.Name()), child, done, visit) {
			return false
		}
	}
	return true
}

// walkJUnitTestResultsDirs discovers build/test-results directories in lexical
// walk order while avoiding source file sorting and non-test build outputs.
// It fans out at the first directory level with at least 4 subdirs using a
// worker-sized window of bounded channels and cancels immediately if visit
// returns false. Descendant skip rules are not applied to the checkout root.
func walkJUnitTestResultsDirs(projectDir string, visit func(string, error) bool) {
	info, err := os.Lstat(projectDir)
	if err != nil {
		visit(projectDir, err)
		return
	}
	rootEntry := fs.FileInfoToDirEntry(info)
	if !rootEntry.IsDir() {
		return
	}
	walkJUnitContainer(projectDir, rootEntry.Name() == "build", true, visit)
}

// Only a qualified task can rule out subprojects below a directory named build.
func canPruneJUnitBuildDirs(selectors []string) bool {
	for _, selector := range selectors {
		last := strings.LastIndexByte(selector, ':')
		if last < 0 {
			return false
		}
		project := strings.ReplaceAll(selector[:last], ":", "/")
		for segment := range strings.SplitSeq(project, "/") {
			if segment == "build" {
				return false
			}
		}
	}
	return true
}

func walkJUnitContainer(dirPath string, namedBuild, allowParallel bool, visit func(string, error) bool) bool {
	children, err := readDirUnsorted(dirPath)
	if err != nil {
		if !visit(dirPath, err) {
			return false
		}
	}
	dirs := filterAndSortJUnitSubdirs(children)
	if len(dirs) == 0 {
		return true
	}

	visitChild := func(child fs.DirEntry, done <-chan struct{}, emit func(string, error) bool) bool {
		childPath := filepath.Join(dirPath, child.Name())
		if namedBuild && child.Name() == "test-results" {
			return emit(childPath, nil)
		}
		return walkJUnitTestResultsSequential(childPath, child, done, emit)
	}

	workers := runtime.GOMAXPROCS(0)
	if workers > 8 {
		workers = 8
	}
	if workers > len(dirs) {
		workers = len(dirs)
	}
	if !allowParallel || workers <= 1 || len(dirs) < 4 {
		for _, child := range dirs {
			childPath := filepath.Join(dirPath, child.Name())
			if namedBuild && child.Name() == "test-results" {
				if !visit(childPath, nil) {
					return false
				}
				continue
			}
			// If a single container directory holds the modules (e.g. feature/module000..),
			// allow fan-out one level deeper.
			if allowParallel && len(dirs) == 1 && child.Name() != "build" && !artifacts.ShouldSkipDir(child) {
				if !walkJUnitContainer(childPath, false, true, visit) {
					return false
				}
				continue
			}
			if !walkJUnitTestResultsSequential(childPath, child, nil, visit) {
				return false
			}
		}
		return true
	}

	done := make(chan struct{})
	var stopOnce sync.Once
	stop := func() { stopOnce.Do(func() { close(done) }) }

	type slot struct {
		ch chan junitDirEvent
	}
	active := make([]slot, 0, workers)
	nextToLaunch := 0
	var wg sync.WaitGroup

	launch := func(idx int) slot {
		ch := make(chan junitDirEvent, junitStreamChannelCap)
		child := dirs[idx]
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(ch)
			visitChild(child, done, func(p string, e error) bool {
				select {
				case ch <- junitDirEvent{path: p, err: e}:
					return true
				case <-done:
					return false
				}
			})
		}()
		return slot{ch: ch}
	}

	for nextToLaunch < len(dirs) && len(active) < workers {
		active = append(active, launch(nextToLaunch))
		nextToLaunch++
	}

	stopped := false
	for len(active) > 0 {
		cur := active[0]
		active = active[1:]
		for ev := range cur.ch {
			if !stopped && !visit(ev.path, ev.err) {
				stopped = true
				stop()
			}
		}
		if !stopped && nextToLaunch < len(dirs) {
			active = append(active, launch(nextToLaunch))
			nextToLaunch++
		}
	}
	stop()
	wg.Wait()
	return !stopped
}
