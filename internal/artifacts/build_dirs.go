package artifacts

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"build-brief/internal/fsutil"
)

type buildDirEvent struct {
	path string
	err  error
}

// Walk only directories and named build links. Ordinary source files do not
// need a full path. Preserve lexical order and any partial directory results.
func walkBuildDirs(projectDir string, visit func(string, error)) {
	info, err := os.Lstat(projectDir)
	if err != nil {
		visit(projectDir, err)
		return
	}
	rootEntry := fs.FileInfoToDirEntry(info)
	if rootEntry.Name() == "build" {
		if rootEntry.IsDir() {
			visit(projectDir, nil)
		} else if rootEntry.Type()&fs.ModeSymlink != 0 {
			if target, err := os.Stat(projectDir); err == nil && target.IsDir() {
				visit(projectDir, nil)
			}
		}
		return
	}
	if !rootEntry.IsDir() || ShouldSkipDir(rootEntry) {
		return
	}

	children, err := fsutil.ReadDirUnsorted(projectDir)
	if err != nil {
		visit(projectDir, err)
	}
	dirs := filterAndSortBuildDirCandidates(children)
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
			walkBuildDirsSequential(filepath.Join(projectDir, child.Name()), child, visit)
		}
		return
	}

	buckets := make([][]buildDirEvent, len(dirs))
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
				var events []buildDirEvent
				walkBuildDirsSequential(filepath.Join(projectDir, child.Name()), child, func(p string, e error) {
					events = append(events, buildDirEvent{path: p, err: e})
				})
				buckets[idx] = events
			}
		}()
	}
	wg.Wait()

	for _, events := range buckets {
		for _, ev := range events {
			visit(ev.path, ev.err)
		}
	}
}

func filterAndSortBuildDirCandidates(children []os.DirEntry) []os.DirEntry {
	dirs := children[:0]
	for _, child := range children {
		if child.IsDir() {
			if !ShouldSkipDir(child) {
				dirs = append(dirs, child)
			}
		} else if child.Name() == "build" {
			dirs = append(dirs, child)
		}
	}
	slices.SortFunc(dirs, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return dirs
}

func walkBuildDirsSequential(path string, entry fs.DirEntry, visit func(string, error)) {
	if entry.Name() == "build" {
		if entry.IsDir() {
			visit(path, nil)
		} else if entry.Type()&fs.ModeSymlink != 0 {
			if target, err := os.Stat(path); err == nil && target.IsDir() {
				visit(path, nil)
			}
		}
		return
	}
	if !entry.IsDir() || ShouldSkipDir(entry) {
		return
	}
	children, err := fsutil.ReadDirUnsorted(path)
	if err != nil {
		visit(path, err)
	}
	for _, child := range filterAndSortBuildDirCandidates(children) {
		walkBuildDirsSequential(filepath.Join(path, child.Name()), child, visit)
	}
}
