package artifacts

import (
	"runtime"
	"slices"
	"time"
)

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
	local.hintRoot, local.hintAlias = w.collector.hintRoot, w.collector.hintAlias
	if w.collector.available != nil {
		local.available = newArtifactCollector(w.projectDir)
		local.available.hintRoot, local.available.hintAlias = local.hintRoot, local.hintAlias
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
		local.hintRoot, local.hintAlias = w.collector.hintRoot, w.collector.hintAlias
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
