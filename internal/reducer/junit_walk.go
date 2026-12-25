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
)

type rootedReport struct {
	root *os.Root
	rel  string
}

type checkoutRoot struct {
	roots map[*os.Root]bool
}

func (c *checkoutRoot) track(r *os.Root) {
	if c.roots == nil {
		c.roots = make(map[*os.Root]bool)
	}
	c.roots[r] = true
}

func (c *checkoutRoot) close() {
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

func walkJUnitReportTree(projectDir, rootDir string, threshold time.Time, freshOnly bool, matchesScope func(string) bool, onStale func(string, rootedReport), candidates *int, selection *junitReportSelection, root *checkoutRoot) bool {
	stopped := false
	_ = filepath.WalkDir(rootDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if isJUnitScanErrorPath(projectDir, path) {
				addSelectionError(selection, projectDir, path, walkErr)
			}
			if path != projectDir && entry != nil && entry.IsDir() && entry.Name() == "build" && errors.Is(walkErr, fs.ErrPermission) {
				// A searchable directory can expose test-results without allowing a listing.
				if !walkSearchableBuildResults(projectDir, path, threshold, freshOnly, matchesScope, onStale, candidates, selection, root) {
					stopped = true
					return fs.SkipAll
				}
				return filepath.SkipDir
			}
			return nil
		}
		if isJUnitReportPath(projectDir, path, entry.Name()) {
			if matchesScope != nil && !matchesScope(path) {
				return nil
			}
			*candidates++
			if *candidates > maxJUnitWalkEntries {
				selection.walkTruncated = true
				stopped = true
				return fs.SkipAll
			}
			if freshOnly {
				var (
					info fs.FileInfo
					err  error
				)
				if entry.Type()&fs.ModeSymlink != 0 {
					// readJUnitReport uses os.Open, which follows symlinks. Stat gives
					// freshness the same target metadata and surfaces broken links.
					info, err = os.Stat(path)
				} else {
					info, err = entry.Info()
				}
				if err != nil {
					addSelectionError(selection, projectDir, path, err)
					return nil
				}
				if info.ModTime().Before(threshold) {
					if onStale != nil && selection.discovered == 0 {
						onStale(path, rootedReport{})
					}
					return nil
				}
			}
			selection.add(path)
			return nil
		}
		if path != projectDir && entry.IsDir() && artifacts.ShouldSkipDir(entry) {
			return filepath.SkipDir
		}
		return nil
	})
	return !stopped
}

// walkSearchableBuildResults probes build/test-results and walks discovered
// reports strictly within a symlink-free os.Root pinned to test-results so
// concurrent symlink swaps cannot redirect discovery or report reads outside
// projectDir.
func walkSearchableBuildResults(projectDir, buildPath string, threshold time.Time, freshOnly bool, matchesScope func(string) bool, onStale func(string, rootedReport), candidates *int, selection *junitReportSelection, root *checkoutRoot) bool {
	resultsPath := filepath.Join(buildPath, "test-results")
	trRoot, err := openConfinedResultsRoot(projectDir, buildPath)
	if err != nil {
		addSelectionError(selection, projectDir, resultsPath, err)
		return true
	}
	if trRoot == nil {
		return true
	}
	defer func() {
		if !root.roots[trRoot] {
			_ = trRoot.Close()
		}
	}()
	return walkRootedJUnitReportTree(projectDir, resultsPath, threshold, freshOnly, matchesScope, onStale, candidates, selection, root, trRoot)
}

func walkRootedJUnitReportTree(projectDir, resultsPath string, threshold time.Time, freshOnly bool, matchesScope func(string) bool, onStale func(string, rootedReport), candidates *int, selection *junitReportSelection, root *checkoutRoot, r *os.Root) bool {
	stopped := false
	_ = fs.WalkDir(r.FS(), ".", func(relPath string, entry fs.DirEntry, walkErr error) error {
		nativeRel := filepath.FromSlash(relPath)
		fullPath := resultsPath
		if relPath != "." {
			fullPath = filepath.Join(resultsPath, nativeRel)
		}
		if walkErr != nil {
			if isJUnitScanErrorPath(projectDir, fullPath) {
				addSelectionError(selection, projectDir, fullPath, walkErr)
			}
			if relPath != "." && entry != nil && entry.IsDir() && entry.Name() == "build" && errors.Is(walkErr, fs.ErrPermission) {
				if !walkSearchableBuildResults(projectDir, fullPath, threshold, freshOnly, matchesScope, onStale, candidates, selection, root) {
					stopped = true
					return fs.SkipAll
				}
				return fs.SkipDir
			}
			return nil
		}
		if relPath != "." && isJUnitReportPath(projectDir, fullPath, entry.Name()) {
			if matchesScope != nil && !matchesScope(fullPath) {
				return nil
			}
			*candidates++
			if *candidates > maxJUnitWalkEntries {
				selection.walkTruncated = true
				stopped = true
				return fs.SkipAll
			}
			if freshOnly {
				var (
					info fs.FileInfo
					err  error
				)
				if entry.Type()&fs.ModeSymlink != 0 {
					info, err = r.Stat(nativeRel)
				} else {
					info, err = entry.Info()
				}
				if err != nil {
					addSelectionError(selection, projectDir, fullPath, err)
					return nil
				}
				if info.ModTime().Before(threshold) {
					if onStale != nil && selection.discovered == 0 {
						onStale(fullPath, rootedReport{root: r, rel: nativeRel})
					}
					return nil
				}
			}
			selection.addRooted(fullPath, rootedReport{root: r, rel: nativeRel}, root)
			return nil
		}
		if relPath != "." && entry.IsDir() && artifacts.ShouldSkipDir(entry) {
			return fs.SkipDir
		}
		return nil
	})
	return !stopped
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

func openJUnitReport(path string, rooted rootedReport) (*os.File, error) {
	const flags = os.O_RDONLY | reportNonblock
	if rooted.root != nil {
		return rooted.root.OpenFile(rooted.rel, flags, 0)
	}
	return os.OpenFile(path, flags, 0)
}
