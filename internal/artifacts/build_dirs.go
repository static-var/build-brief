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

const buildDirStreamChannelCap = 16

// Walk only directories and named build links. Ordinary source files do not
// need a full path. Preserve lexical order and any partial directory results
// while bounding in-flight subtrees and buffered events to a worker-sized window.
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
			walkBuildDirsSequential(filepath.Join(projectDir, child.Name()), child, nil, func(p string, e error) bool {
				visit(p, e)
				return true
			})
		}
		return
	}

	done := make(chan struct{})
	var wg sync.WaitGroup
	defer func() {
		close(done)
		wg.Wait()
	}()

	active := make([]chan buildDirEvent, 0, workers)
	nextToLaunch := 0

	launch := func(idx int) chan buildDirEvent {
		ch := make(chan buildDirEvent, buildDirStreamChannelCap)
		child := dirs[idx]
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(ch)
			walkBuildDirsSequential(filepath.Join(projectDir, child.Name()), child, done, func(p string, e error) bool {
				select {
				case ch <- buildDirEvent{path: p, err: e}:
					return true
				case <-done:
					return false
				}
			})
		}()
		return ch
	}

	for nextToLaunch < len(dirs) && len(active) < workers {
		active = append(active, launch(nextToLaunch))
		nextToLaunch++
	}

	for len(active) > 0 {
		ch := active[0]
		active[0] = nil
		active = active[1:]
		for ev := range ch {
			visit(ev.path, ev.err)
		}
		if nextToLaunch < len(dirs) {
			active = append(active, launch(nextToLaunch))
			nextToLaunch++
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

func walkBuildDirsSequential(path string, entry fs.DirEntry, done <-chan struct{}, visit func(string, error) bool) bool {
	if done != nil {
		select {
		case <-done:
			return false
		default:
		}
	}
	if entry.Name() == "build" {
		if entry.IsDir() {
			return visit(path, nil)
		} else if entry.Type()&fs.ModeSymlink != 0 {
			if target, err := os.Stat(path); err == nil && target.IsDir() {
				return visit(path, nil)
			}
		}
		return true
	}
	if !entry.IsDir() || ShouldSkipDir(entry) {
		return true
	}
	children, err := fsutil.ReadDirUnsorted(path)
	if err != nil {
		if !visit(path, err) {
			return false
		}
	}
	for _, child := range filterAndSortBuildDirCandidates(children) {
		if !walkBuildDirsSequential(filepath.Join(path, child.Name()), child, done, visit) {
			return false
		}
	}
	return true
}
