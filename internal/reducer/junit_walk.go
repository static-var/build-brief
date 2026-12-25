package reducer

import (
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

type junitDirEvent struct {
	path string
	err  error
}

const junitStreamChannelCap = 16

func walkJUnitReportTree(projectDir, rootDir string, threshold time.Time, freshOnly bool, matchesScope func(string) bool, onStale func(string), candidates *int, selection *junitReportSelection) bool {
	stopped := false
	_ = filepath.WalkDir(rootDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if isJUnitScanErrorPath(projectDir, path) {
				addSelectionError(selection, projectDir, path, walkErr)
			}
			return nil
		}
		if isJUnitReportPath(path, entry.Name()) {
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
						onStale(path)
					}
					return nil
				}
			}
			selection.add(path)
			return nil
		}
		if entry.IsDir() && artifacts.ShouldSkipDir(entry) {
			return filepath.SkipDir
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
		// Check for nested project under a directory named "build" (e.g.
		// build/build/test-results) as well as build/test-results itself,
		// preserving lexical order ("build" < "test-results").
		nestedBuild := filepath.Join(path, "build")
		if nbInfo, nbErr := os.Lstat(nestedBuild); nbErr == nil && nbInfo.IsDir() {
			if !walkJUnitTestResultsSequential(nestedBuild, fs.FileInfoToDirEntry(nbInfo), done, visit) {
				return false
			}
		}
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

func selectorsReferenceBuildProject(selectors []string) bool {
	for _, sel := range selectors {
		lastColon := strings.LastIndex(sel, ":")
		if lastColon <= 0 {
			continue
		}
		for _, seg := range strings.Split(strings.TrimPrefix(sel[:lastColon], ":"), ":") {
			if seg == "build" {
				return true
			}
		}
	}
	return false
}

func findScopedJUnitReportFilesFullWalk(projectDir string, startedAt time.Time, freshOnly bool, matchesScope func(string) bool, onStale func(string)) junitReportSelection {
	selection := junitReportSelection{files: make([]string, 0, maxJUnitReportFiles)}
	threshold := startedAt.Add(-junitTimeSkew)
	candidates := 0
	walkJUnitReportTree(projectDir, projectDir, threshold, freshOnly, matchesScope, onStale, &candidates, &selection)
	return selection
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
