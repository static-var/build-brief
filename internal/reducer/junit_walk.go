package reducer

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"build-brief/internal/artifacts"
)

type junitDirEvent struct {
	path string
	err  error
}

func findJUnitReportFilesInTaskDirs(projectDir string, taskDirs []string, startedAt time.Time, freshOnly bool, onStale func(string)) junitReportSelection {
	selection := junitReportSelection{files: make([]string, 0, maxJUnitReportFiles)}
	threshold := startedAt.Add(-junitTimeSkew)
	candidates := 0
	for _, relDir := range taskDirs {
		taskDir := filepath.Join(projectDir, filepath.FromSlash(relDir))
		info, err := os.Lstat(taskDir)
		if err != nil {
			if !os.IsNotExist(err) {
				addSelectionError(&selection, projectDir, taskDir, err)
			}
			continue
		}
		if !info.IsDir() || hasSymlinkAncestor(projectDir, relDir) {
			continue
		}
		if !walkJUnitReportTree(projectDir, taskDir, threshold, freshOnly, nil, onStale, &candidates, &selection) {
			break
		}
	}
	return selection
}

// hasSymlinkAncestor checks each parent segment of relDir under projectDir so
// direct task-dir lookup never traverses a symlinked directory that
// filepath.WalkDir would skip.
func hasSymlinkAncestor(projectDir, relDir string) bool {
	cur := projectDir
	for _, seg := range strings.Split(relDir, "/") {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if err != nil || !info.IsDir() {
			return true
		}
	}
	return false
}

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
	f, err := os.Open(path)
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

func walkJUnitTestResultsSequential(path string, entry fs.DirEntry, visit func(string, error) bool) bool {
	if !entry.IsDir() {
		return true
	}
	if entry.Name() == "build" {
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
		if !walkJUnitTestResultsSequential(filepath.Join(path, child.Name()), child, visit) {
			return false
		}
	}
	return true
}

// walkJUnitTestResultsDirs discovers only build/test-results directories in
// lexical walk order, avoiding source file sorting, source file path joins,
// and non-test build output directories such as intermediates and classes.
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
	if rootEntry.Name() == "build" || artifacts.ShouldSkipDir(rootEntry) {
		walkJUnitTestResultsSequential(projectDir, rootEntry, visit)
		return
	}
	children, err := readDirUnsorted(projectDir)
	if err != nil {
		if !visit(projectDir, err) {
			return
		}
	}
	dirs := filterAndSortJUnitSubdirs(children)
	if len(dirs) == 0 {
		return
	}
	workers := runtime.GOMAXPROCS(0)
	if workers > 8 {
		workers = 8
	}
	if workers > len(dirs) {
		workers = len(dirs)
	}
	if workers <= 1 || len(dirs) < 4 {
		for _, child := range dirs {
			if !walkJUnitTestResultsSequential(filepath.Join(projectDir, child.Name()), child, visit) {
				return
			}
		}
		return
	}

	buckets := make([][]junitDirEvent, len(dirs))
	jobs := make(chan int, len(dirs))
	for i := range dirs {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				child := dirs[idx]
				var events []junitDirEvent
				walkJUnitTestResultsSequential(filepath.Join(projectDir, child.Name()), child, func(p string, e error) bool {
					events = append(events, junitDirEvent{path: p, err: e})
					return true
				})
				buckets[idx] = events
			}
		}()
	}
	wg.Wait()

	for _, events := range buckets {
		for _, ev := range events {
			if !visit(ev.path, ev.err) {
				return
			}
		}
	}
}

func directJUnitTaskDirs(selectors, excludedTasks []string) ([]string, bool) {
	if len(selectors) == 0 {
		return nil, true
	}
	seen := make(map[string]struct{}, len(selectors))
	dirs := make([]string, 0, len(selectors))
	for _, selector := range selectors {
		lastColon := strings.LastIndex(selector, ":")
		if lastColon < 0 {
			return nil, false
		}
		reportTask := selector[lastColon+1:]
		if reportTask == "" || reportTask == "." || reportTask == ".." || strings.ContainsAny(reportTask, `/\`) {
			continue
		}
		selectedProject := strings.ReplaceAll(strings.TrimPrefix(selector[:lastColon], ":"), ":", "/")
		if selectedProject != "" {
			skip := false
			for _, seg := range strings.Split(selectedProject, "/") {
				switch seg {
				case "build":
					return nil, false
				case "", ".", "..", ".git", ".gradle", ".idea", ".vscode", "node_modules", "buildSrc":
					skip = true
				}
				if skip {
					break
				}
			}
			if skip {
				continue
			}
		}
		excluded := false
		for _, ex := range excludedTasks {
			if junitTaskMatches(ex, selectedProject, reportTask) {
				excluded = true
				break
			}
		}
		if excluded {
			continue
		}
		rel := "build/test-results/" + reportTask
		if selectedProject != "" {
			rel = selectedProject + "/" + rel
		}
		if _, ok := seen[rel]; ok {
			continue
		}
		seen[rel] = struct{}{}
		dirs = append(dirs, rel)
	}
	sort.Slice(dirs, func(i, j int) bool {
		return compareSlashPathOrder(dirs[i], dirs[j]) < 0
	})
	return dirs, true
}

// compareSlashPathOrder compares slash-separated relative paths segment by
// segment to match filepath.WalkDir lexical traversal order.
func compareSlashPathOrder(left, right string) int {
	for left != "" && right != "" {
		lSeg, lRest, _ := strings.Cut(left, "/")
		rSeg, rRest, _ := strings.Cut(right, "/")
		if lSeg != rSeg {
			if lSeg < rSeg {
				return -1
			}
			return 1
		}
		left, right = lRest, rRest
	}
	if left == right {
		return 0
	}
	if left == "" {
		return -1
	}
	return 1
}
