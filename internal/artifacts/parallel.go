package artifacts

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const maxInspectBuildDirEntries = 256

func artifactWorkerLimit() int {
	w := runtime.GOMAXPROCS(0)
	if w > 8 {
		w = 8
	}
	if w < 1 {
		return 1
	}
	return w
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

func hasClassSuffix(name string) bool {
	if len(name) < len(".class") {
		return false
	}
	return strings.EqualFold(name[len(name)-len(".class"):], ".class")
}

// buildDirPresence reads up to maxInspectBuildDirEntries immediate children of
// buildDir once so callers skip os.Stat probes on absent standard subdirectories.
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

func (p buildDirPresence) allKnownPresent() bool {
	return p.outputs && p.libs && p.distributions && p.bin && p.xcframeworks && p.classes && p.tmp && p.generated
}

func inspectBuildDir(buildDir string) buildDirPresence {
	f, err := openDirOnly(buildDir)
	if err != nil {
		// Fall back to direct probes so error reporting remains exact.
		return buildDirPresence{}
	}
	entries, readErr := f.ReadDir(maxInspectBuildDirEntries)
	closeErr := f.Close()
	if readErr != nil && readErr != io.EOF {
		return buildDirPresence{}
	}
	if closeErr != nil {
		return buildDirPresence{}
	}
	// Verify the directory is searchable (has execute/traverse permission)
	// before negative pruning, so non-searchable Unix directories (e.g. 0400)
	// still run direct probes and report EACCES. Avoid filepath.Join because
	// Clean strips the trailing "/." component.
	if _, err := os.Lstat(buildDir + string(os.PathSeparator) + "."); err != nil {
		return buildDirPresence{}
	}

	p := buildDirPresence{checked: true}
	for _, e := range entries {
		switch strings.ToLower(e.Name()) {
		case "outputs":
			p.outputs = true
		case "libs":
			p.libs = true
		case "distributions":
			p.distributions = true
		case "bin":
			p.bin = true
		case "xcframeworks":
			p.xcframeworks = true
		case "classes":
			p.classes = true
		case "tmp":
			p.tmp = true
		case "generated":
			p.generated = true
		}
	}
	// If the directory hit the entry cap and some standard roots were not seen,
	// fall back to direct probes rather than enumerating thousands of entries.
	if readErr == nil && len(entries) == maxInspectBuildDirEntries && !p.allKnownPresent() {
		return buildDirPresence{}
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
// or full-path ToLower allocations. Uses Lstat on rootDir so symlinked roots
// are ignored just like filepath.WalkDir.
func captureMatchingFilesFast(rootDir, projectDir string, retainer *snapshotEntryRetainer, classOnly bool) {
	info, err := os.Lstat(rootDir)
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
	info, err := os.Lstat(rootDir)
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

// captureWindow bounds in-flight build-dir captures to at most `limit` workers
// and merges each result into snapshot retainers in lexical discovery order.
type captureWindow struct {
	projectDir      string
	limit           int
	active          []chan capturedBuildResult
	artifactEntries *snapshotEntryRetainer
	classEntries    *snapshotEntryRetainer
	codegenEntries  *snapshotEntryRetainer
}

func newCaptureWindow(projectDir string, snapshot *Snapshot) *captureWindow {
	return &captureWindow{
		projectDir:      projectDir,
		limit:           artifactWorkerLimit(),
		artifactEntries: newSnapshotEntryRetainer(snapshot.ArtifactEntries, &snapshot.Metadata.ArtifactEntries, maxSnapshotArtifactEntries, artifactSnapshotCandidateLess),
		classEntries:    newSnapshotEntryRetainer(snapshot.ClassEntries, &snapshot.Metadata.ClassEntries, maxSnapshotClassEntries, lexicographicSnapshotCandidateLess),
		codegenEntries:  newSnapshotEntryRetainer(snapshot.CodegenEntries, &snapshot.Metadata.CodegenEntries, maxSnapshotCodegenEntries, lexicographicSnapshotCandidateLess),
	}
}

func (w *captureWindow) submit(buildDir string) {
	if w.limit <= 1 {
		captureBuildDir(buildDir, w.projectDir, w.artifactEntries, w.classEntries, w.codegenEntries)
		return
	}
	if len(w.active) >= w.limit {
		w.drainOne()
	}
	ch := make(chan capturedBuildResult, 1)
	w.active = append(w.active, ch)
	go func() {
		res := capturedBuildResult{
			artifacts: make(map[string]SnapshotEntry),
			classes:   make(map[string]SnapshotEntry),
			codegen:   make(map[string]SnapshotEntry),
		}
		aRet := newSnapshotEntryRetainer(res.artifacts, &res.meta.ArtifactEntries, maxSnapshotArtifactEntries, artifactSnapshotCandidateLess)
		cRet := newSnapshotEntryRetainer(res.classes, &res.meta.ClassEntries, maxSnapshotClassEntries, lexicographicSnapshotCandidateLess)
		gRet := newSnapshotEntryRetainer(res.codegen, &res.meta.CodegenEntries, maxSnapshotCodegenEntries, lexicographicSnapshotCandidateLess)
		captureBuildDir(buildDir, w.projectDir, aRet, cRet, gRet)
		ch <- res
	}()
}

func (w *captureWindow) drainOne() {
	res := <-w.active[0]
	w.active[0] = nil
	w.active = w.active[1:]
	mergeRetainedEntries(w.artifactEntries, res.artifacts, res.meta.ArtifactEntries)
	mergeRetainedEntries(w.classEntries, res.classes, res.meta.ClassEntries)
	mergeRetainedEntries(w.codegenEntries, res.codegen, res.meta.CodegenEntries)
}

func (w *captureWindow) finish() {
	for len(w.active) > 0 {
		w.drainOne()
	}
}

func mergeRetainedEntries(dst *snapshotEntryRetainer, src map[string]SnapshotEntry, srcMeta SnapshotEntryMetadata) {
	dst.metadata.partial = dst.metadata.partial || srcMeta.partial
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

type scannedBuildSlot struct {
	walkErrPath string
	walkErr     error
	ch          chan scannedBuildResult
}

type scannedBuildResult struct {
	collector    *artifactCollector
	hints        []string
	origHints    []string
	classCount   int
	codegenCount int
}

// scanWindow bounds in-flight generated/available build-dir scans to at most
// `limit` workers, interleaves project-walk errors at their exact discovery
// position, isolates per-worker hint rewrites, and merges in lexical order.
type scanWindow struct {
	projectDir   string
	limit        int
	collector    *artifactCollector
	hints        []string
	classCount   *int
	codegenCount *int
	active       []scannedBuildSlot
}

func newScanWindow(projectDir string, collector *artifactCollector, hints []string, classCount, codegenCount *int) *scanWindow {
	return &scanWindow{
		projectDir:   projectDir,
		limit:        artifactWorkerLimit(),
		collector:    collector,
		hints:        hints,
		classCount:   classCount,
		codegenCount: codegenCount,
	}
}

func (w *scanWindow) ensureCapacity() {
	for len(w.active) >= w.limit {
		w.drainOne()
	}
}

func (w *scanWindow) submitWalkError(path string, err error) {
	if w.limit <= 1 || len(w.active) == 0 {
		w.collector.addError(path, err)
		return
	}
	w.ensureCapacity()
	if len(w.active) == 0 {
		w.collector.addError(path, err)
		return
	}
	w.active = append(w.active, scannedBuildSlot{walkErrPath: path, walkErr: err})
}

func (w *scanWindow) submitGenerated(buildDir string, threshold time.Time, snapshot Snapshot) {
	if w.limit <= 1 {
		scanBuildDir(buildDir, w.projectDir, threshold, snapshot, w.collector, w.hints, w.classCount, w.codegenCount)
		return
	}
	w.ensureCapacity()
	localHints := slices.Clone(w.hints)
	origHints := slices.Clone(w.hints)
	ch := make(chan scannedBuildResult, 1)
	w.active = append(w.active, scannedBuildSlot{ch: ch})
	local := newArtifactCollector(w.projectDir)
	local.hintRoot = w.collector.hintRoot
	if w.collector.available != nil {
		local.available = newArtifactCollector(w.projectDir)
		local.available.hintRoot = w.collector.hintRoot
		local.available.scope = w.collector.available.scope
	}
	go func() {
		var cc, gc int
		scanBuildDir(buildDir, w.projectDir, threshold, snapshot, local, localHints, &cc, &gc)
		ch <- scannedBuildResult{
			collector:    local,
			hints:        localHints,
			origHints:    origHints,
			classCount:   cc,
			codegenCount: gc,
		}
	}()
}

func (w *scanWindow) submitAvailable(buildDir string) {
	if w.limit <= 1 {
		scanAvailableBuildDir(buildDir, w.projectDir, w.collector, w.hints)
		return
	}
	w.ensureCapacity()
	localHints := slices.Clone(w.hints)
	origHints := slices.Clone(w.hints)
	scope := w.collector.scope
	ch := make(chan scannedBuildResult, 1)
	w.active = append(w.active, scannedBuildSlot{ch: ch})
	go func() {
		local := newArtifactCollector(w.projectDir)
		local.hintRoot = w.collector.hintRoot
		local.scope = scope
		scanAvailableBuildDir(buildDir, w.projectDir, local, localHints)
		ch <- scannedBuildResult{
			collector: local,
			hints:     localHints,
			origHints: origHints,
		}
	}()
}

func (w *scanWindow) drainOne() {
	slot := w.active[0]
	w.active[0] = scannedBuildSlot{}
	w.active = w.active[1:]
	if slot.ch == nil {
		w.collector.addError(slot.walkErrPath, slot.walkErr)
		return
	}
	res := <-slot.ch
	if w.classCount != nil {
		*w.classCount += res.classCount
	}
	if w.codegenCount != nil {
		*w.codegenCount += res.codegenCount
	}
	// Propagate any outer-bundle hint rewrites from setCoverage(..., false)
	// in discovery order before merging coverage flags.
	for i := range res.hints {
		if res.hints[i] != res.origHints[i] {
			w.hints[i] = res.hints[i]
		}
	}
	mergeCollector(w.collector, res.collector)
}

func (w *scanWindow) finish() {
	for len(w.active) > 0 {
		w.drainOne()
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

	if len(dst.artifacts) > 0 {
		dst.available = nil
	} else if dst.available != nil && src.available != nil {
		mergeCollector(dst.available, src.available)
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
