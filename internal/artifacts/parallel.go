package artifacts

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

func artifactWorkerCount(n int) int {
	if n <= 1 {
		return 1
	}
	w := runtime.GOMAXPROCS(0)
	if w > 8 {
		w = 8
	}
	if w > n {
		w = n
	}
	if w < 1 {
		return 1
	}
	return w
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

func hasClassSuffix(name string) bool {
	if len(name) < len(".class") {
		return false
	}
	return strings.EqualFold(name[len(name)-len(".class"):], ".class")
}

// buildDirPresence reads the immediate children of buildDir once so callers
// skip os.Stat probes on absent standard subdirectories.
type buildDirPresence struct {
	checked       bool
	outputs       bool
	libs          bool
	distributions bool
	bin           bool
	xcframeworks  bool
	classes       bool
	tmp           bool
	generated     bool
}

func inspectBuildDir(buildDir string) buildDirPresence {
	entries, err := readDirUnsorted(buildDir)
	if err != nil {
		// Fall back to direct probes so error reporting remains exact.
		return buildDirPresence{}
	}
	p := buildDirPresence{checked: true}
	for _, e := range entries {
		switch e.Name() {
		case "outputs":
			p.outputs = true
		case "libs":
			p.libs = true
		case "distributions":
			p.distributions = true
		case "bin":
			p.bin = true
		case "XCFrameworks":
			p.xcframeworks = true
		case "classes":
			p.classes = true
		case "tmp":
			p.tmp = true
		case "generated":
			p.generated = true
		}
	}
	return p
}

func (p buildDirPresence) hasArtifactRoot(parts []string) bool {
	if !p.checked || len(parts) == 0 {
		return true
	}
	switch parts[0] {
	case "outputs":
		return p.outputs
	case "libs":
		return p.libs
	case "distributions":
		return p.distributions
	case "bin":
		return p.bin
	case "XCFrameworks":
		return p.xcframeworks
	default:
		return true
	}
}

func relativePrefixSlash(projectDir, rootDir string) string {
	if rel, err := filepath.Rel(projectDir, rootDir); err == nil {
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return ""
		}
		return rel
	}
	return filepath.ToSlash(rootDir)
}

func joinSlash(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "/" + name
}

// captureMatchingFilesFast walks rootDir unsorted without per-file filepath.Rel
// or full-path ToLower allocations. Snapshot entry retainers are order-independent.
func captureMatchingFilesFast(rootDir, projectDir string, retainer *snapshotEntryRetainer, classOnly bool) {
	info, err := os.Stat(rootDir)
	if err != nil || !info.IsDir() {
		return
	}
	var walk func(dirPath, relPrefix string)
	walk = func(dirPath, relPrefix string) {
		entries, err := readDirUnsorted(dirPath)
		if err != nil && len(entries) == 0 {
			return
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() {
				walk(filepath.Join(dirPath, name), joinSlash(relPrefix, name))
				continue
			}
			if entry.Type()&fs.ModeSymlink != 0 {
				continue
			}
			if classOnly && !hasClassSuffix(name) {
				continue
			}
			fileInfo, err := entry.Info()
			if err != nil {
				continue
			}
			retainer.retain(joinSlash(relPrefix, name), SnapshotEntry{
				ModTimeUnixNano: fileInfo.ModTime().UnixNano(),
				SizeBytes:       fileInfo.Size(),
			})
		}
	}
	walk(rootDir, relativePrefixSlash(projectDir, rootDir))
}

func countChangedFilesFast(rootDir, projectDir string, threshold time.Time, useSnapshot, snapshotTruncated bool, beforeEntries map[string]SnapshotEntry, classOnly bool) int {
	info, err := os.Stat(rootDir)
	if err != nil || !info.IsDir() {
		return 0
	}
	count := 0
	var walk func(dirPath, relPrefix string)
	walk = func(dirPath, relPrefix string) {
		entries, err := readDirUnsorted(dirPath)
		if err != nil && len(entries) == 0 {
			return
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() {
				walk(filepath.Join(dirPath, name), joinSlash(relPrefix, name))
				continue
			}
			if entry.Type()&fs.ModeSymlink != 0 {
				continue
			}
			if classOnly && !hasClassSuffix(name) {
				continue
			}
			fileInfo, err := entry.Info()
			if err != nil {
				continue
			}
			state := SnapshotEntry{
				ModTimeUnixNano: fileInfo.ModTime().UnixNano(),
				SizeBytes:       fileInfo.Size(),
			}
			if shouldReportState(joinSlash(relPrefix, name), state, threshold, useSnapshot, snapshotTruncated, beforeEntries) {
				count++
			}
		}
	}
	walk(rootDir, relativePrefixSlash(projectDir, rootDir))
	return count
}

type capturedBuildResult struct {
	artifacts map[string]SnapshotEntry
	classes   map[string]SnapshotEntry
	codegen   map[string]SnapshotEntry
	meta      SnapshotMetadata
}

func captureBuildDirsParallel(buildDirs []string, projectDir string, snapshot *Snapshot) {
	workers := artifactWorkerCount(len(buildDirs))
	if workers == 1 {
		artifactEntries := newSnapshotEntryRetainer(snapshot.ArtifactEntries, &snapshot.Metadata.ArtifactEntries, maxSnapshotArtifactEntries, artifactSnapshotCandidateLess)
		classEntries := newSnapshotEntryRetainer(snapshot.ClassEntries, &snapshot.Metadata.ClassEntries, maxSnapshotClassEntries, lexicographicSnapshotCandidateLess)
		codegenEntries := newSnapshotEntryRetainer(snapshot.CodegenEntries, &snapshot.Metadata.CodegenEntries, maxSnapshotCodegenEntries, lexicographicSnapshotCandidateLess)
		for _, path := range buildDirs {
			captureBuildDir(path, projectDir, artifactEntries, classEntries, codegenEntries)
		}
		return
	}

	results := make([]capturedBuildResult, len(buildDirs))
	jobs := make(chan int, len(buildDirs))
	for i := range buildDirs {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				res := &results[idx]
				res.artifacts = make(map[string]SnapshotEntry)
				res.classes = make(map[string]SnapshotEntry)
				res.codegen = make(map[string]SnapshotEntry)
				aRet := newSnapshotEntryRetainer(res.artifacts, &res.meta.ArtifactEntries, maxSnapshotArtifactEntries, artifactSnapshotCandidateLess)
				cRet := newSnapshotEntryRetainer(res.classes, &res.meta.ClassEntries, maxSnapshotClassEntries, lexicographicSnapshotCandidateLess)
				gRet := newSnapshotEntryRetainer(res.codegen, &res.meta.CodegenEntries, maxSnapshotCodegenEntries, lexicographicSnapshotCandidateLess)
				captureBuildDir(buildDirs[idx], projectDir, aRet, cRet, gRet)
			}
		}()
	}
	wg.Wait()

	artifactEntries := newSnapshotEntryRetainer(snapshot.ArtifactEntries, &snapshot.Metadata.ArtifactEntries, maxSnapshotArtifactEntries, artifactSnapshotCandidateLess)
	classEntries := newSnapshotEntryRetainer(snapshot.ClassEntries, &snapshot.Metadata.ClassEntries, maxSnapshotClassEntries, lexicographicSnapshotCandidateLess)
	codegenEntries := newSnapshotEntryRetainer(snapshot.CodegenEntries, &snapshot.Metadata.CodegenEntries, maxSnapshotCodegenEntries, lexicographicSnapshotCandidateLess)
	for i := range results {
		res := &results[i]
		mergeRetainedEntries(artifactEntries, res.artifacts, res.meta.ArtifactEntries)
		mergeRetainedEntries(classEntries, res.classes, res.meta.ClassEntries)
		mergeRetainedEntries(codegenEntries, res.codegen, res.meta.CodegenEntries)
	}
}

func mergeRetainedEntries(dst *snapshotEntryRetainer, src map[string]SnapshotEntry, srcMeta SnapshotEntryMetadata) {
	if srcMeta.Truncated {
		dst.metadata.Truncated = true
	}
	extraDiscovered := srcMeta.Discovered - len(src)
	for path, entry := range src {
		dst.retain(path, entry)
	}
	if extraDiscovered > 0 {
		dst.metadata.Discovered += extraDiscovered
	}
}

type scannedBuildResult struct {
	collector    *artifactCollector
	classCount   int
	codegenCount int
}

func scanBuildDirsParallel(buildDirs []string, projectDir string, threshold time.Time, snapshot Snapshot, collector *artifactCollector, hints []string, classCount, codegenCount *int) {
	workers := artifactWorkerCount(len(buildDirs))
	if workers == 1 {
		for _, path := range buildDirs {
			scanBuildDir(path, projectDir, threshold, snapshot, collector, hints, classCount, codegenCount)
		}
		return
	}

	results := make([]scannedBuildResult, len(buildDirs))
	jobs := make(chan int, len(buildDirs))
	for i := range buildDirs {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				local := newArtifactCollector(projectDir)
				var cc, gc int
				scanBuildDir(buildDirs[idx], projectDir, threshold, snapshot, local, hints, &cc, &gc)
				results[idx] = scannedBuildResult{collector: local, classCount: cc, codegenCount: gc}
			}
		}()
	}
	wg.Wait()

	for i := range results {
		res := &results[i]
		*classCount += res.classCount
		*codegenCount += res.codegenCount
		mergeCollector(collector, res.collector)
	}
}

func scanAvailableBuildDirsParallel(buildDirs []string, projectDir string, collector *artifactCollector, hints []string) {
	workers := artifactWorkerCount(len(buildDirs))
	if workers == 1 {
		for _, path := range buildDirs {
			scanAvailableBuildDir(path, projectDir, collector, hints)
		}
		return
	}

	results := make([]*artifactCollector, len(buildDirs))
	jobs := make(chan int, len(buildDirs))
	for i := range buildDirs {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				local := newArtifactCollector(projectDir)
				local.scope = collector.scope
				scanAvailableBuildDir(buildDirs[idx], projectDir, local, hints)
				results[idx] = local
			}
		}()
	}
	wg.Wait()

	for _, local := range results {
		mergeCollector(collector, local)
	}
}

func mergeCollector(dst, src *artifactCollector) {
	extraDiscovered := src.metadata.Discovered - len(src.artifacts)
	for _, a := range src.artifacts {
		dst.add(a)
	}
	if extraDiscovered > 0 {
		dst.metadata.Discovered += extraDiscovered
		dst.metadata.Truncated = true
	}
	if src.metadata.Truncated {
		dst.metadata.Truncated = true
	}

	dst.metadata.ErrorCount += src.metadata.ErrorCount
	for _, msg := range src.metadata.Errors {
		if len(dst.metadata.Errors) >= maxScanErrors || dst.metadata.ErrorBytes+int64(len(msg)) > maxScanErrorBytes {
			dst.metadata.ErrorsTruncated = true
			dst.metadata.Truncated = true
			continue
		}
		dst.metadata.Errors = append(dst.metadata.Errors, msg)
		dst.metadata.ErrorBytes += int64(len(msg))
	}
	if src.metadata.ErrorsTruncated {
		dst.metadata.ErrorsTruncated = true
		dst.metadata.Truncated = true
	}

	if len(src.coveredHints) > 0 {
		if dst.coveredHints == nil {
			dst.coveredHints = make(map[string]bool, len(src.coveredHints))
		}
		for path, covered := range src.coveredHints {
			if existing, ok := dst.coveredHints[path]; !ok || covered {
				dst.coveredHints[path] = existing || covered
			}
		}
	}
}
